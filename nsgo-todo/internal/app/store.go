package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"nsgo-todo/internal/api"
	"nsgo-todo/internal/domain"
	"nsgo-todo/internal/storage"
	"nsgo-todo/internal/syncer"
	"nsgo-todo/internal/voice"
)

// Options lets tests or embedders override initial server URL.
type Options struct {
	DefaultServer string
}

// AppState owns all reactive signals, offline cache, and async sync workers.
type AppState struct {
	cx      *core.Scope
	persist persistence
	toaster *ui.Toaster

	ctx    context.Context
	cancel context.CancelFunc
	epoch  uint64
	client *api.Client

	// Auth & Session
	booting       *core.Signal[bool]
	authenticated *core.Signal[bool]
	session       *core.Signal[api.Session]
	serverInput   *core.Signal[string]
	authBusy      *core.Signal[bool]
	authError     *core.Signal[string]

	// Theme
	themeMode *core.Signal[ThemeMode]

	// Navigation & Task List Filters
	activeTab          *core.Signal[int]
	settingsSubRoute   *core.Signal[string]
	drawerOpen         *core.Signal[bool]
	hideTabBar         *core.Signal[bool]
	recentTaskID       *core.Signal[int64]
	filter             *core.Signal[domain.Filter]
	selectedCategoryID *core.Signal[int64]
	searchOpen         *core.Signal[bool]
	searchQuery        *core.Signal[string]

	// Calendar & Prompts
	calendarEvents *core.Signal[[]api.CalendarEvent]
	calendarBusy   *core.Signal[bool]
	prompts        *core.Signal[[]api.Prompt]
	promptHistory  *core.Signal[[]api.PromptAskHistory]
	promptsBusy    *core.Signal[bool]

	// Data & Derived Projections
	cache          *core.Signal[storage.Cache]
	viewCache      *core.Memo[storage.Cache]
	projectedTasks *core.Memo[[]api.Task]
	filteredTasks  *core.Memo[[]api.Task]
	counts         *core.Memo[domain.FilterCounts]

	// Sync Status
	refreshing  *core.Signal[bool]
	syncing     *core.Signal[bool]
	syncError   *core.Signal[string]
	syncNotice  *core.Signal[string]
	lastSyncAt  *core.Signal[time.Time]
	offline     *core.Signal[bool]
	reauthError *core.Signal[bool]

	// Voice ASR & LLM AI Config
	doubaoConfig      *core.Signal[voice.DoubaoConfig]
	aiConfig          *core.Signal[api.AIConfig]
	aiConfigured      *core.Signal[bool]
	aiConfigBusy      *core.Signal[bool]
	voiceSettingsOpen *core.Signal[bool]
}

func newAppState(cx *core.Scope, opts Options) *AppState {
	ctx, cancel := context.WithCancel(context.Background())
	cx.Cleanup(func() { cancel() })

	persist := newPersistence(cx)
	defaultServer := strings.TrimSpace(opts.DefaultServer)
	if defaultServer == "" {
		defaultServer = strings.TrimSpace(os.Getenv("TODO_API_URL"))
	}
	if defaultServer == "" {
		defaultServer = persist.LoadLastServer()
	}

	prefs := persist.LoadPreferences()
	mode := ThemeSystem
	switch ThemeMode(prefs.Theme) {
	case ThemeLight, ThemeDark, ThemeSystem:
		mode = ThemeMode(prefs.Theme)
	}
	applyThemeMode(cx, mode)

	st := &AppState{
		cx:                 cx,
		persist:            persist,
		toaster:            ui.NewToaster(cx),
		ctx:                ctx,
		cancel:             cancel,
		booting:            core.NewSignal(cx, true),
		authenticated:      core.NewSignal(cx, false),
		session:            core.NewSignalFunc(cx, api.Session{}, nil),
		serverInput:        core.NewSignal(cx, defaultServer),
		authBusy:           core.NewSignal(cx, false),
		authError:          core.NewSignal(cx, ""),
		themeMode:          core.NewSignal(cx, mode),
		activeTab:          core.NewSignal(cx, 0),
		settingsSubRoute:   core.NewSignal(cx, ""),
		drawerOpen:         core.NewSignal(cx, false),
		hideTabBar:         core.NewSignal(cx, false),
		recentTaskID:       core.NewSignal(cx, int64(0)),
		filter:             core.NewSignal(cx, domain.FilterToday),
		selectedCategoryID: core.NewSignal(cx, int64(0)),
		searchOpen:         core.NewSignal(cx, false),
		searchQuery:        core.NewSignal(cx, ""),
		calendarEvents:     core.NewSignalFunc(cx, []api.CalendarEvent(nil), nil),
		calendarBusy:       core.NewSignal(cx, false),
		prompts:            core.NewSignalFunc(cx, []api.Prompt(nil), nil),
		promptHistory:      core.NewSignalFunc(cx, []api.PromptAskHistory(nil), nil),
		promptsBusy:        core.NewSignal(cx, false),
		cache:              core.NewSignalFunc(cx, storage.Cache{}, nil),
		refreshing:         core.NewSignal(cx, false),
		syncing:            core.NewSignal(cx, false),
		syncError:          core.NewSignal(cx, ""),
		syncNotice:         core.NewSignal(cx, ""),
		doubaoConfig:       core.NewSignalFunc(cx, voice.DefaultDoubaoConfig(), nil),
		aiConfig:           core.NewSignalFunc(cx, api.AIConfig{Protocol: api.AIProtocolOpenAI, BaseURL: api.DefaultAIBaseURL(api.AIProtocolOpenAI)}, nil),
		aiConfigured:       core.NewSignal(cx, false),
		aiConfigBusy:       core.NewSignal(cx, false),
		voiceSettingsOpen:  core.NewSignal(cx, false),
		lastSyncAt:         core.NewSignal(cx, time.Time{}),
		offline:            core.NewSignal(cx, false),
		reauthError:        core.NewSignal(cx, false),
	}

	st.viewCache = core.NewMemoFunc(cx, func() storage.Cache {
		return syncer.View(st.cache.Get())
	}, nil)

	st.projectedTasks = core.NewMemoFunc(cx, func() []api.Task {
		vc := st.viewCache.Get()
		return domain.ProjectTasks(vc.Tasks, vc.Next, vc.History.Items)
	}, nil)

	st.counts = core.NewMemoFunc(cx, func() domain.FilterCounts {
		loc := st.location()
		return domain.Counts(st.projectedTasks.Get(), st.now(), loc)
	}, nil)

	st.filteredTasks = core.NewMemoFunc(cx, func() []api.Task {
		loc := st.location()
		return domain.FilterAndSort(
			st.projectedTasks.Get(),
			st.filter.Get(),
			st.selectedCategoryID.Get(),
			st.searchQuery.Get(),
			st.now(),
			loc,
		)
	}, nil)

	st.restoreSessionAsync()
	return st
}

func (s *AppState) now() time.Time {
	return s.cx.WallTime()
}

func (s *AppState) location() *time.Location {
	return domain.Location(s.session.Get().User.Timezone)
}

func (s *AppState) locationUntracked() *time.Location {
	return domain.Location(s.session.GetUntracked().User.Timezone)
}

func (s *AppState) PendingCount() int {
	c := s.cache.Get()
	n := len(c.Outbox) + len(c.CategoryOutbox)
	if c.ProfileChanges != nil {
		n++
	}
	return n
}

func (s *AppState) ConflictCount() int {
	c := s.cache.Get()
	n := 0
	for _, op := range c.Outbox {
		if op.State == "conflict" || op.State == "rejected" {
			n++
		}
	}
	for _, op := range c.CategoryOutbox {
		if op.State == "rejected" {
			n++
		}
	}
	return n
}

func (s *AppState) ToastSuccess(title string) {
	s.toaster.Show(ui.ToastContent{Type: ui.ToastSuccess, Title: title, Duration: 2500 * time.Millisecond})
}

func (s *AppState) ToastError(title string) {
	s.toaster.Show(ui.ToastContent{Type: ui.ToastError, Title: title, Duration: 4 * time.Second})
}

func (s *AppState) ToastInfo(title string) {
	s.toaster.Show(ui.ToastContent{Type: ui.ToastInfo, Title: title, Duration: 2500 * time.Millisecond})
}

func (s *AppState) SetThemeMode(mode ThemeMode) {
	s.themeMode.Set(mode)
	applyThemeMode(s.cx, mode)
	s.cx.PlayHaptic(core.HapticSelection)
	prefs := storage.Preferences{Theme: string(mode)}
	go func() {
		_ = s.persist.SavePreferences(prefs)
	}()
}

// restoreSessionAsync loads saved session (including Keystore token) off the engine goroutine.
func (s *AppState) restoreSessionAsync() {
	epoch := s.epoch
	go func() {
		doubaoCfg := s.persist.LoadDoubaoConfig()
		s.cx.Post(func() {
			s.doubaoConfig.Set(doubaoCfg)
		})
		sess, err := s.persist.LoadSession()
		if err != nil || sess.Token == "" || sess.Server == "" {
			s.cx.Post(func() {
				if s.epoch != epoch {
					return
				}
				s.booting.Set(false)
			})
			return
		}
		client, err := api.New(sess.Server, sess.Token)
		if err != nil {
			s.cx.Post(func() {
				if s.epoch != epoch {
					return
				}
				s.booting.Set(false)
			})
			return
		}
		cache, cacheErr := s.persist.LoadCache(sess.Server, sess.User.ID)
		if cacheErr != nil {
			cache = storage.Cache{Server: sess.Server, UserID: sess.User.ID}
		}
		s.cx.Post(func() {
			if s.epoch != epoch {
				return
			}
			s.client = client
			s.cx.Batch(func() {
				s.session.Set(sess)
				s.serverInput.Set(sess.Server)
				s.cache.Set(cache)
				if !cache.SavedAt.IsZero() {
					s.lastSyncAt.Set(cache.SavedAt)
				}
				s.authenticated.Set(true)
				s.booting.Set(false)
			})
			s.Refresh(false)
			s.RefreshAIConfig(false)
			s.RefreshPrompts()
		})
	}()
}

// LoginOrRegister authenticates against the configured Todo server.
func (s *AppState) LoginOrRegister(server, username, email, password string, register bool) {
	if s.authBusy.GetUntracked() {
		return
	}
	username = strings.TrimSpace(username)
	email = strings.TrimSpace(email)
	if username == "" || password == "" {
		s.authError.Set("请输入用户名和密码")
		return
	}
	client, err := api.New(server, "")
	if err != nil {
		s.authError.Set(err.Error())
		return
	}

	s.cx.Batch(func() {
		s.authBusy.Set(true)
		s.authError.Set("")
	})
	epoch := s.epoch
	ctx := s.ctx

	go func() {
		var sess api.Session
		var err error
		if register {
			sess, err = client.Register(ctx, username, email, password)
		} else {
			sess, err = client.Login(ctx, username, password)
		}
		if err != nil {
			s.cx.Post(func() {
				if s.epoch != epoch {
					return
				}
				s.authBusy.Set(false)
				s.authError.Set(err.Error())
			})
			return
		}
		cache, cacheErr := s.persist.LoadCache(sess.Server, sess.User.ID)
		if cacheErr != nil {
			cache = storage.Cache{Server: sess.Server, UserID: sess.User.ID}
		}
		_ = s.persist.SaveSession(sess)

		s.cx.Post(func() {
			if s.epoch != epoch {
				return
			}
			s.client = client
			s.cx.Batch(func() {
				s.authBusy.Set(false)
				s.authError.Set("")
				s.session.Set(sess)
				s.serverInput.Set(sess.Server)
				s.cache.Set(cache)
				s.authenticated.Set(true)
				s.activeTab.Set(0)
				s.filter.Set(domain.FilterToday)
				s.selectedCategoryID.Set(0)
			})
			s.cx.PlayHaptic(core.HapticSuccess)
			s.Refresh(false)
			s.RefreshAIConfig(false)
			s.RefreshPrompts()
		})
	}()
}

// Logout signs out after verifying there are no unsynced local mutations.
func (s *AppState) Logout() error {
	if s.PendingCount() > 0 {
		msg := "还有未同步的修改，请先在同步页面提交或处理后再退出登录"
		s.ToastError(msg)
		return errors.New(msg)
	}
	s.cancel()
	s.epoch++
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.client = nil
	s.cx.Batch(func() {
		s.authenticated.Set(false)
		s.session.Set(api.Session{})
		s.cache.Set(storage.Cache{})
		s.calendarEvents.Set(nil)
		s.prompts.Set(nil)
		s.promptHistory.Set(nil)
		s.settingsSubRoute.Set("")
		s.syncError.Set("")
		s.syncNotice.Set("")
		s.offline.Set(false)
		s.reauthError.Set(false)
		s.refreshing.Set(false)
		s.syncing.Set(false)
		s.searchOpen.Set(false)
		s.searchQuery.Set("")
		s.selectedCategoryID.Set(0)
		s.filter.Set(domain.FilterToday)
		s.activeTab.Set(0)
	})
	go func() {
		_ = s.persist.Logout()
	}()
	return nil
}

// Refresh flushes pending offline outboxes, pulls incremental task changes,
// categories, next occurrences, and user profile in a background goroutine.
func (s *AppState) Refresh(pullToRefresh bool) {
	if s.client == nil || s.syncing.GetUntracked() {
		if pullToRefresh {
			s.refreshing.Set(false)
		}
		return
	}
	client := s.client
	sess := s.session.GetUntracked()
	baseCache := syncer.Clone(s.cache.GetUntracked())
	epoch := s.epoch
	ctx := s.ctx
	syncStore := s.persist.SyncStore()

	s.cx.Batch(func() {
		s.syncing.Set(true)
		if pullToRefresh {
			s.refreshing.Set(true)
		}
		s.syncError.Set("")
	})

	go func() {
		reqCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()

		state := baseCache
		var flushErr error

		// 1. Flush category creates/updates first (tasks may reference new local category IDs).
		if len(state.CategoryOutbox) > 0 {
			var err error
			state, err = syncer.FlushCategories(reqCtx, client, syncStore, state, false)
			if err != nil {
				flushErr = err
			}
		}
		// 2. Flush pending task mutations.
		if len(state.Outbox) > 0 {
			var err error
			state, err = syncer.Flush(reqCtx, client, syncStore, state)
			if err != nil && flushErr == nil {
				flushErr = err
			}
		}
		// 3. Flush category deletes after task updates.
		if len(state.CategoryOutbox) > 0 {
			var err error
			state, err = syncer.FlushCategories(reqCtx, client, syncStore, state, true)
			if err != nil && flushErr == nil {
				flushErr = err
			}
		}

		// 3. Pull user profile, categories, tasks (incremental v1 cursor or fallback), and next occurrences.
		user, userErr := client.Me(reqCtx)
		if userErr != nil {
			s.finishSyncFailure(epoch, baseCache, state, userErr)
			return
		}
		categories, catErr := client.Categories(reqCtx)
		if catErr != nil {
			s.finishSyncFailure(epoch, baseCache, state, catErr)
			return
		}
		pulled, pullErr := syncer.PullTasks(reqCtx, client, state, 0)
		if pullErr != nil {
			s.finishSyncFailure(epoch, baseCache, state, pullErr)
			return
		}
		syncer.UpdateCategories(&pulled, categories)

		next, nextErr := client.NextOccurrences(reqCtx)
		if nextErr != nil {
			s.finishSyncFailure(epoch, baseCache, state, nextErr)
			return
		}
		if hist, histErr := client.OccurrenceHistory(reqCtx, 0); histErr == nil {
			pulled.History = hist
		}

		now := time.Now()
		pulled.Server = sess.Server
		pulled.UserID = user.ID
		pulled.Next = next
		pulled.SavedAt = now

		updatedSess := sess
		updatedSess.User = user
		if tok := client.Token(); tok != "" {
			updatedSess.Token = tok
		}

		_ = s.persist.SaveCache(pulled)
		_ = s.persist.SaveSession(updatedSess)

		s.cx.Post(func() {
			if s.epoch != epoch {
				return
			}
			merged, carried := syncer.MergeLocalWrites(pulled, baseCache, s.cache.GetUntracked())
			if carried {
				saved := syncer.Clone(merged)
				go func() { _ = s.persist.SaveCache(saved) }()
			}
			s.cx.Batch(func() {
				s.syncing.Set(false)
				s.refreshing.Set(false)
				s.offline.Set(false)
				s.reauthError.Set(false)
				s.session.Set(updatedSess)
				s.cache.Set(merged)
				s.lastSyncAt.Set(now)
				if flushErr != nil {
					s.syncError.Set(flushErr.Error())
				} else {
					s.syncError.Set("")
				}
				if s.PendingCount() > 0 {
					s.syncNotice.Set("部分本地修改需要处理")
				} else {
					s.syncNotice.Set("已同步")
				}
			})
			if carried {
				s.flushOutboxAsync()
			}
			if pullToRefresh {
				s.cx.PlayHaptic(core.HapticLight)
			}
		})
	}()
}

func (s *AppState) finishSyncFailure(epoch uint64, snapshot, partial storage.Cache, err error) {
	_ = s.persist.SaveCache(partial)
	var connErr *api.ConnectionError
	var apiErr *api.Error
	isOffline := errors.As(err, &connErr)
	isReauth := errors.As(err, &apiErr) && apiErr.Status == 401

	s.cx.Post(func() {
		if s.epoch != epoch {
			return
		}
		merged, carried := syncer.MergeLocalWrites(partial, snapshot, s.cache.GetUntracked())
		if carried {
			saved := syncer.Clone(merged)
			go func() { _ = s.persist.SaveCache(saved) }()
		}
		s.cx.Batch(func() {
			s.syncing.Set(false)
			s.refreshing.Set(false)
			s.cache.Set(merged)
			s.offline.Set(isOffline)
			s.reauthError.Set(isReauth)
			s.syncError.Set(err.Error())
		})
	})
}

// queueTaskMutation atomically persists local intent, updates UI immediately,
// and triggers an asynchronous sync flush.
func (s *AppState) queueTaskMutation(method, path string, body any, revision int64) (int64, error) {
	current := s.cache.GetUntracked()
	next, err := syncer.Enqueue(current, method, path, body, revision)
	if err != nil {
		s.ToastError(err.Error())
		return 0, err
	}
	var taskID int64
	if len(next.Outbox) > 0 {
		taskID = next.Outbox[len(next.Outbox)-1].TaskID
	}
	s.cache.Set(next)
	snapshot := syncer.Clone(next)
	go func() {
		_ = s.persist.SaveCache(snapshot)
	}()
	s.flushOutboxAsync()
	return taskID, nil
}

func (s *AppState) flushOutboxAsync() {
	if s.client == nil || s.syncing.GetUntracked() {
		return
	}
	client := s.client
	epoch := s.epoch
	ctx := s.ctx
	syncStore := s.persist.SyncStore()
	state := syncer.Clone(s.cache.GetUntracked())
	// The flush works on this snapshot; edits queued while it runs are
	// merged back in when it ends (syncer.MergeLocalWrites).
	snapshot := syncer.Clone(state)

	s.syncing.Set(true)
	go func() {
		reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()

		hadTaskOps := len(state.Outbox) > 0
		var flushErr error
		if len(state.CategoryOutbox) > 0 {
			var err error
			state, err = syncer.FlushCategories(reqCtx, client, syncStore, state, false)
			if err != nil {
				flushErr = err
			}
		}
		if len(state.Outbox) > 0 {
			var err error
			state, err = syncer.Flush(reqCtx, client, syncStore, state)
			if err != nil && flushErr == nil {
				flushErr = err
			}
		}
		if len(state.CategoryOutbox) > 0 {
			var err error
			state, err = syncer.FlushCategories(reqCtx, client, syncStore, state, true)
			if err != nil && flushErr == nil {
				flushErr = err
			}
		}
		if hadTaskOps && flushErr == nil {
			if next, err := client.NextOccurrences(reqCtx); err == nil {
				state.Next = next
			}
			if hist, err := client.OccurrenceHistory(reqCtx, 0); err == nil {
				state.History = hist
			}
		}
		_ = s.persist.SaveCache(state)

		var connErr *api.ConnectionError
		var apiErr *api.Error
		isOffline := flushErr != nil && errors.As(flushErr, &connErr)
		isReauth := flushErr != nil && errors.As(flushErr, &apiErr) && apiErr.Status == 401

		s.cx.Post(func() {
			if s.epoch != epoch {
				return
			}
			merged, carried := syncer.MergeLocalWrites(state, snapshot, s.cache.GetUntracked())
			if carried {
				saved := syncer.Clone(merged)
				go func() { _ = s.persist.SaveCache(saved) }()
			}
			s.cx.Batch(func() {
				s.syncing.Set(false)
				s.cache.Set(merged)
				s.offline.Set(isOffline)
				s.reauthError.Set(isReauth)
				if flushErr != nil {
					s.syncError.Set(flushErr.Error())
				} else {
					s.syncError.Set("")
					s.lastSyncAt.Set(time.Now())
					s.syncNotice.Set("已同步")
				}
			})
			if carried && !isOffline && !isReauth {
				s.flushOutboxAsync()
			}
		})
	}()
}

// CreateTask creates a new task (optimistically persisted offline first).
func (s *AppState) CreateTask(title, description string, priority int, dueDate, startDate *time.Time, allDay bool, categoryIDs []int64) (int64, error) {
	return s.CreateTaskFull(title, description, priority, dueDate, startDate, nil, allDay, categoryIDs, nil, "", nil)
}

// CreateTaskFull creates a task with all rich fields (end_time, recurrence, reminder) offline-first.
func (s *AppState) CreateTaskFull(
	title, description string,
	priority int,
	dueDate, startDate, endDate *time.Time,
	allDay bool,
	categoryIDs []int64,
	recurrenceRule json.RawMessage,
	reminderPolicy string,
	reminderMinutesBefore *int,
) (int64, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		err := errors.New("任务标题不能为空")
		s.ToastError(err.Error())
		return 0, err
	}
	payload := map[string]any{
		"title":        title,
		"description":  description,
		"status":       "pending",
		"priority":     priority,
		"all_day":      allDay,
		"category_ids": nonNilInt64s(categoryIDs),
	}
	if dueDate != nil {
		payload["due_date"] = dueDate.UTC().Format(time.RFC3339)
	}
	if startDate != nil {
		payload["start_time"] = startDate.UTC().Format(time.RFC3339)
	}
	if endDate != nil {
		payload["end_time"] = endDate.UTC().Format(time.RFC3339)
	}
	if len(recurrenceRule) > 0 && string(recurrenceRule) != "null" {
		payload["recurrence_rule"] = json.RawMessage(recurrenceRule)
	}
	if reminderPolicy != "" {
		payload["reminder_policy"] = reminderPolicy
	}
	if reminderMinutesBefore != nil {
		payload["reminder_minutes_before"] = *reminderMinutesBefore
	}
	id, err := s.queueTaskMutation("POST", "/tasks", payload, 0)
	if err == nil {
		s.cx.PlayHaptic(core.HapticSuccess)
		s.recentTaskID.Set(id)
		s.cx.AfterFunc(1400*time.Millisecond, func() {
			if s.recentTaskID.GetUntracked() == id {
				s.recentTaskID.Set(0)
			}
		})
		s.ToastSuccess("已添加任务")
	}
	return id, err
}

// CreateTaskFromParsed creates a rich task (including optional end_time and
// recurrence_rule / recurrence_end_date) from an LLM-parsed voice preview.
func (s *AppState) CreateTaskFromParsed(parsed voice.ParsedTask, showToast bool) (int64, error) {
	title := strings.TrimSpace(parsed.Title)
	if title == "" {
		err := errors.New("任务标题不能为空")
		s.ToastError(err.Error())
		return 0, err
	}
	payload := map[string]any{
		"title":        title,
		"description":  strings.TrimSpace(parsed.Description),
		"status":       "pending",
		"priority":     parsed.Priority,
		"all_day":      parsed.AllDay,
		"category_ids": nonNilInt64s(parsed.CategoryIDs),
	}
	if parsed.DueDate != nil {
		payload["due_date"] = parsed.DueDate.UTC().Format(time.RFC3339)
	}
	if parsed.StartTime != nil {
		payload["start_time"] = parsed.StartTime.UTC().Format(time.RFC3339)
	}
	if parsed.EndTime != nil {
		payload["end_time"] = parsed.EndTime.UTC().Format(time.RFC3339)
	}
	if rule := parsed.RecurrenceRule.Normalized(); rule != nil {
		payload["recurrence_rule"] = rule
		if parsed.RecurrenceEndDate != nil {
			payload["recurrence_end_date"] = parsed.RecurrenceEndDate.UTC().Format(time.RFC3339)
		}
	}
	id, err := s.queueTaskMutation("POST", "/tasks", payload, 0)
	if err == nil {
		s.cx.PlayHaptic(core.HapticSuccess)
		s.recentTaskID.Set(id)
		s.cx.AfterFunc(1400*time.Millisecond, func() {
			if s.recentTaskID.GetUntracked() == id {
				s.recentTaskID.Set(0)
			}
		})
		if showToast {
			s.ToastSuccess("已创建语音任务")
		}
	}
	return id, err
}

// SaveDoubaoConfig validates and saves Doubao IME ASR credentials into the platform keystore.
func (s *AppState) SaveDoubaoConfig(cfg voice.DoubaoConfig) error {
	if err := cfg.Validate(); err != nil {
		s.ToastError(err.Error())
		return err
	}
	norm := cfg.Normalized()
	s.doubaoConfig.Set(norm)
	go func() {
		if err := s.persist.SaveDoubaoConfig(norm); err != nil {
			s.cx.Post(func() { s.ToastError("保存豆包语音配置失败: " + err.Error()) })
			return
		}
		s.cx.Post(func() {
			s.cx.PlayHaptic(core.HapticSuccess)
			s.ToastSuccess("豆包语音配置已加密保存")
		})
	}()
	return nil
}

// RefreshAIConfig pulls the user's LLM configuration from /api/ai/config.
func (s *AppState) RefreshAIConfig(showFeedback bool) {
	if s.client == nil || s.aiConfigBusy.GetUntracked() {
		return
	}
	client := s.client
	epoch := s.epoch
	ctx := s.ctx
	s.aiConfigBusy.Set(true)
	go func() {
		reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		cfg, ok, err := client.GetAIConfig(reqCtx)
		s.cx.Post(func() {
			if s.epoch != epoch {
				return
			}
			s.aiConfigBusy.Set(false)
			if err != nil {
				if showFeedback {
					s.ToastError("同步服务器 AI 配置失败: " + err.Error())
				}
				return
			}
			if ok {
				s.aiConfig.Set(cfg)
				s.aiConfigured.Set(true)
				if showFeedback {
					s.ToastSuccess("已同步服务器 AI 配置（" + cfg.ModelID + "）")
				}
			} else {
				s.aiConfigured.Set(false)
				if showFeedback {
					s.ToastInfo("服务器尚未配置大模型，请填写后保存")
				}
			}
		})
	}()
}

// SaveAIConfig saves the user's LLM settings to /api/ai/config on the Todo server.
func (s *AppState) SaveAIConfig(cfg api.AIConfig) {
	norm := cfg.Normalized()
	if !norm.Ready() {
		s.ToastError("请完整填写 API Base URL、API Key 和 Model ID")
		return
	}
	if s.client == nil {
		s.ToastError("请先登录 Todo 服务器")
		return
	}
	client := s.client
	epoch := s.epoch
	ctx := s.ctx
	s.aiConfigBusy.Set(true)
	go func() {
		reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		saved, err := client.SaveAIConfig(reqCtx, norm)
		s.cx.Post(func() {
			if s.epoch != epoch {
				return
			}
			s.aiConfigBusy.Set(false)
			if err != nil {
				s.ToastError("保存 AI 配置失败: " + err.Error())
				return
			}
			s.aiConfig.Set(saved)
			s.aiConfigured.Set(saved.Ready())
			s.cx.PlayHaptic(core.HapticSuccess)
			s.ToastSuccess("大模型配置已同步保存")
		})
	}()
}

// OpenCategories navigates directly to the Categories management page inside the Settings tab.
func (s *AppState) OpenCategories() {
	s.cx.Batch(func() {
		s.drawerOpen.Set(false)
		s.settingsSubRoute.Set("categories")
		s.activeTab.Set(3)
	})
}

// OpenSyncCenter navigates directly to the Sync & Outbox page inside the Settings tab.
func (s *AppState) OpenSyncCenter() {
	s.cx.Batch(func() {
		s.drawerOpen.Set(false)
		s.settingsSubRoute.Set("sync")
		s.activeTab.Set(3)
	})
}

// LoadCalendarRange fetches aggregated tasks & external CalDAV events for [start, end].
func (s *AppState) LoadCalendarRange(start, end time.Time) {
	if s.client == nil {
		return
	}
	client := s.client
	epoch := s.epoch
	ctx := s.ctx
	s.calendarBusy.Set(true)
	go func() {
		reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		events, err := client.Calendar(reqCtx, start, end)
		s.cx.Post(func() {
			if s.epoch != epoch {
				return
			}
			s.calendarBusy.Set(false)
			if err == nil {
				s.calendarEvents.Set(events)
			}
		})
	}()
}

// RefreshPrompts fetches saved prompts and ask history from the backend.
func (s *AppState) RefreshPrompts() {
	if s.client == nil {
		return
	}
	client := s.client
	epoch := s.epoch
	ctx := s.ctx
	s.promptsBusy.Set(true)
	go func() {
		reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		list, listErr := client.Prompts(reqCtx)
		hist, histErr := client.PromptAskHistory(reqCtx, 50)
		s.cx.Post(func() {
			if s.epoch != epoch {
				return
			}
			s.promptsBusy.Set(false)
			if listErr == nil {
				s.prompts.Set(list)
			}
			if histErr == nil {
				s.promptHistory.Set(hist.Items)
			}
		})
	}()
}

// SavePrompt creates or updates a reusable AI prompt.
func (s *AppState) SavePrompt(id int64, title, content string, onDone func(bool)) {
	title = strings.TrimSpace(title)
	content = strings.TrimSpace(content)
	if title == "" || content == "" {
		s.ToastError("请填写提示词标题和内容")
		if onDone != nil {
			onDone(false)
		}
		return
	}
	if s.client == nil {
		s.ToastError("离线状态下无法保存提示词")
		if onDone != nil {
			onDone(false)
		}
		return
	}
	client := s.client
	epoch := s.epoch
	ctx := s.ctx
	s.promptsBusy.Set(true)
	go func() {
		reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		var err error
		if id == 0 {
			_, err = client.CreatePrompt(reqCtx, title, content)
		} else {
			_, err = client.UpdatePrompt(reqCtx, id, title, content)
		}
		var list []api.Prompt
		if err == nil {
			list, _ = client.Prompts(reqCtx)
		}
		s.cx.Post(func() {
			if s.epoch != epoch {
				return
			}
			s.promptsBusy.Set(false)
			if err != nil {
				s.ToastError("保存提示词失败: " + err.Error())
				if onDone != nil {
					onDone(false)
				}
				return
			}
			if list != nil {
				s.prompts.Set(list)
			}
			s.cx.PlayHaptic(core.HapticSuccess)
			s.ToastSuccess("已保存提示词")
			if onDone != nil {
				onDone(true)
			}
		})
	}()
}

// DeletePrompt removes a prompt by ID.
func (s *AppState) DeletePrompt(id int64) {
	if s.client == nil || id <= 0 {
		return
	}
	client := s.client
	epoch := s.epoch
	ctx := s.ctx
	go func() {
		reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err := client.DeletePrompt(reqCtx, id); err != nil {
			s.cx.Post(func() {
				if s.epoch == epoch {
					s.ToastError("删除失败: " + err.Error())
				}
			})
			return
		}
		list, err := client.Prompts(reqCtx)
		s.cx.Post(func() {
			if s.epoch != epoch {
				return
			}
			if err == nil {
				s.prompts.Set(list)
			}
			s.ToastSuccess("已删除提示词")
		})
	}()
}

// SavePromptHistory persists a prompt Q&A turn on the server.
func (s *AppState) SavePromptHistory(promptID int64, input, output string) {
	if s.client == nil || promptID <= 0 {
		return
	}
	client := s.client
	epoch := s.epoch
	ctx := s.ctx
	go func() {
		reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if _, err := client.CreatePromptAskHistory(reqCtx, promptID, input, output); err == nil {
			if hist, err := client.PromptAskHistory(reqCtx, 50); err == nil {
				s.cx.Post(func() {
					if s.epoch == epoch {
						s.promptHistory.Set(hist.Items)
					}
				})
			}
		}
	}()
}

// DeletePromptHistory deletes a prompt history entry.
func (s *AppState) DeletePromptHistory(id int64) {
	if s.client == nil || id <= 0 {
		return
	}
	client := s.client
	epoch := s.epoch
	ctx := s.ctx
	go func() {
		reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err := client.DeletePromptAskHistory(reqCtx, id); err == nil {
			if hist, err := client.PromptAskHistory(reqCtx, 50); err == nil {
				s.cx.Post(func() {
					if s.epoch == epoch {
						s.promptHistory.Set(hist.Items)
					}
				})
			}
		}
	}()
}

// UpdateTask updates an existing task's fields offline-first.
func (s *AppState) UpdateTask(task api.Task, title, description, status string, priority int, dueDate, startDate *time.Time, allDay bool, categoryIDs []int64) error {
	return s.updateTaskInternal(task, title, description, status, priority, dueDate, startDate, task.EndTime, allDay, categoryIDs, task.RecurrenceRule, task.RecurrenceEndDate, task.ReminderPolicy, task.ReminderMinutesBefore, true)
}

// UpdateTaskQuiet updates an existing task without showing a toast (used for instant auto-save in detail view).
func (s *AppState) UpdateTaskQuiet(task api.Task, title, description, status string, priority int, dueDate, startDate *time.Time, allDay bool, categoryIDs []int64) error {
	return s.updateTaskInternal(task, title, description, status, priority, dueDate, startDate, task.EndTime, allDay, categoryIDs, task.RecurrenceRule, task.RecurrenceEndDate, task.ReminderPolicy, task.ReminderMinutesBefore, false)
}

// UpdateTaskFull updates all editable task attributes (including end_time, recurrence, and reminder) offline-first.
func (s *AppState) UpdateTaskFull(
	task api.Task,
	title, description, status string,
	priority int,
	dueDate, startDate, endDate *time.Time,
	allDay bool,
	categoryIDs []int64,
	recurrenceRule json.RawMessage,
	recurrenceEndDate *time.Time,
	reminderPolicy string,
	reminderMinutesBefore *int,
	showToast bool,
) error {
	return s.updateTaskInternal(task, title, description, status, priority, dueDate, startDate, endDate, allDay, categoryIDs, recurrenceRule, recurrenceEndDate, reminderPolicy, reminderMinutesBefore, showToast)
}

func (s *AppState) updateTaskInternal(
	task api.Task,
	title, description, status string,
	priority int,
	dueDate, startDate, endDate *time.Time,
	allDay bool,
	categoryIDs []int64,
	recurrenceRule json.RawMessage,
	recurrenceEndDate *time.Time,
	reminderPolicy string,
	reminderMinutesBefore *int,
	showToast bool,
) error {
	title = strings.TrimSpace(title)
	if title == "" {
		err := errors.New("任务标题不能为空")
		s.ToastError(err.Error())
		return err
	}
	if status == "" {
		status = "pending"
	}
	payload := map[string]any{
		"title":        title,
		"description":  description,
		"status":       status,
		"priority":     priority,
		"all_day":      allDay,
		"category_ids": nonNilInt64s(categoryIDs),
		"due_date":     nil,
		"start_time":   nil,
		"end_time":     nil,
	}
	if dueDate != nil {
		payload["due_date"] = dueDate.UTC().Format(time.RFC3339)
	}
	if startDate != nil {
		payload["start_time"] = startDate.UTC().Format(time.RFC3339)
	}
	if endDate != nil {
		payload["end_time"] = endDate.UTC().Format(time.RFC3339)
	}
	if len(recurrenceRule) > 0 && string(recurrenceRule) != "null" {
		payload["recurrence_rule"] = json.RawMessage(recurrenceRule)
	} else {
		payload["recurrence_rule"] = nil
	}
	if recurrenceEndDate != nil {
		payload["recurrence_end_date"] = recurrenceEndDate.UTC().Format(time.RFC3339)
	} else {
		payload["recurrence_end_date"] = nil
	}
	if reminderPolicy != "" {
		payload["reminder_policy"] = reminderPolicy
	} else {
		payload["reminder_policy"] = nil
	}
	if reminderMinutesBefore != nil {
		payload["reminder_minutes_before"] = *reminderMinutesBefore
	} else {
		payload["reminder_minutes_before"] = nil
	}
	_, err := s.queueTaskMutation("PUT", fmt.Sprintf("/tasks/%d", task.ID), payload, task.Revision)
	if err == nil && showToast {
		s.cx.PlayHaptic(core.HapticSuccess)
		s.ToastSuccess("已保存任务")
	}
	return err
}

// RescheduleTaskTomorrow moves an active task's due date to tomorrow (preserving time if not all-day).
func (s *AppState) RescheduleTaskTomorrow(task api.Task) {
	if task.ReadOnly {
		s.ToastInfo("外部日历任务为只读")
		return
	}
	loc := s.locationUntracked()
	now := s.now().In(loc)
	y, m, d := now.Date()
	hour, min := 0, 0
	allDay := true
	ref := domain.EffectiveDate(task)
	if ref != nil && !task.AllDay {
		localRef := ref.In(loc)
		if localRef.Hour() != 0 || localRef.Minute() != 0 {
			hour, min = localRef.Hour(), localRef.Minute()
			allDay = false
		}
	}
	tomorrow := time.Date(y, m, d, hour, min, 0, 0, loc).AddDate(0, 0, 1)
	// Every time the task has moves by the same amount, so a timed task keeps
	// its duration and start, end and due date stay consistent.
	shift := func(t *time.Time) *time.Time {
		if t == nil || ref == nil {
			return nil
		}
		moved := t.Add(tomorrow.Sub(*ref))
		return &moved
	}

	if task.Recurring() {
		// One occurrence moves; the series keeps its own schedule.
		if task.InstanceID == "" {
			s.ToastInfo("重复任务请在详情中调整")
			return
		}
		start, end := &tomorrow, shift(task.EndTime)
		if err := s.RescheduleOccurrence(task, start, end, allDay); err == nil {
			s.cx.PlayHaptic(core.HapticLight)
			original := task
			s.toastUndo(ui.ToastInfo, "本次已推迟至明天", func() {
				if err := s.RescheduleOccurrence(original, original.StartTime, original.EndTime, original.AllDay); err == nil {
					s.ToastInfo("已恢复原日期")
				}
			})
		}
		return
	}

	start, end, due := shift(task.StartTime), shift(task.EndTime), shift(task.DueDate)
	if ref == nil {
		due = &tomorrow
	}
	var catIDs []int64
	for _, c := range task.Categories {
		catIDs = append(catIDs, c.ID)
	}
	save := func(cur api.Task, due, start, end *time.Time, allDay bool) error {
		return s.updateTaskInternal(cur, cur.Title, cur.Description, cur.Status, cur.Priority, due, start, end, allDay, catIDs,
			cur.RecurrenceRule, cur.RecurrenceEndDate, cur.ReminderPolicy, cur.ReminderMinutesBefore, false)
	}
	if err := save(task, due, start, end, allDay); err == nil {
		s.cx.PlayHaptic(core.HapticLight)
		original := task
		s.toastUndo(ui.ToastInfo, "已推迟至明天", func() {
			cur := original
			if latest, ok := s.findTaskUntracked(original.ID); ok {
				cur = latest
			}
			if err := save(cur, original.DueDate, original.StartTime, original.EndTime, original.AllDay); err == nil {
				s.ToastInfo("已恢复原日期")
			}
		})
	}
}

// toastUndo shows a toast with an "撤销" action; swipes are fast and easy to
// trigger by accident, so every destructive-feeling list gesture can be undone.
func (s *AppState) toastUndo(kind ui.ToastType, title string, undo func()) {
	s.toaster.Show(ui.ToastContent{
		Type:     kind,
		Title:    title,
		Action:   "撤销",
		OnAction: undo,
		Duration: 4 * time.Second,
	})
}

// findTaskUntracked returns the latest local projection of task id without
// subscribing the caller.
func (s *AppState) findTaskUntracked(id int64) (api.Task, bool) {
	for _, t := range s.projectedTasks.GetUntracked() {
		if t.ID == id {
			return t, true
		}
	}
	return api.Task{}, false
}

// ToggleTaskStatus toggles a task between completed and pending (supports recurring next occurrence too).
func (s *AppState) ToggleTaskStatus(task api.Task) {
	if task.ReadOnly {
		s.ToastInfo("外部日历任务为只读")
		return
	}
	nextStatus := "completed"
	if task.Status == "completed" {
		nextStatus = "pending"
	}
	payload := map[string]any{"status": nextStatus}
	if task.Recurring() && task.InstanceID != "" {
		payload["instance_id"] = task.InstanceID
		if task.OccurrenceDate != "" {
			payload["occurrence_date"] = task.OccurrenceDate
		}
	}
	if _, err := s.queueTaskMutation("PATCH", fmt.Sprintf("/tasks/%d/status", task.ID), payload, task.Revision); err == nil {
		if nextStatus == "completed" {
			s.cx.PlayHaptic(core.HapticSuccess)
			done := task
			done.Status = nextStatus
			s.toastUndo(ui.ToastSuccess, "已完成任务", func() {
				if latest, ok := s.findTaskUntracked(done.ID); ok {
					done.Revision = latest.Revision
				}
				s.ToggleTaskStatus(done)
			})
		} else {
			s.cx.PlayHaptic(core.HapticSelection)
		}
	}
}

// SetOccurrenceStatus changes the status of one recurring occurrence only.
// A plain PUT with "status" would change the whole series on the server
// (every later occurrence would end), so instances always go through
// PATCH /status with their instance_id and occurrence_date.
func (s *AppState) SetOccurrenceStatus(task api.Task, status string) error {
	if task.ReadOnly {
		s.ToastInfo("外部日历任务为只读")
		return errors.New("read-only task")
	}
	payload := map[string]any{"status": status, "instance_id": task.InstanceID}
	if task.OccurrenceDate != "" {
		payload["occurrence_date"] = task.OccurrenceDate
	}
	_, err := s.queueTaskMutation("PATCH", fmt.Sprintf("/tasks/%d/status", task.ID), payload, task.Revision)
	return err
}

// UpdateOccurrence saves edits made on one recurring occurrence. With the
// occurrence's instance_id the server keeps title and description for that
// occurrence alone; any other field in fields (priority, categories,
// recurrence, reminder) is a series field and changes the series. Schedule
// changes go through RescheduleOccurrence instead.
func (s *AppState) UpdateOccurrence(task api.Task, fields map[string]any, showToast bool) error {
	payload := map[string]any{"instance_id": task.InstanceID}
	if task.OccurrenceDate != "" {
		payload["occurrence_date"] = task.OccurrenceDate
	}
	for k, v := range fields {
		payload[k] = v
	}
	_, err := s.queueTaskMutation("PUT", fmt.Sprintf("/tasks/%d", task.ID), payload, task.Revision)
	if err == nil && showToast {
		s.cx.PlayHaptic(core.HapticSuccess)
		s.ToastSuccess("已保存本次")
	}
	return err
}

// RescheduleOccurrence moves one recurring occurrence without touching the
// series' own start (a nil start restores the series' time for it).
func (s *AppState) RescheduleOccurrence(task api.Task, start, end *time.Time, allDay bool) error {
	payload := map[string]any{"instance_id": task.InstanceID, "all_day": allDay}
	if task.OccurrenceDate != "" {
		payload["occurrence_date"] = task.OccurrenceDate
	}
	if start == nil {
		payload["reset_schedule"] = true
	} else {
		payload["start_time"] = start.UTC().Format(time.RFC3339)
		if end != nil {
			payload["end_time"] = end.UTC().Format(time.RFC3339)
		}
	}
	_, err := s.queueTaskMutation("PATCH", fmt.Sprintf("/tasks/%d/occurrences/schedule", task.ID), payload, task.Revision)
	return err
}

// NextPendingOccurrence returns the series' next pending occurrence after
// from, once the server's refreshed next-occurrence list has it.
func (s *AppState) NextPendingOccurrence(from api.Task) (api.Task, bool) {
	var best api.Task
	found := false
	for _, t := range s.projectedTasks.Get() {
		if t.ID != from.ID || t.InstanceID == "" || t.InstanceID == from.InstanceID ||
			t.Status != "pending" || t.OccurrenceDate <= from.OccurrenceDate {
			continue
		}
		if !found || t.OccurrenceDate < best.OccurrenceDate {
			best, found = t, true
		}
	}
	return best, found
}

// DeleteTask deletes a task offline-first.
func (s *AppState) DeleteTask(task api.Task) error {
	if task.ReadOnly {
		err := errors.New("外部日历任务不可删除")
		s.ToastError(err.Error())
		return err
	}
	_, err := s.queueTaskMutation("DELETE", fmt.Sprintf("/tasks/%d", task.ID), nil, task.Revision)
	if err == nil {
		s.cx.PlayHaptic(core.HapticMedium)
		s.ToastSuccess("已删除任务")
	}
	return err
}

// SaveCategory creates or updates a category offline-first.
func (s *AppState) SaveCategory(cat api.Category) error {
	method := "PUT"
	if cat.ID == 0 {
		method = "POST"
	}
	cat.Name = strings.TrimSpace(cat.Name)
	if cat.Color == "" {
		cat.Color = categoryColorPresets[0]
	}
	next, err := syncer.QueueCategory(s.cache.GetUntracked(), method, cat)
	if err != nil {
		s.ToastError(err.Error())
		return err
	}
	s.cache.Set(next)
	snapshot := syncer.Clone(next)
	go func() {
		_ = s.persist.SaveCache(snapshot)
	}()
	s.cx.PlayHaptic(core.HapticSuccess)
	if method == "POST" {
		s.ToastSuccess("已创建分类")
	} else {
		s.ToastSuccess("已更新分类")
	}
	s.flushOutboxAsync()
	return nil
}

// DeleteCategory deletes a category offline-first.
func (s *AppState) DeleteCategory(cat api.Category) error {
	next, err := syncer.QueueCategory(s.cache.GetUntracked(), "DELETE", cat)
	if err != nil {
		s.ToastError(err.Error())
		return err
	}
	if s.selectedCategoryID.GetUntracked() == cat.ID {
		s.selectedCategoryID.Set(0)
	}
	s.cache.Set(next)
	snapshot := syncer.Clone(next)
	go func() {
		_ = s.persist.SaveCache(snapshot)
	}()
	s.cx.PlayHaptic(core.HapticMedium)
	s.ToastSuccess("已删除分类")
	s.flushOutboxAsync()
	return nil
}

// ResolveConflictOverwrite re-queues a conflicted task mutation with the latest server revision.
func (s *AppState) ResolveConflictOverwrite(opID string) {
	next, err := syncer.Resolve(s.cache.GetUntracked(), opID)
	if err != nil {
		s.ToastError(err.Error())
		return
	}
	s.cache.Set(next)
	snapshot := syncer.Clone(next)
	go func() {
		_ = s.persist.SaveCache(snapshot)
	}()
	s.ToastInfo("已重新排队，正在覆盖服务器版本")
	s.flushOutboxAsync()
}

// DiscardTaskMutations drops all pending mutations for a given taskID.
func (s *AppState) DiscardTaskMutations(taskID int64) {
	next := syncer.Discard(s.cache.GetUntracked(), taskID)
	s.cache.Set(next)
	snapshot := syncer.Clone(next)
	go func() {
		_ = s.persist.SaveCache(snapshot)
	}()
	s.ToastInfo("已放弃该任务的本地待同步修改")
}

// DiscardCategoryMutation drops pending category mutations for a given categoryID.
func (s *AppState) DiscardCategoryMutation(categoryID int64) {
	next := syncer.DiscardCategory(s.cache.GetUntracked(), categoryID)
	s.cache.Set(next)
	snapshot := syncer.Clone(next)
	go func() {
		_ = s.persist.SaveCache(snapshot)
	}()
	s.ToastInfo("已放弃该分类的本地修改")
}

// FindTask looks up the latest effective task by ID.
func (s *AppState) FindTask(id int64) (api.Task, bool) {
	for _, t := range s.projectedTasks.Get() {
		if t.ID == id {
			return t, true
		}
	}
	return api.Task{}, false
}

// TaskHasPending reports whether taskID has unacknowledged local mutations.
func (s *AppState) TaskHasPending(taskID int64) bool {
	for _, op := range s.cache.Get().Outbox {
		if op.TaskID == taskID {
			return true
		}
	}
	return false
}

func nonNilInt64s(in []int64) []int64 {
	if in == nil {
		return []int64{}
	}
	return in
}
