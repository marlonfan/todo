package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"nsgo-todo/internal/api"
)

func TestMain(m *testing.M) {
	nsgotest.Main(m)
}

type fakeTodoServer struct {
	mu         sync.Mutex
	nextTaskID int64
	nextCatID  int64
	seq        int64
	tasks      []api.Task
	categories []api.Category
	user       api.User
	// next is the server's next pending occurrence per recurring series.
	next []api.Occurrence
	// occurrencePatches records PATCH /status bodies scoped to an instance;
	// seriesStatusWrites counts writes that changed a recurring series' own
	// status (which would end every later occurrence).
	occurrencePatches  []string
	seriesStatusWrites int
	// descriptionWrites records the description each task PUT carried, and
	// putFields the JSON keys of each task PUT.
	descriptionWrites []string
	putFields         [][]string
}

func newFakeTodoServer(t *testing.T) (*httptest.Server, *fakeTodoServer) {
	t.Helper()
	now := time.Date(2026, 11, 22, 6, 0, 0, 0, time.UTC)
	todayDue := time.Date(2026, 11, 22, 10, 0, 0, 0, time.UTC) // 18:00 Asia/Shanghai on 2026-11-22

	f := &fakeTodoServer{
		nextTaskID: 10,
		nextCatID:  10,
		seq:        1,
		user: api.User{
			ID:       1,
			Username: "marlon",
			Email:    "marlon@example.com",
			Timezone: "Asia/Shanghai",
		},
		categories: []api.Category{
			{ID: 1, Name: "工作", Emoji: "💼", Color: "#C46849"},
		},
		tasks: []api.Task{
			{
				ID:        1,
				Title:     "发布 NSGo 安卓初版",
				Status:    "pending",
				Priority:  3,
				Revision:  1,
				DueDate:   &todayDue,
				AllDay:    true,
				CreatedAt: now,
				UpdatedAt: now,
				Categories: []api.Category{
					{ID: 1, Name: "工作", Emoji: "💼", Color: "#C46849"},
				},
			},
			{
				ID:          2,
				Title:       "整理周报草稿",
				Description: "### 本周进展\n- [x] 完成架构设计\n- [ ] 发送给团队审阅",
				Status:      "pending",
				Priority:    1,
				Revision:    1,
				CreatedAt:   now,
				UpdatedAt:   now,
			},
		},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/auth/login", func(w http.ResponseWriter, r *http.Request) {
		var req map[string]string
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req["username"] != "marlon" || req["password"] != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "用户名或密码错误"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token": "test-jwt-token",
			"user":  f.user,
		})
	})

	mux.HandleFunc("/api/auth/me", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(f.user)
	})

	mux.HandleFunc("/api/ai/config", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"configured": true,
			"config": api.AIConfig{
				Protocol: api.AIProtocolOpenAI,
				BaseURL:  "https://api.openai.com/v1",
				APIKey:   "sk-demo",
				ModelID:  "gpt-4o-mini",
			},
		})
	})

	mux.HandleFunc("/api/categories", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(f.categories)
		case http.MethodPost:
			var c api.Category
			_ = json.NewDecoder(r.Body).Decode(&c)
			f.nextCatID++
			c.ID = f.nextCatID
			f.categories = append(f.categories, c)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(c)
		}
	})

	mux.HandleFunc("/api/categories/sync", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		var req struct {
			Method string       `json:"method"`
			Name   string       `json:"name"`
			Emoji  string       `json:"emoji"`
			Color  string       `json:"color"`
			ID     int64        `json:"id"`
			Cat    api.Category `json:"category"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Name != "" {
			f.nextCatID++
			c := api.Category{ID: f.nextCatID, Name: req.Name, Emoji: req.Emoji, Color: req.Color}
			f.categories = append(f.categories, c)
			_ = json.NewEncoder(w).Encode(map[string]any{"category": c})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})

	mux.HandleFunc("/api/tasks/sync", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		cursor := r.URL.Query().Get("cursor")
		if cursor == "" || cursor == "v1:0" {
			_ = json.NewEncoder(w).Encode(api.TaskChanges{
				Tasks:      f.tasks,
				NextCursor: "v1:" + strconv.FormatInt(f.seq, 10),
				HasMore:    false,
			})
			return
		}
		_ = json.NewEncoder(w).Encode(api.TaskChanges{
			NextCursor: "v1:" + strconv.FormatInt(f.seq, 10),
			HasMore:    false,
		})
	})

	mux.HandleFunc("/api/tasks/next-occurrences", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		next := f.next
		if next == nil {
			next = []api.Occurrence{}
		}
		_ = json.NewEncoder(w).Encode(next)
	})

	mux.HandleFunc("/api/calendar", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]api.CalendarEvent{})
	})

	mux.HandleFunc("/api/prompts/history", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(api.PromptAskHistoryPage{Items: []api.PromptAskHistory{}, HasMore: false})
		case http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(api.PromptAskHistory{ID: 1, Status: "completed"})
		}
	})

	mux.HandleFunc("/api/prompts/history/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})

	mux.HandleFunc("/api/prompts", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode([]api.Prompt{
				{ID: 1, Title: "拆分复杂任务", Content: "把{{input}}拆成可执行的 3 个步骤"},
			})
		case http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(api.Prompt{ID: 2, Title: "新模板", Content: "请分析 {{input}}"})
		}
	})

	mux.HandleFunc("/api/prompts/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_ = json.NewEncoder(w).Encode(api.Prompt{ID: 1, Title: "拆分复杂任务"})
	})

	mux.HandleFunc("/api/tasks", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(f.tasks)
		case http.MethodPost:
			var body struct {
				Title       string     `json:"title"`
				Description string     `json:"description"`
				Status      string     `json:"status"`
				Priority    int        `json:"priority"`
				AllDay      bool       `json:"all_day"`
				DueDate     *time.Time `json:"due_date"`
				StartTime   *time.Time `json:"start_time"`
				CategoryIDs []int64    `json:"category_ids"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.nextTaskID++
			f.seq++
			now := time.Now().UTC()
			created := api.Task{
				ID:          f.nextTaskID,
				Title:       body.Title,
				Description: body.Description,
				Status:      "pending",
				Priority:    body.Priority,
				AllDay:      body.AllDay,
				DueDate:     body.DueDate,
				StartTime:   body.StartTime,
				Revision:    1,
				CreatedAt:   now,
				UpdatedAt:   now,
			}
			for _, cid := range body.CategoryIDs {
				for _, c := range f.categories {
					if c.ID == cid {
						created.Categories = append(created.Categories, c)
					}
				}
			}
			f.tasks = append(f.tasks, created)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(created)
		}
	})

	mux.HandleFunc("/api/tasks/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		rest := strings.TrimPrefix(r.URL.Path, "/api/tasks/")
		parts := strings.Split(rest, "/")
		id, _ := strconv.ParseInt(parts[0], 10, 64)
		idx := -1
		for i := range f.tasks {
			if f.tasks[i].ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if len(parts) == 2 && parts[1] == "activities" && r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode([]api.TaskActivity{
				{
					ID:           1,
					TaskID:       id,
					OccurredAt:   f.tasks[idx].UpdatedAt,
					CreatedAt:    f.tasks[idx].UpdatedAt,
					SubmitSource: "android",
					Changes:      map[string]api.TaskActivityFieldChange{"priority": {From: 1, To: 3}},
				},
			})
			return
		}
		if len(parts) == 2 && parts[1] == "status" && r.Method == http.MethodPatch {
			var body struct {
				Status     string `json:"status"`
				InstanceID string `json:"instance_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.InstanceID != "" {
				// One occurrence: the series stays pending and the next
				// occurrence becomes the following day's.
				f.occurrencePatches = append(f.occurrencePatches, body.InstanceID+"="+body.Status)
				for i, occ := range f.next {
					if occ.TaskID == id && occ.InstanceID == body.InstanceID {
						after := occ
						after.StartTime = occ.StartTime.AddDate(0, 0, 1)
						after.OriginalDate = occ.OriginalDate.AddDate(0, 0, 1)
						after.InstanceID = fmt.Sprintf("%d_%s", id, after.OriginalDate.Format("20060102"))
						f.next[i] = after
					}
				}
				f.tasks[idx].Revision++
				f.seq++
				_ = json.NewEncoder(w).Encode(f.tasks[idx])
				return
			}
			if len(f.tasks[idx].RecurrenceRule) > 0 && body.Status != f.tasks[idx].Status {
				f.seriesStatusWrites++
			}
			f.tasks[idx].Status = body.Status
			f.tasks[idx].Revision++
			f.seq++
			_ = json.NewEncoder(w).Encode(f.tasks[idx])
			return
		}
		if len(parts) == 1 && r.Method == http.MethodPut {
			var body struct {
				Title       string `json:"title"`
				Description string `json:"description"`
				Status      string `json:"status"`
				Priority    int    `json:"priority"`
			}
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &body)
			var keys map[string]json.RawMessage
			_ = json.Unmarshal(raw, &keys)
			names := make([]string, 0, len(keys))
			for k := range keys {
				names = append(names, k)
			}
			sort.Strings(names)
			f.putFields = append(f.putFields, names)
			f.descriptionWrites = append(f.descriptionWrites, body.Description)
			f.tasks[idx].Title = body.Title
			f.tasks[idx].Description = body.Description
			if body.Status != "" && len(f.tasks[idx].RecurrenceRule) > 0 && body.Status != f.tasks[idx].Status {
				f.seriesStatusWrites++
			}
			if body.Status != "" {
				f.tasks[idx].Status = body.Status
			}
			f.tasks[idx].Priority = body.Priority
			f.tasks[idx].Revision++
			f.seq++
			_ = json.NewEncoder(w).Encode(f.tasks[idx])
			return
		}
		if len(parts) == 1 && r.Method == http.MethodDelete {
			f.tasks = append(f.tasks[:idx], f.tasks[idx+1:]...)
			f.seq++
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, f
}

func TestMobileEndToEndFlow(t *testing.T) {
	srv, _ := newFakeTodoServer(t)

	app := nsgotest.Start(
		t,
		RootWithOptions(Options{DefaultServer: srv.URL}),
		nsgotest.Size(390, 844),
		nsgotest.WallTime(time.Date(2026, 11, 22, 8, 0, 0, 0, time.UTC)), // 16:00 Asia/Shanghai
	)

	// 1. Login screen renders and logs in
	app.WaitFor("id:auth-username", 2*time.Second)
	app.Type("id:auth-username", "marlon")
	app.Type("id:auth-password", "secret")
	app.Press("id:auth-submit")

	// 2. Tasks tab loads with today's task from fake server
	app.WaitFor("text:发布 NSGo 安卓初版", 3*time.Second)

	// 3. Quick-add a new task via FAB -> bottom sheet
	app.Press("id:tasks-fab-add")
	app.WaitFor("id:quick-title-input", 2*time.Second)
	app.Type("id:quick-title-input", "买咖啡豆")
	app.Press("id:quick-submit-btn")
	app.WaitFor("text:买咖啡豆", 3*time.Second)

	// 4. Open left navigation drawer, switch to All filter, and verify inbox task appears
	app.Press("id:tasks-drawer-btn")
	app.WaitFor("id:drawer-filter-all", 2*time.Second)
	app.Press("id:drawer-filter-all")
	app.WaitFor("text:整理周报草稿", 2*time.Second)

	// 5. Open task detail: the description is live rich text (as on macOS),
	// with a Markdown source mode; then edit & save
	app.Press("label:整理周报草稿")
	app.WaitFor("id:detail-desc-editor", 2*time.Second)
	app.WaitFor("text:本周进展", 2*time.Second)
	app.WaitFor("text:完成架构设计", 2*time.Second)
	app.Press("id:detail-desc-mode-toggle")
	app.WaitFor("id:detail-desc-input", 2*time.Second)
	app.Press("id:detail-desc-mode-toggle")
	app.WaitFor("id:detail-desc-editor", 2*time.Second)
	app.Clear("id:detail-title-input")
	app.Type("id:detail-title-input", "整理周报并发送")
	app.Press("id:detail-save-btn")
	app.WaitFor("text:整理周报并发送", 3*time.Second)

	// 6. Toggle completion (with celebration animation) and verify it moves to Completed filter via left drawer
	app.Press("label:切换完成 发布 NSGo 安卓初版")
	app.Advance(400 * time.Millisecond)
	app.Press("id:tasks-drawer-btn")
	app.WaitFor("id:drawer-filter-completed", 2*time.Second)
	app.Press("id:drawer-filter-completed")
	app.WaitFor("text:发布 NSGo 安卓初版", 3*time.Second)

	// 6b. The completion toast offers undo; undoing restores it to pending,
	// so it leaves the Completed filter, and completing again brings it back.
	app.WaitFor("text:已完成任务", 2*time.Second)
	app.Press("label:撤销")
	app.WaitUntil(3*time.Second, func() bool { return !app.Exists("text:发布 NSGo 安卓初版") })
	app.Press("id:tasks-drawer-btn")
	app.WaitFor("id:drawer-filter-all", 2*time.Second)
	app.Press("id:drawer-filter-all")
	app.WaitFor("label:切换完成 发布 NSGo 安卓初版", 2*time.Second)
	app.Press("label:切换完成 发布 NSGo 安卓初版")
	app.Advance(400 * time.Millisecond)
	app.Press("id:tasks-drawer-btn")
	app.WaitFor("id:drawer-filter-completed", 2*time.Second)
	app.Press("id:drawer-filter-completed")
	app.WaitFor("text:发布 NSGo 安卓初版", 3*time.Second)

	// 7. Navigate to Calendar tab (V5 full-bleed 7-col grid) and AI Prompts tab
	app.Press("role:tab 日历")
	app.WaitFor("id:calendar-mode-month", 2*time.Second)

	app.Press("role:tab AI")
	app.WaitFor("id:prompts-add-btn", 2*time.Second)
	app.WaitFor("text:拆分复杂任务", 2*time.Second)

	// 8. Navigate to 我的 -> 分类管理 -> create a new category -> back -> 同步中心 -> back
	app.Press("role:tab 我的")
	app.WaitFor("id:settings-categories-row", 2*time.Second)
	app.Press("id:settings-categories-row")
	app.WaitFor("id:categories-add-btn", 2*time.Second)
	app.Press("id:categories-add-btn")
	app.WaitFor("id:category-name-input", 2*time.Second)
	app.Type("id:category-name-input", "阅读")
	app.Press("id:category-save-btn")
	app.WaitFor("text:阅读", 3*time.Second)
	app.Press("label:返回")

	app.WaitFor("id:settings-sync-row", 2*time.Second)
	app.Press("id:settings-sync-row")
	app.WaitFor("id:sync-now-btn", 2*time.Second)
	app.Press("label:返回")

	// 9. Verify inline theme switch, AI config synced & save Doubao ASR settings
	app.WaitFor("id:theme-dark", 2*time.Second)
	app.Press("id:theme-dark")
	app.Press("id:theme-light")
	app.WaitFor("text:已同步 · gpt-4o-mini", 3*time.Second)
	app.Press("id:settings-voice-asr-row")
	app.WaitFor("id:doubao-appid-input", 2*time.Second)
	app.Type("id:doubao-appid-input", "685343")
	app.Type("id:doubao-appkey-input", "secret-key")
	app.Type("id:doubao-deviceid-input", "1234567890123")
	app.Press("id:doubao-save-btn")
	app.WaitFor("text:已配置 · 长按 + 可语音新建", 3*time.Second)
}

func TestAndroidWarmTabBarAndDefaultServer(t *testing.T) {
	// Verify default server is https://todo.marlon.life
	if api.DefaultServer != "https://todo.marlon.life" {
		t.Fatalf("expected DefaultServer https://todo.marlon.life, got %q", api.DefaultServer)
	}

	srv, _ := newFakeTodoServer(t)

	app := nsgotest.Start(
		t,
		RootWithOptions(Options{DefaultServer: srv.URL}),
		nsgotest.Size(390, 844),
		nsgotest.WallTime(time.Date(2026, 11, 22, 8, 0, 0, 0, time.UTC)),
		nsgotest.Environment(core.Environment{
			OS:    core.OSAndroid,
			Idiom: core.IdiomPhone,
		}),
	)

	app.WaitFor("id:auth-username", 2*time.Second)
	app.Type("id:auth-username", "marlon")
	app.Type("id:auth-password", "secret")
	app.Press("id:auth-submit")
	app.WaitFor("text:发布 NSGo 安卓初版", 3*time.Second)

	// Verify our bespoke compact warm tab bar (<= 56pt height) is mounted and works on Android
	bar := app.Find("id:tab-bar")
	if h := bar.Bounds().Size.Height; h <= 0 || h > 56 {
		t.Fatalf("expected compact warm tab bar height <= 56pt, got %v", h)
	}
	app.Press("role:tab 日历")
	app.WaitFor("id:calendar-mode-month", 2*time.Second)
}

func TestV5FullBleedThemeAndDetailControls(t *testing.T) {
	// The palette matches the macOS client's warm editorial tokens.
	theme := TodoTheme()
	if theme.Light.Background != core.RGB(0xFAF9F6) || theme.Dark.Background != core.RGB(0x181715) {
		t.Fatalf("expected warm canvases #FAF9F6/#181715, got %v/%v", theme.Light.Background, theme.Dark.Background)
	}
	if theme.Light.Accent != core.RGB(0xC46849) || theme.Dark.Accent != core.RGB(0xD67E60) {
		t.Fatalf("expected terracotta accents #C46849/#D67E60, got %v/%v", theme.Light.Accent, theme.Dark.Accent)
	}
	if theme.Light.Colors["inset"] != core.RGB(0xF5F3EE) {
		t.Fatalf("expected warm inset #F5F3EE, got %v", theme.Light.Colors["inset"])
	}

	srv, _ := newFakeTodoServer(t)

	app := nsgotest.Start(
		t,
		RootWithOptions(Options{DefaultServer: srv.URL}),
		nsgotest.Size(390, 844),
		nsgotest.WallTime(time.Date(2026, 11, 22, 8, 0, 0, 0, time.UTC)),
	)

	app.WaitFor("id:auth-username", 2*time.Second)
	app.Type("id:auth-username", "marlon")
	app.Type("id:auth-password", "secret")
	app.Press("id:auth-submit")
	app.WaitFor("text:发布 NSGo 安卓初版", 3*time.Second)

	// Switch filter directly via inline underline filter tabs without opening drawer
	app.WaitFor("id:tasks-tab-all", 2*time.Second)
	app.Press("id:tasks-tab-all")
	app.WaitFor("text:整理周报草稿", 2*time.Second)

	// Open detail page and verify compact icon chips + 03a-03e bottom sheets
	app.Press("label:整理周报草稿")
	app.WaitFor("id:detail-pill-due", 2*time.Second)
	app.WaitFor("id:detail-pill-recurrence", 2*time.Second)
	app.WaitFor("id:detail-pill-reminder", 2*time.Second)
	app.WaitFor("id:detail-pill-priority", 2*time.Second)
	app.WaitFor("id:detail-pill-category", 2*time.Second)
	app.WaitFor("id:detail-pill-status", 2*time.Second)
	app.WaitFor("id:detail-history-btn", 2*time.Second)

	// 03a due/time sheet
	app.Press("id:detail-pill-due")
	app.WaitFor("text:设置时间", 2*time.Second)
	app.WaitFor("text:全天任务", 2*time.Second)
	app.Press("label:确定")

	// 03b recurrence sheet
	app.Press("id:detail-pill-recurrence")
	app.WaitFor("text:重复规则", 2*time.Second)
	app.WaitFor("text:每周", 2*time.Second)
	app.Press("label:确定")

	// 03c reminder sheet
	app.Press("id:detail-pill-reminder")
	app.WaitFor("text:提醒与通知", 2*time.Second)
	app.Press("label:确定")

	// 03d priority/category sheet
	app.Press("id:detail-pill-category")
	app.WaitFor("text:分类与优先级", 2*time.Second)
	app.Press("label:确定")

	// 03e history sheet
	app.Press("id:detail-history-btn")
	app.WaitFor("id:detail-history-sheet", 2*time.Second)
	app.WaitFor("text:任务动态与详情", 2*time.Second)
}

func TestV5SheetKeyboardInset(t *testing.T) {
	srv, _ := newFakeTodoServer(t)

	app := nsgotest.Start(
		t,
		RootWithOptions(Options{DefaultServer: srv.URL}),
		nsgotest.Size(390, 844),
		nsgotest.WallTime(time.Date(2026, 11, 22, 8, 0, 0, 0, time.UTC)),
		nsgotest.Environment(core.Environment{
			OS:             core.OSAndroid,
			Idiom:          core.IdiomPhone,
			KeyboardHeight: 320,
		}),
	)

	app.WaitFor("id:auth-username", 2*time.Second)
	app.Type("id:auth-username", "marlon")
	app.Type("id:auth-password", "secret")
	app.Press("id:auth-submit")
	app.WaitFor("text:发布 NSGo 安卓初版", 3*time.Second)

	app.Press("id:tasks-fab-add")
	app.WaitFor("id:quick-submit-btn", 2*time.Second)
	btn := app.Find("id:quick-submit-btn")
	// With KeyboardHeight=320 on an 844pt viewport, the submit button must sit above the keyboard (y+h <= 524)
	bottom := btn.Bounds().Origin.Y + btn.Bounds().Size.Height
	if bottom > 524 {
		t.Fatalf("expected quick-submit-btn above 320pt keyboard (bottom <= 524), got bottom=%v", bottom)
	}
}

// Skipping one occurrence from the detail must only skip that occurrence and
// then show the series' next one; it must never change the series' status.
func TestDetailSkipOccurrenceAdvancesToNextAndKeepsSeries(t *testing.T) {
	srv, f := newFakeTodoServer(t)
	shanghai := time.FixedZone("CST", 8*3600)
	anchor := time.Date(2026, 11, 1, 10, 0, 0, 0, shanghai)
	todayStart := time.Date(2026, 11, 22, 10, 0, 0, 0, shanghai)
	f.mu.Lock()
	f.tasks = append(f.tasks, api.Task{ID: 50, Title: "每日站会", Status: "pending", Revision: 1, StartTime: &anchor, RecurrenceRule: json.RawMessage(`{"freq":"daily","interval":1}`)})
	f.next = []api.Occurrence{{TaskID: 50, InstanceID: "50_20261122", Title: "每日站会", Status: "pending", StartTime: todayStart, OriginalDate: time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)}}
	f.mu.Unlock()

	app := nsgotest.Start(t, RootWithOptions(Options{DefaultServer: srv.URL}), nsgotest.Size(390, 844),
		nsgotest.WallTime(time.Date(2026, 11, 22, 8, 0, 0, 0, time.UTC)))
	settleBackgroundWrites(t)
	app.WaitFor("id:auth-username", 2*time.Second)
	app.Type("id:auth-username", "marlon")
	app.Type("id:auth-password", "secret")
	app.Press("id:auth-submit")
	app.WaitFor("text:每日站会", 3*time.Second)
	app.Press("label:每日站会")
	app.WaitFor("id:detail-pill-status", 2*time.Second)
	app.Press("id:detail-pill-status")
	app.WaitFor("id:status-skipped", 2*time.Second)
	app.Press("id:status-skipped")

	app.WaitUntil(5*time.Second, func() bool { return app.Exists("text:已切到下一次") })
	f.mu.Lock()
	patches, seriesWrites := append([]string(nil), f.occurrencePatches...), f.seriesStatusWrites
	f.mu.Unlock()
	app.Advance(2 * time.Second)
	app.Settle()
	if len(patches) != 1 || patches[0] != "50_20261122=skipped" {
		t.Fatalf("expected one occurrence-scoped skip, got %v", patches)
	}
	if seriesWrites != 0 {
		t.Fatalf("skipping an occurrence changed the series status %d time(s)", seriesWrites)
	}
}

// The description edits as live rich text: opening it changes nothing, and
// typing saves the Markdown on its own after a pause, line breaks intact.
func TestDetailDescriptionEditsInPlaceAndAutosaves(t *testing.T) {
	srv, f := newFakeTodoServer(t)
	app := nsgotest.Start(t, RootWithOptions(Options{DefaultServer: srv.URL}), nsgotest.Size(390, 844),
		nsgotest.WallTime(time.Date(2026, 11, 22, 8, 0, 0, 0, time.UTC)))
	settleBackgroundWrites(t)
	app.WaitFor("id:auth-username", 2*time.Second)
	app.Type("id:auth-username", "marlon")
	app.Type("id:auth-password", "secret")
	app.Press("id:auth-submit")
	app.WaitFor("text:发布 NSGo 安卓初版", 3*time.Second)
	app.Press("id:tasks-drawer-btn")
	app.WaitFor("id:drawer-filter-all", 2*time.Second)
	app.Press("id:drawer-filter-all")
	app.WaitFor("text:整理周报草稿", 2*time.Second)

	f.mu.Lock()
	var original string
	for _, task := range f.tasks {
		if task.Title == "整理周报草稿" {
			original = task.Description
		}
	}
	f.mu.Unlock()

	app.Press("label:整理周报草稿")
	app.WaitFor("id:detail-desc-editor", 2*time.Second)
	app.Advance(2 * time.Second)
	f.mu.Lock()
	opened := len(f.descriptionWrites)
	f.mu.Unlock()
	if opened != 0 {
		t.Fatalf("opening the description rewrote it: %q", f.descriptionWrites)
	}

	app.Press("text:完成架构设计")
	app.Settle()
	app.Type("id:detail-desc-editor >> role:textbox", "并评审")
	app.WaitFor("id:desc-toolbar", 2*time.Second)
	app.Advance(1500 * time.Millisecond)
	app.WaitUntil(3*time.Second, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.descriptionWrites) > 0
	})
	f.mu.Lock()
	got := f.descriptionWrites[len(f.descriptionWrites)-1]
	f.mu.Unlock()
	// Let the background sync finish before the test's directory goes.
	app.Advance(2 * time.Second)
	app.Settle()
	if !strings.Contains(got, "完成架构设计并评审") {
		t.Fatalf("autosaved description misses the edit: %q", got)
	}
	// Only the edit changes; blocks are written apart by a blank line, which
	// renders the same.
	want := strings.Replace(strings.Replace(original, "完成架构设计", "完成架构设计并评审", 1), "### 本周进展\n", "### 本周进展\n\n", 1)
	if got != want {
		t.Fatalf("autosave changed more than the edit:\n got %q\nwant %q", got, want)
	}
}

// settleBackgroundWrites gives the app's fire-and-forget cache writes time to
// land before the test's data directory is removed.
func settleBackgroundWrites(t *testing.T) {
	t.Cleanup(func() { time.Sleep(300 * time.Millisecond) })
}

// Editing one occurrence's title must save it for that occurrence only and
// leave the series alone: no schedule, status or other series field is sent.
func TestDetailOccurrenceEditKeepsSeriesSchedule(t *testing.T) {
	srv, f := newFakeTodoServer(t)
	shanghai := time.FixedZone("CST", 8*3600)
	anchor := time.Date(2026, 11, 1, 10, 0, 0, 0, shanghai)
	todayStart := time.Date(2026, 11, 22, 10, 0, 0, 0, shanghai)
	f.mu.Lock()
	f.tasks = append(f.tasks, api.Task{ID: 50, Title: "每日站会", Status: "pending", Revision: 1, StartTime: &anchor, RecurrenceRule: json.RawMessage(`{"freq":"daily","interval":1}`)})
	f.next = []api.Occurrence{{TaskID: 50, InstanceID: "50_20261122", Title: "每日站会", Status: "pending", StartTime: todayStart, OriginalDate: time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)}}
	f.mu.Unlock()

	app := nsgotest.Start(t, RootWithOptions(Options{DefaultServer: srv.URL}), nsgotest.Size(390, 844),
		nsgotest.WallTime(time.Date(2026, 11, 22, 8, 0, 0, 0, time.UTC)))
	settleBackgroundWrites(t)
	app.WaitFor("id:auth-username", 2*time.Second)
	app.Type("id:auth-username", "marlon")
	app.Type("id:auth-password", "secret")
	app.Press("id:auth-submit")
	app.WaitFor("text:每日站会", 3*time.Second)
	app.Press("label:每日站会")
	app.WaitFor("id:detail-title-input", 2*time.Second)
	app.Clear("id:detail-title-input")
	app.Type("id:detail-title-input", "每日站会（改到线上）")
	app.Press("id:detail-save-btn")
	app.WaitUntil(3*time.Second, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.putFields) > 0
	})
	f.mu.Lock()
	fields := slices.Clone(f.putFields)
	patches := slices.Clone(f.occurrencePatches)
	f.mu.Unlock()
	app.Advance(2 * time.Second)
	app.Settle()
	if len(fields) != 1 || !slices.Equal(fields[0], []string{"instance_id", "occurrence_date", "title"}) {
		t.Fatalf("an occurrence title edit must only send its own fields, got %v", fields)
	}
	if len(patches) != 0 {
		t.Fatalf("a title edit must not change any status: %v", patches)
	}
}
