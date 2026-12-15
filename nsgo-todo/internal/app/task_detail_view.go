package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"nsgo-todo/internal/api"
	"nsgo-todo/internal/domain"
	"nsgo-todo/internal/voice"
)

func timeToDateValue(t *time.Time, loc *time.Location) base.DateValue {
	if t == nil {
		return base.DateValue{}
	}
	l := t.In(loc)
	return base.DateValue{
		Start: base.NewDate(l.Year(), l.Month(), l.Day(), base.TimeOfDay{Hour: l.Hour(), Minute: l.Minute()}),
	}
}

func dateValueToTime(v base.DateValue, allDay bool, loc *time.Location) *time.Time {
	if v.Start.IsZero() {
		return nil
	}
	y, m, d := v.Start.Date()
	hour, min := v.Start.Hour(), v.Start.Minute()
	if allDay {
		hour, min = 0, 0
	}
	t := time.Date(y, m, d, hour, min, 0, 0, loc)
	return &t
}

func formatDetailDate(v base.DateValue, allDay bool) string {
	if v.Start.IsZero() {
		return "日期"
	}
	y, m, d := v.Start.Date()
	now := time.Now()
	dayStr := fmt.Sprintf("%d月%d日", int(m), d)
	if y != now.Year() {
		dayStr = fmt.Sprintf("%d/%d/%d", y, int(m), d)
	} else if y == now.Year() && m == now.Month() && d == now.Day() {
		dayStr = "今天"
	} else {
		tom := now.AddDate(0, 0, 1)
		if y == tom.Year() && m == tom.Month() && d == tom.Day() {
			dayStr = "明天"
		}
	}
	if !allDay && (v.Start.Hour() != 0 || v.Start.Minute() != 0) {
		return fmt.Sprintf("%s %02d:%02d", dayStr, v.Start.Hour(), v.Start.Minute())
	}
	return dayStr
}

func parseRecurrenceRule(raw json.RawMessage) *voice.RecurrenceRule {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var r voice.RecurrenceRule
	if json.Unmarshal(raw, &r) != nil || !r.Valid() {
		return nil
	}
	return r.Normalized()
}

func formatReminderChip(policy string, minutesBefore *int) string {
	if policy == "none" || (policy == "" && minutesBefore == nil) {
		return "提醒"
	}
	if minutesBefore == nil {
		return "准时提醒"
	}
	m := *minutesBefore
	switch {
	case m <= 0:
		return "准时提醒"
	case m < 60:
		return fmt.Sprintf("提前%d分", m)
	case m%1440 == 0:
		return fmt.Sprintf("提前%d天", m/1440)
	case m%60 == 0:
		return fmt.Sprintf("提前%d小时", m/60)
	default:
		return fmt.Sprintf("提前%d分", m)
	}
}

func formatActivityEntry(a api.TaskActivity, loc *time.Location) (string, string, string) {
	ts := a.OccurredAt.In(loc).Format("01-02 15:04")
	var parts []string
	kind := "prop"
	for field, ch := range a.Changes {
		switch field {
		case "created":
			kind = "sync"
			parts = append(parts, "创建了任务")
		case "status":
			parts = append(parts, fmt.Sprintf("状态变更为「%v」", ch.To))
		case "title":
			parts = append(parts, fmt.Sprintf("标题修改为「%v」", ch.To))
		case "description":
			parts = append(parts, "更新了任务描述")
		case "priority":
			parts = append(parts, fmt.Sprintf("优先级调整为 %v", ch.To))
		case "due_date", "start_time", "end_time", "all_day":
			parts = append(parts, "调整了日程时间")
		case "recurrence_rule":
			parts = append(parts, "更新了重复规则")
		case "reminder_policy", "reminder_minutes_before":
			parts = append(parts, "更新了提醒设置")
		case "categories", "category_ids":
			parts = append(parts, "调整了任务分类")
		default:
			parts = append(parts, "更新了 "+field)
		}
	}
	if len(parts) == 0 {
		parts = append(parts, "任务属性更新")
	}
	src := "操作记录"
	if a.SubmitSource != "" {
		src = "来源：" + a.SubmitSource
		kind = "sync"
	}
	return strings.Join(parts, "、"), src + " · " + ts, kind
}

func taskDetailPage(
	cx *core.Scope,
	state *AppState,
	nav detailNavigator,
	taskID int64,
	creating bool,
	seed taskDraftSeed,
) base.NavPage {
	colors := ui.ColorsOf(cx)
	loc := state.locationUntracked()

	var initial api.Task
	found := false
	if !creating {
		initial, found = state.FindTask(taskID)
	}

	initTitle := seed.title
	initDesc := ""
	initStatus := "pending"
	initPriority := seed.priority
	initAllDay := true
	initDue := timeToDateValue(seed.dueDate, loc)
	initStart := base.DateValue{}
	initDurationMin := 60
	initCats := slices.Clone(seed.categoryIDs)
	var initRecRule *voice.RecurrenceRule
	var initRecEnd *time.Time
	initRemPolicy := ""
	var initRemMinutes *int

	if found {
		initTitle = initial.Title
		initDesc = initial.Description
		initStatus = initial.Status
		if initStatus == "" {
			initStatus = "pending"
		}
		initPriority = domain.NormalizePriority(initial.Priority)
		initAllDay = initial.AllDay
		initDue = timeToDateValue(initial.DueDate, loc)
		initStart = timeToDateValue(initial.StartTime, loc)
		if initial.StartTime != nil && initial.EndTime != nil {
			diff := int(initial.EndTime.Sub(*initial.StartTime).Minutes())
			if diff > 0 {
				initDurationMin = diff
			}
		}
		initCats = nil
		for _, c := range initial.Categories {
			initCats = append(initCats, c.ID)
		}
		initRecRule = parseRecurrenceRule(initial.RecurrenceRule)
		initRecEnd = initial.RecurrenceEndDate
		initRemPolicy = initial.ReminderPolicy
		initRemMinutes = initial.ReminderMinutesBefore
	}

	title := core.NewSignal(cx, initTitle)
	desc := core.NewSignal(cx, initDesc)
	status := core.NewSignal(cx, initStatus)
	priority := core.NewSignal(cx, initPriority)
	allDay := core.NewSignal(cx, initAllDay)
	dueVal := core.NewSignal(cx, initDue)
	startVal := core.NewSignal(cx, initStart)
	durationMin := core.NewSignal(cx, initDurationMin)
	catIDs := core.NewSignalFunc(cx, initCats, nil)
	recRule := core.NewSignalFunc(cx, initRecRule, nil)
	recEndDate := core.NewSignalFunc(cx, initRecEnd, nil)
	remPolicy := core.NewSignal(cx, initRemPolicy)
	remMinutes := core.NewSignalFunc(cx, initRemMinutes, nil)

	// descSource shows the description as raw Markdown instead of live rich text.
	descSource := core.NewSignal(cx, false)
	dirty := core.NewSignal(cx, creating)
	savedHint := core.NewSignal(cx, "")
	aiOptimizing := core.NewSignal(cx, false)

	// Bottom Sheets (03a - 03e)
	dueSheetOpen := core.NewSignal(cx, false)
	recSheetOpen := core.NewSignal(cx, false)
	remSheetOpen := core.NewSignal(cx, false)
	catSheetOpen := core.NewSignal(cx, false)
	statusSheetOpen := core.NewSignal(cx, false)
	historySheetOpen := core.NewSignal(cx, false)
	deleteConfirm := core.NewSignal(cx, false)

	// 03a Calendar month pointer
	initCalMonth := state.now().In(loc)
	if !initDue.Start.IsZero() {
		y, m, _ := initDue.Start.Date()
		initCalMonth = time.Date(y, m, 1, 0, 0, 0, 0, loc)
	} else {
		initCalMonth = time.Date(initCalMonth.Year(), initCalMonth.Month(), 1, 0, 0, 0, 0, loc)
	}
	calMonth := core.NewSignal(cx, initCalMonth)

	// 03e Activity history state
	activities := core.NewSignalFunc(cx, []api.TaskActivity(nil), nil)
	activitiesBusy := core.NewSignal(cx, false)
	activityFilter := core.NewSignal(cx, "all") // all | prop | sync

	// Checkbox celebration animation
	checkScale := core.NewAnimatedValue(cx, 1)
	burstProgress := core.NewSignal(cx, 0.0)

	readOnly := found && initial.ReadOnly

	computeScheduleTimes := func() (due, start, end *time.Time) {
		curLoc := state.locationUntracked()
		isAllDay := allDay.GetUntracked()
		due = dateValueToTime(dueVal.GetUntracked(), isAllDay, curLoc)
		start = dateValueToTime(startVal.GetUntracked(), isAllDay, curLoc)
		if !isAllDay && due != nil && start == nil {
			s := *due
			start = &s
		}
		if !isAllDay && start != nil {
			dMin := durationMin.GetUntracked()
			if dMin <= 0 {
				dMin = 60
			}
			e := start.Add(time.Duration(dMin) * time.Minute)
			end = &e
		}
		return due, start, end
	}

	// A recurring row opens one occurrence. Its status belongs to that
	// occurrence only; completing or skipping it moves the detail on to the
	// series' next occurrence, as on macOS and web.
	occurrence := core.NewSignalFunc(cx, initial, nil)
	isOccurrence := func() bool {
		o := occurrence.GetUntracked()
		return found && o.Recurring() && o.InstanceID != ""
	}

	// occBase is what the open occurrence held when it was loaded or last
	// saved: an occurrence save sends only what changed since, so opening an
	// occurrence and editing its title never rewrites the series' schedule.
	type occurrenceBaseline struct {
		title, desc     string
		priority        int
		cats            []int64
		due, start, end *time.Time
		allDay          bool
		rule            string
		recEnd          *time.Time
		remPolicy       string
		remMinutes      *int
	}
	ruleJSON := func() string {
		if r := recRule.GetUntracked(); r != nil {
			return string(r.RawJSON())
		}
		return ""
	}
	captureOccurrence := func() occurrenceBaseline {
		due, start, end := computeScheduleTimes()
		return occurrenceBaseline{
			title: title.GetUntracked(), desc: desc.GetUntracked(), priority: priority.GetUntracked(),
			cats: slices.Clone(catIDs.GetUntracked()), due: due, start: start, end: end,
			allDay: allDay.GetUntracked(), rule: ruleJSON(), recEnd: recEndDate.GetUntracked(),
			remPolicy: remPolicy.GetUntracked(), remMinutes: remMinutes.GetUntracked(),
		}
	}
	occBase := captureOccurrence()
	persistOccurrence := func(showToast bool) bool {
		occ := occurrence.GetUntracked()
		cur := captureOccurrence()
		fields := map[string]any{}
		if cur.title != occBase.title {
			fields["title"] = strings.TrimSpace(cur.title)
		}
		if cur.desc != occBase.desc {
			fields["description"] = cur.desc
		}
		if cur.priority != occBase.priority {
			fields["priority"] = cur.priority
		}
		if !slices.Equal(sortedIDs(cur.cats), sortedIDs(occBase.cats)) {
			fields["category_ids"] = nonNilIDs(cur.cats)
		}
		if cur.rule != occBase.rule {
			if cur.rule == "" {
				fields["recurrence_rule"] = nil
			} else {
				fields["recurrence_rule"] = json.RawMessage(cur.rule)
			}
		}
		if !sameTime(cur.recEnd, occBase.recEnd) {
			if cur.recEnd == nil {
				fields["recurrence_end_date"] = nil
			} else {
				fields["recurrence_end_date"] = cur.recEnd.UTC().Format(time.RFC3339)
			}
		}
		if cur.remPolicy != occBase.remPolicy || !sameInt(cur.remMinutes, occBase.remMinutes) {
			if cur.remPolicy == "" {
				fields["reminder_policy"] = nil
			} else {
				fields["reminder_policy"] = cur.remPolicy
			}
			if cur.remMinutes == nil {
				fields["reminder_minutes_before"] = nil
			} else {
				fields["reminder_minutes_before"] = *cur.remMinutes
			}
		}
		rescheduled := !sameTime(cur.start, occBase.start) || !sameTime(cur.due, occBase.due) ||
			!sameTime(cur.end, occBase.end) || cur.allDay != occBase.allDay
		if len(fields) == 0 && !rescheduled {
			dirty.Set(false)
			return true
		}
		if len(fields) > 0 {
			if err := state.UpdateOccurrence(occ, fields, showToast && !rescheduled); err != nil {
				return false
			}
		}
		if rescheduled {
			start := cur.start
			if start == nil {
				start = cur.due
			}
			if err := state.RescheduleOccurrence(occ, start, cur.end, cur.allDay); err != nil {
				return false
			}
			if showToast {
				state.ToastSuccess("已保存本次")
			}
		}
		occBase = cur
		dirty.Set(false)
		savedHint.Set("已自动保存")
		cx.AfterFunc(1800*time.Millisecond, func() { savedHint.Set("") })
		return true
	}

	persistExisting := func(showToast bool) bool {
		if creating || readOnly {
			return false
		}
		if isOccurrence() {
			return persistOccurrence(showToast)
		}
		due, start, end := computeScheduleTimes()
		latest, ok := state.FindTask(taskID)
		if !ok {
			latest = initial
		}
		var rawRule json.RawMessage
		if r := recRule.GetUntracked(); r != nil {
			rawRule = r.RawJSON()
		}
		err := state.UpdateTaskFull(
			latest,
			title.GetUntracked(),
			desc.GetUntracked(),
			status.GetUntracked(),
			priority.GetUntracked(),
			due,
			start,
			end,
			allDay.GetUntracked(),
			catIDs.GetUntracked(),
			rawRule,
			recEndDate.GetUntracked(),
			remPolicy.GetUntracked(),
			remMinutes.GetUntracked(),
			showToast,
		)
		if err == nil {
			dirty.Set(false)
			savedHint.Set("已自动保存")
			cx.AfterFunc(1800*time.Millisecond, func() {
				savedHint.Set("")
			})
			return true
		}
		return false
	}

	advancing := core.NewSignal(cx, false)
	loadOccurrence := func(next api.Task) {
		occurrence.Set(next)
		title.Set(next.Title)
		desc.Set(next.Description)
		status.Set("pending")
		allDay.Set(next.AllDay)
		dueVal.Set(timeToDateValue(next.DueDate, loc))
		startVal.Set(timeToDateValue(next.StartTime, loc))
		occBase = captureOccurrence()
		dirty.Set(false)
	}
	cx.Effect(func() {
		if !advancing.Get() {
			return
		}
		from := occurrence.GetUntracked()
		if next, ok := state.NextPendingOccurrence(from); ok {
			advancing.Set(false)
			loadOccurrence(next)
			savedHint.Set("已切到下一次")
			cx.AfterFunc(1800*time.Millisecond, func() { savedHint.Set("") })
		}
	})
	// commitStatus saves a status change: per occurrence for recurring rows,
	// as a task update otherwise.
	commitStatus := func() {
		if creating {
			return
		}
		if !isOccurrence() {
			persistExisting(false)
			return
		}
		next := status.GetUntracked()
		if err := state.SetOccurrenceStatus(occurrence.GetUntracked(), next); err != nil {
			return
		}
		dirty.Set(false)
		advancing.Set(next == "completed" || next == "skipped")
	}

	// Description edits save on their own after a short pause, as on macOS.
	descAutosaveSeq := 0
	scheduleDescAutosave := func() {
		if creating {
			return
		}
		descAutosaveSeq++
		seq := descAutosaveSeq
		cx.AfterFunc(900*time.Millisecond, func() {
			if seq == descAutosaveSeq && dirty.GetUntracked() {
				persistExisting(false)
			}
		})
	}

	saveAndClose := func() {
		due, start, end := computeScheduleTimes()
		var rawRule json.RawMessage
		if r := recRule.GetUntracked(); r != nil {
			rawRule = r.RawJSON()
		}
		if creating {
			if _, err := state.CreateTaskFull(
				title.GetUntracked(),
				desc.GetUntracked(),
				priority.GetUntracked(),
				due,
				start,
				end,
				allDay.GetUntracked(),
				catIDs.GetUntracked(),
				rawRule,
				remPolicy.GetUntracked(),
				remMinutes.GetUntracked(),
			); err == nil {
				nav.Pop(1)
			}
			return
		}
		if persistExisting(true) {
			nav.Pop(1)
		}
	}

	toggleCompleted := func() {
		if readOnly {
			return
		}
		next := "completed"
		if status.GetUntracked() == "completed" {
			next = "pending"
		}
		status.Set(next)
		springPop(cx, checkScale, 0.74)
		if next == "completed" {
			cx.PlayHaptic(core.HapticSuccess)
			if !cx.Env().ReduceMotion() {
				for i := 1; i <= 10; i++ {
					step := i
					cx.AfterFunc(time.Duration(step*32)*time.Millisecond, func() {
						burstProgress.Set(float64(step) / 10.0)
					})
				}
				cx.AfterFunc(360*time.Millisecond, func() { burstProgress.Set(0) })
			}
		} else {
			cx.PlayHaptic(core.HapticSelection)
		}
		commitStatus()
	}

	optimizeDescWithAI := func() {
		if readOnly || aiOptimizing.GetUntracked() {
			return
		}
		aiCfg := state.aiConfig.GetUntracked()
		if !aiCfg.Ready() {
			state.ToastInfo("请先在「我的 → 大模型任务解析」配置 AI")
			state.voiceSettingsOpen.Set(true)
			return
		}
		curTitle := strings.TrimSpace(title.GetUntracked())
		curDesc := strings.TrimSpace(desc.GetUntracked())
		if curTitle == "" && curDesc == "" {
			state.ToastInfo("请先填写任务标题或描述")
			return
		}
		aiOptimizing.Set(true)
		ctx := state.ctx
		go func() {
			reqCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
			defer cancel()
			sys := "你是任务拆解与 Markdown 编辑助手。根据用户给出的任务标题和现有备注，润色成一段简明摘要外加 2~4 条可勾选的 `- [ ]` 子任务清单（只输出纯 Markdown，不要解释）。"
			usr := fmt.Sprintf("任务标题：%s\n现有备注：\n%s", curTitle, curDesc)
			res, err := voice.AskLLM(reqCtx, aiCfg, sys, usr)
			state.cx.Post(func() {
				aiOptimizing.Set(false)
				if err != nil {
					state.ToastError("AI 优化失败：" + err.Error())
					return
				}
				cleaned := strings.TrimSpace(res)
				if cleaned != "" {
					desc.Set(cleaned)
					dirty.Set(true)
					descSource.Set(false)
					state.cx.PlayHaptic(core.HapticSuccess)
					state.ToastSuccess("已由 AI 生成任务描述与子任务")
					if !creating {
						persistExisting(false)
					}
				}
			})
		}()
	}

	openHistorySheet := func() {
		historySheetOpen.Set(true)
		cx.PlayHaptic(core.HapticLight)
		if !found || taskID <= 0 || state.client == nil {
			return
		}
		client := state.client
		ctx := state.ctx
		activitiesBusy.Set(true)
		go func() {
			reqCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
			defer cancel()
			list, err := client.TaskActivities(reqCtx, taskID)
			state.cx.Post(func() {
				activitiesBusy.Set(false)
				if err == nil {
					activities.Set(list)
				}
			})
		}()
	}

	categorySummary := func() string {
		ids := catIDs.Get()
		if len(ids) == 0 {
			return "分类"
		}
		var names []string
		for _, c := range state.viewCache.Get().Categories {
			if slices.Contains(ids, c.ID) {
				names = append(names, c.Name)
			}
		}
		if len(names) == 0 {
			return "分类"
		}
		return strings.Join(names, " · ")
	}

	pageTitle := "任务详情"
	if creating {
		pageTitle = "新建任务"
	}

	goBack := func() {
		if !creating && !readOnly && dirty.GetUntracked() && strings.TrimSpace(title.GetUntracked()) != "" {
			persistExisting(false)
		}
		nav.Pop(1)
	}

	var trailing []core.Node
	if !readOnly && !creating {
		trailing = append(trailing, ui.IconButton{
			Icon:    lucide.Trash,
			Label:   "删除任务",
			TestID:  "detail-delete-btn",
			Tint:    colors.Danger,
			Size:    34,
			OnPress: func() { deleteConfirm.Set(true) },
		})
	}

	header := v5SimpleHeader(cx, pageTitle, nil, goBack, nil, trailing)

	// Compact V5 icon chip (R8) under title
	shortcutPill := func(icon func() *core.SVG, textFn func() string, fgFn func() core.Color, bgFn func() core.Color, borderFn func() core.Color, activeFn func() bool, testID string, onPress func()) core.Node {
		return base.Button{
			Label:  testID,
			TestID: testID,
			OnPress: func(core.PressEvent) {
				if readOnly {
					return
				}
				cx.PlayHaptic(core.HapticSelection)
				onPress()
			},
			Style: core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				Gap:            4,
				Height:         core.Pt(27),
				Padding:        core.Symmetric(0, 9),
				CornerRadius:   8,
				BorderWidth:    1,
				JustifyContent: core.JustifyCenter,
			},
			StyleFunc: func() core.Style {
				if activeFn() {
					return core.Style{Background: bgFn(), BorderColor: borderFn()}
				}
				return core.Style{Background: colors.Inset(), BorderColor: colors.Border()}
			},
			Children: []core.Node{
				ui.Icon(icon, 12.5, func() core.Color {
					if activeFn() {
						return fgFn()
					}
					return colors.Muted()
				}),
				core.Text{
					ContentFunc: textFn,
					MaxLines:    1,
					Style:       core.Style{FontSize: 11.5, FontWeight: ui.Medium},
					StyleFunc: func() core.Style {
						if activeFn() {
							return core.Style{Color: fgFn()}
						}
						return core.Style{Color: colors.Muted()}
					},
				},
			},
		}
	}

	sheetChoiceRow := func(label string, leading core.Node, selected func() bool, testID string, onSelect func()) core.Node {
		return base.Button{
			Label:  label,
			TestID: testID,
			OnPress: func(core.PressEvent) {
				cx.PlayHaptic(core.HapticSelection)
				onSelect()
			},
			Style: core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          10,
				MinHeight:    core.Pt(42),
				Padding:      core.Symmetric(6, 12),
				CornerRadius: 8,
			},
			StyleFunc: func() core.Style {
				if selected() {
					return core.Style{Background: accentSoftColor(cx)}
				}
				return core.Style{Active: &core.Style{Background: colors.Hover()}}
			},
			Children: []core.Node{
				leading,
				core.Text{
					Content: label,
					Style:   core.Style{FontSize: 14, FontWeight: ui.Medium, FlexGrow: 1},
					StyleFunc: func() core.Style {
						if selected() {
							return core.Style{Color: colors.Accent(), FontWeight: ui.Semibold}
						}
						return core.Style{Color: colors.Text()}
					},
				},
				core.Show{
					When: selected,
					Then: func(*core.Scope) core.Node {
						return ui.Icon(lucide.Check, 16, colors.Accent)
					},
				},
			},
		}
	}

	datePresetBtn := func(label string, daysOffset int, clear bool) core.Node {
		return base.Button{
			Label: label,
			OnPress: func(core.PressEvent) {
				if clear {
					dueVal.Set(base.DateValue{})
					startVal.Set(base.DateValue{})
				} else {
					now := state.now().In(state.locationUntracked()).AddDate(0, 0, daysOffset)
					y, m, d := now.Date()
					cur := dueVal.GetUntracked()
					tod := base.TimeOfDay{}
					if !allDay.GetUntracked() && !cur.Start.IsZero() {
						tod = base.TimeOfDay{Hour: cur.Start.Hour(), Minute: cur.Start.Minute()}
					}
					dueVal.Set(base.DateValue{Start: base.NewDate(y, m, d, tod)})
					calMonth.Set(time.Date(y, m, 1, 0, 0, 0, 0, now.Location()))
				}
				dirty.Set(true)
				cx.PlayHaptic(core.HapticSelection)
			},
			Style: core.Style{
				FlexGrow:       1,
				FlexBasis:      core.Pt(0),
				Height:         core.Pt(32),
				CornerRadius:   8,
				BorderWidth:    1,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			},
			StyleFunc: func() core.Style {
				if clear {
					return core.Style{Background: colors.Inset(), BorderColor: colors.Border()}
				}
				return core.Style{Background: accentSoftColor(cx), BorderColor: ui.Alpha(colors.Accent(), 0.28)}
			},
			Children: []core.Node{
				core.Text{
					Content: label,
					Style:   core.Style{FontSize: 12.5, FontWeight: ui.Medium},
					StyleFunc: func() core.Style {
						if clear {
							return core.Style{Color: colors.Muted()}
						}
						return core.Style{Color: colors.Accent()}
					},
				},
			},
		}
	}

	timePresetBtn := func(hour, minute int) core.Node {
		label := fmt.Sprintf("%02d:%02d", hour, minute)
		return base.Button{
			Label: label,
			OnPress: func(core.PressEvent) {
				cur := dueVal.GetUntracked()
				if cur.Start.IsZero() {
					now := state.now().In(state.locationUntracked())
					y, m, d := now.Date()
					cur = base.DateValue{Start: base.NewDate(y, m, d, base.TimeOfDay{Hour: hour, Minute: minute})}
				} else {
					y, m, d := cur.Start.Date()
					cur = base.DateValue{Start: base.NewDate(y, m, d, base.TimeOfDay{Hour: hour, Minute: minute})}
				}
				allDay.Set(false)
				dueVal.Set(cur)
				startVal.Set(cur)
				dirty.Set(true)
				cx.PlayHaptic(core.HapticSelection)
			},
			Style: core.Style{
				FlexGrow:       1,
				FlexBasis:      core.Pt(0),
				Height:         core.Pt(30),
				CornerRadius:   7,
				BorderWidth:    1,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			},
			StyleFunc: func() core.Style {
				s := dueVal.Get().Start
				if !allDay.Get() && !s.IsZero() && s.Hour() == hour && s.Minute() == minute {
					return core.Style{Background: colors.AccentFill(), BorderColor: colors.AccentFill()}
				}
				return core.Style{Background: colors.Inset(), BorderColor: colors.Border()}
			},
			Children: []core.Node{
				core.Text{
					Content: label,
					Style:   core.Style{FontSize: 12, FontWeight: ui.Medium},
					StyleFunc: func() core.Style {
						s := dueVal.Get().Start
						if !allDay.Get() && !s.IsZero() && s.Hour() == hour && s.Minute() == minute {
							return core.Style{Color: colors.OnAccent()}
						}
						return core.Style{Color: colors.Text()}
					},
				},
			},
		}
	}

	durationBtn := func(mins int, label string) core.Node {
		active := func() bool { return durationMin.Get() == mins }
		return base.Button{
			Label: label,
			OnPress: func(core.PressEvent) {
				durationMin.Set(mins)
				dirty.Set(true)
				cx.PlayHaptic(core.HapticSelection)
			},
			Style: core.Style{
				FlexGrow:       1,
				FlexBasis:      core.Pt(0),
				Height:         core.Pt(30),
				CornerRadius:   7,
				BorderWidth:    1,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			},
			StyleFunc: func() core.Style {
				if active() {
					return core.Style{Background: accentSoftColor(cx), BorderColor: colors.Accent()}
				}
				return core.Style{Background: colors.Inset(), BorderColor: colors.Border()}
			},
			Children: []core.Node{
				core.Text{
					Content: label,
					Style:   core.Style{FontSize: 12, FontWeight: ui.Medium},
					StyleFunc: func() core.Style {
						if active() {
							return core.Style{Color: colors.Accent(), FontWeight: ui.Semibold}
						}
						return core.Style{Color: colors.Muted()}
					},
				},
			},
		}
	}

	historyTimelineRow := func(dotColor func() core.Color, titleStr, timeStr string) core.Node {
		return core.View{
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignStart,
				Gap:        10,
				Padding:    core.Symmetric(9, 2),
				Borders:    core.Edges{Bottom: 1},
			},
			StyleFunc: func() core.Style {
				return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
			},
			Children: []core.Node{
				core.View{
					Style:     core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4, Margin: core.Edges{Top: 5}},
					StyleFunc: ui.Filled(dotColor),
				},
				core.View{
					Style: core.Style{FlexGrow: 1, FlexShrink: 1, Gap: 2},
					Children: []core.Node{
						core.Text{
							Content:   titleStr,
							Style:     core.Style{FontSize: 13.5, FontWeight: ui.Medium, LineHeight: 19},
							StyleFunc: ui.Colored(colors.Text),
						},
						core.Text{
							Content:   timeStr,
							Style:     core.Style{FontSize: 11.5},
							StyleFunc: ui.Colored(colors.Faint),
						},
					},
				},
			},
		}
	}

	detailBody := core.View{
		Style: ui.FillRest,
		Children: []core.Node{
			smoothRefreshScroll(cx, smoothRefreshScrollOptions{
				ScrollTestID: "task-detail-scroll",
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Padding:    core.Edges{Top: 6, Right: 0, Bottom: 24, Left: 0},
							PaddingEnv: core.EnvEdges{Bottom: core.EnvKeyboard},
							Gap:        0,
						},
						Children: []core.Node{
							// Read-only notice strip for external CalDAV tasks
							core.Show{
								When: func() bool { return readOnly },
								Then: func(*core.Scope) core.Node {
									return core.View{
										Style: core.Style{
											Padding: core.Symmetric(9, 16),
											Borders: core.Edges{Bottom: 1},
										},
										StyleFunc: func() core.Style {
											return core.Style{
												Background:   aiSoftColor(cx),
												BorderColors: core.EdgeColors{Bottom: ui.Alpha(aiAccentColor(cx), 0.25)},
											}
										},
										Children: []core.Node{
											core.Text{
												Content:   "此任务来自外部日历来源，当前为只读视图",
												Style:     core.Style{FontSize: 12.5},
												StyleFunc: ui.Colored(func() core.Color { return aiAccentColor(cx) }),
											},
										},
									}
								},
							},

							// Full-Bleed Title Row: Checkbox + Borderless Title + Priority Badge Pill
							core.View{
								Style: core.Style{
									Direction:  core.Row,
									AlignItems: core.AlignStart,
									Padding:    core.Edges{Top: 10, Right: 14, Bottom: 8, Left: 12},
									Gap:        6,
								},
								Children: []core.Node{
									core.Show{
										When: func() bool { return !creating },
										Then: func(*core.Scope) core.Node {
											return core.View{
												Style: core.Style{
													Width:          core.Pt(34),
													Height:         core.Pt(34),
													Margin:         core.Edges{Top: 1},
													AlignItems:     core.AlignCenter,
													JustifyContent: core.JustifyCenter,
													FlexShrink:     0,
												},
												Children: []core.Node{
													core.Show{
														When: func() bool { return burstProgress.Get() > 0 },
														Then: func(cx *core.Scope) core.Node {
															return celebrationBurst(cx, burstProgress.Get)
														},
													},
													base.Button{
														Label:   "切换任务完成状态",
														TestID:  "detail-complete-toggle",
														OnPress: func(core.PressEvent) { toggleCompleted() },
														Style: core.Style{
															Width:          core.Pt(34),
															Height:         core.Pt(34),
															AlignItems:     core.AlignCenter,
															JustifyContent: core.JustifyCenter,
														},
														Children: []core.Node{
															core.View{
																Style: core.Style{
																	Width:          core.Pt(22),
																	Height:         core.Pt(22),
																	CornerRadius:   11,
																	BorderWidth:    2,
																	AlignItems:     core.AlignCenter,
																	JustifyContent: core.JustifyCenter,
																	Animated:       &core.AnimatedStyle{Scale: checkScale},
																},
																StyleFunc: func() core.Style {
																	if status.Get() == "completed" {
																		return core.Style{
																			Background:  colors.Up(),
																			BorderColor: colors.Up(),
																		}
																	}
																	rim := colors.Track()
																	if p := priority.Get(); p > 0 {
																		rim = priorityColor(cx, p)
																	}
																	return core.Style{
																		Background:  core.Transparent,
																		BorderColor: rim,
																	}
																},
																Children: []core.Node{
																	core.Show{
																		When: func() bool { return status.Get() == "completed" },
																		Then: func(*core.Scope) core.Node {
																			return ui.Icon(lucide.Check, 13, colors.OnAccent)
																		},
																	},
																},
															},
														},
													},
												},
											}
										},
									},

									// Borderless Title Input
									core.View{
										Style: core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)},
										Children: []core.Node{
											base.Input{
												Value: title.Get,
												OnChange: func(v string) {
													title.Set(v)
													dirty.Set(true)
												},
												Placeholder: "输入任务标题...",
												Label:       "任务标题",
												Multiline:   true,
												Readonly:    readOnly,
												TestID:      "detail-title-input",
												Style: core.Style{
													FontSize:          18,
													FontWeight:        ui.Semibold,
													LineHeight:        25,
													MinHeight:         core.Pt(34),
													Padding:           core.Edges{Top: 3, Bottom: 2},
													TextAlignVertical: core.TextAlignVerticalTop,
												},
												StyleFunc: func() core.Style {
													c := colors.Text()
													var dec core.TextDecoration
													if status.Get() == "completed" {
														c = colors.Faint()
														dec = core.TextDecorationLineThrough
													}
													return core.Style{
														Color:            c,
														TextDecoration:   dec,
														Background:       core.Transparent,
														PlaceholderColor: colors.Faint(),
														CaretColor:       colors.Accent(),
														SelectionColor:   cx.Palette().Selection,
													}
												},
											},
										},
									},

									// Right Priority Flag Pill (opens 03d Category & Priority sheet)
									base.Button{
										Label:  "选择优先级",
										TestID: "detail-pill-priority",
										OnPress: func(core.PressEvent) {
											if readOnly {
												return
											}
											cx.PlayHaptic(core.HapticSelection)
											catSheetOpen.Set(true)
										},
										Style: core.Style{
											Direction:      core.Row,
											AlignItems:     core.AlignCenter,
											Gap:            3,
											Height:         core.Pt(28),
											Padding:        core.Symmetric(0, 8),
											CornerRadius:   8,
											BorderWidth:    1,
											JustifyContent: core.JustifyCenter,
											FlexShrink:     0,
											Margin:         core.Edges{Top: 2},
										},
										StyleFunc: func() core.Style {
											p := priority.Get()
											if p > 0 {
												c := priorityColor(cx, p)
												return core.Style{
													Background:  ui.Alpha(c, 0.12),
													BorderColor: ui.Alpha(c, 0.25),
												}
											}
											return core.Style{
												Background:  colors.Inset(),
												BorderColor: colors.Line(),
											}
										},
										Children: []core.Node{
											ui.Icon(lucide.Flag, 13, func() core.Color {
												if p := priority.Get(); p > 0 {
													return priorityColor(cx, p)
												}
												return colors.Faint()
											}),
											core.Show{
												When: func() bool { return priority.Get() > 0 },
												Then: func(*core.Scope) core.Node {
													return core.Text{
														ContentFunc: func() string { return domain.PriorityLabel(priority.Get()) },
														Style:       core.Style{FontSize: 11.5, FontWeight: ui.Semibold},
														StyleFunc: func() core.Style {
															return core.Style{Color: priorityColor(cx, priority.Get())}
														},
													}
												},
											},
										},
									},
								},
							},

							// Single Compact Row of 4+ Icon Chips (Time 03a | Repeat 03b | Reminder 03c | Category 03d | Status)
							core.View{
								Style: core.Style{
									Direction: core.Row,
									Wrap:      core.Wrap,
									Gap:       6,
									Padding:   core.Edges{Top: 2, Right: 16, Bottom: 12, Left: 16},
								},
								Children: []core.Node{
									shortcutPill(
										lucide.Clock,
										func() string {
											return formatDetailDate(dueVal.Get(), allDay.Get())
										},
										colors.Warn,
										func() core.Color { return ui.TintsOf(cx).Warn() },
										func() core.Color { return ui.Alpha(colors.Warn(), 0.28) },
										func() bool { return !dueVal.Get().Start.IsZero() },
										"detail-pill-due",
										func() { dueSheetOpen.Set(true) },
									),
									shortcutPill(
										lucide.Repeat,
										func() string {
											if r := recRule.Get(); r != nil {
												return voice.RecurrenceSummary(r, recEndDate.Get(), state.location())
											}
											return "重复"
										},
										colors.Accent,
										func() core.Color { return accentSoftColor(cx) },
										func() core.Color { return ui.Alpha(colors.Accent(), 0.28) },
										func() bool { return recRule.Get() != nil },
										"detail-pill-recurrence",
										func() { recSheetOpen.Set(true) },
									),
									shortcutPill(
										lucide.Bell,
										func() string { return formatReminderChip(remPolicy.Get(), remMinutes.Get()) },
										func() core.Color { return aiAccentColor(cx) },
										func() core.Color { return aiSoftColor(cx) },
										func() core.Color { return ui.Alpha(aiAccentColor(cx), 0.28) },
										func() bool {
											p := remPolicy.Get()
											return p != "" && p != "none" || remMinutes.Get() != nil
										},
										"detail-pill-reminder",
										func() { remSheetOpen.Set(true) },
									),
									shortcutPill(
										lucide.Tag,
										categorySummary,
										colors.Accent,
										func() core.Color { return accentSoftColor(cx) },
										func() core.Color { return ui.Alpha(colors.Accent(), 0.28) },
										func() bool { return len(catIDs.Get()) > 0 },
										"detail-pill-category",
										func() { catSheetOpen.Set(true) },
									),
									core.Show{
										When: func() bool { return !creating && status.Get() != "pending" },
										Then: func(*core.Scope) core.Node {
											return shortcutPill(
												lucide.Circle,
												func() string { return domain.StatusLabel(status.Get()) },
												colors.Up,
												func() core.Color { return ui.TintsOf(cx).Up() },
												func() core.Color { return ui.Alpha(colors.Up(), 0.28) },
												func() bool { return true },
												"detail-pill-status",
												func() { statusSheetOpen.Set(true) },
											)
										},
									},
									core.Show{
										When: func() bool { return !creating && status.Get() == "pending" },
										Then: func(*core.Scope) core.Node {
											return shortcutPill(
												lucide.Circle,
												func() string { return domain.StatusLabel(status.Get()) },
												colors.Muted,
												colors.Inset,
												colors.Border,
												func() bool { return false },
												"detail-pill-status",
												func() { statusSheetOpen.Set(true) },
											)
										},
									},
								},
							},

							// Full-Bleed Hairline Divider
							core.View{
								Style:     core.Style{Height: core.Pt(1)},
								StyleFunc: ui.Filled(colors.Line),
							},

							// Full-Bleed Native Markdown Description Area + AI Optimize
							core.View{
								Style: core.Style{Padding: core.Edges{Top: 12, Right: 16, Bottom: 20, Left: 16}, Gap: 8},
								Children: []core.Node{
									core.View{
										Style: core.Style{
											Direction:      core.Row,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifySpaceBetween,
										},
										Children: []core.Node{
											core.Text{
												Content:   "描述 · Markdown",
												Style:     core.Style{FontSize: 12, FontWeight: ui.Medium},
												StyleFunc: ui.Colored(colors.Faint),
											},
											core.Show{
												When: func() bool { return !readOnly },
												Then: func(*core.Scope) core.Node {
													return core.View{
														Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
														Children: []core.Node{
															// AI Optimize Description Pill (#F0F9FF Sky Blue)
															base.Button{
																Label:    "AI 优化描述",
																TestID:   "detail-ai-optimize-btn",
																Disabled: aiOptimizing.Get,
																OnPress:  func(core.PressEvent) { optimizeDescWithAI() },
																Style: core.Style{
																	Direction:    core.Row,
																	AlignItems:   core.AlignCenter,
																	Gap:          4,
																	Height:       core.Pt(26),
																	Padding:      core.Symmetric(0, 9),
																	CornerRadius: 6,
																},
																StyleFunc: func() core.Style { return core.Style{Background: aiSoftColor(cx)} },
																Children: []core.Node{
																	ui.Icon(lucide.Sparkles, 12, func() core.Color { return aiAccentColor(cx) }),
																	core.Text{
																		ContentFunc: func() string {
																			if aiOptimizing.Get() {
																				return "优化中..."
																			}
																			return "AI 优化"
																		},
																		Style:     core.Style{FontSize: 11.5, FontWeight: ui.Semibold},
																		StyleFunc: ui.Colored(func() core.Color { return aiAccentColor(cx) }),
																	},
																},
															},
															base.Button{
																Label:  "切换 Markdown 源码",
																TestID: "detail-desc-mode-toggle",
																OnPress: func(core.PressEvent) {
																	descSource.Set(!descSource.GetUntracked())
																	cx.PlayHaptic(core.HapticSelection)
																	if !creating && dirty.GetUntracked() {
																		persistExisting(false)
																	}
																},
																Style: core.Style{
																	Direction:    core.Row,
																	AlignItems:   core.AlignCenter,
																	Gap:          4,
																	Height:       core.Pt(26),
																	Padding:      core.Symmetric(0, 9),
																	CornerRadius: 6,
																},
																StyleFunc: func() core.Style {
																	if descSource.Get() {
																		return core.Style{Background: accentSoftColor(cx)}
																	}
																	return core.Style{Background: colors.Inset()}
																},
																Children: []core.Node{
																	core.Text{
																		Content: "源码",
																		Style:   core.Style{FontSize: 11.5, FontWeight: ui.Medium},
																		StyleFunc: func() core.Style {
																			if descSource.Get() {
																				return core.Style{Color: colors.Accent()}
																			}
																			return core.Style{Color: colors.Muted()}
																		},
																	},
																},
															},
														},
													}
												},
											},
										},
									},

									core.Show{
										When: func() bool { return !readOnly || strings.TrimSpace(desc.Get()) != "" },
										Then: func(*core.Scope) core.Node {
											return descriptionEditor(cx, descriptionEditorProps{
												Value:      desc.Get,
												ReadOnly:   readOnly,
												SourceMode: descSource.Get,
												OnEdit: func(v string) {
													desc.Set(v)
													dirty.Set(true)
													scheduleDescAutosave()
												},
												OnBlur: func() {
													if !creating && dirty.GetUntracked() {
														persistExisting(false)
													}
												},
											})
										},
									},
								},
							},
						},
					},
				},
			}),

			// Sticky Symmetrical Bottom Bar (Left: History Icon, Center: Sync Status, Right: Save CTA)
			core.Show{
				When: func() bool { return cx.Env().KeyboardHeight() == 0 },
				Then: func(*core.Scope) core.Node {
					return core.View{
						TestID: "detail-bottom-bar",
						Style: core.Style{
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifySpaceBetween,
							Gap:            10,
							Padding:        core.Edges{Top: 8, Right: 16, Bottom: 8, Left: 16},
							PaddingEnv:     core.EnvEdges{Bottom: core.EnvSafeArea},
							Borders:        core.Edges{Top: 1},
						},
						StyleFunc: func() core.Style {
							return core.Style{
								Background:   colors.Background(),
								BorderColors: core.EdgeColors{Top: colors.Line()},
							}
						},
						Children: []core.Node{
							// Bottom-Left History / Activity Icon Button (03e)
							core.Show{
								When: func() bool { return found },
								Then: func(*core.Scope) core.Node {
									return base.Button{
										Label:  "任务动态与信息",
										TestID: "detail-history-btn",
										OnPress: func(core.PressEvent) {
											openHistorySheet()
										},
										Style: core.Style{
											Width:          core.Pt(38),
											Height:         core.Pt(38),
											CornerRadius:   8,
											BorderWidth:    1,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
										},
										StyleFunc: func() core.Style {
											return core.Style{
												Background:  colors.Inset(),
												BorderColor: colors.Line(),
											}
										},
										Children: []core.Node{
											ui.Icon(lucide.RotateCcwClock, 17, colors.Muted),
										},
									}
								},
								Else: func(*core.Scope) core.Node {
									return core.View{Style: core.Style{Width: core.Pt(38), Height: core.Pt(38)}}
								},
							},

							// Center Sync / Save Hint
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: 1},
								Children: []core.Node{
									core.Show{
										When: func() bool { return found && !state.TaskHasPending(taskID) },
										Then: func(*core.Scope) core.Node {
											return ui.Icon(lucide.CircleCheck, 13, colors.Up)
										},
									},
									core.Text{
										ContentFunc: func() string {
											if creating {
												return "新建任务草稿"
											}
											if h := savedHint.Get(); h != "" {
												return h
											}
											if state.TaskHasPending(taskID) {
												return "本机已保存 · 待同步"
											}
											return fmt.Sprintf("本地已保存 · 已同步 #%d", initial.Revision)
										},
										MaxLines: 1,
										Style:    core.Style{FontSize: 12},
										StyleFunc: func() core.Style {
											if creating {
												return core.Style{Color: colors.Muted()}
											}
											if savedHint.Get() != "" {
												return core.Style{Color: colors.Up()}
											}
											if state.TaskHasPending(taskID) {
												return core.Style{Color: colors.Warn()}
											}
											return core.Style{Color: colors.Muted()}
										},
									},
								},
							},

							// Right Save CTA Button
							core.Show{
								When: func() bool { return !readOnly },
								Then: func(*core.Scope) core.Node {
									return ui.Button{
										Text: func() string {
											if creating {
												return "创建任务"
											}
											return "保存修改"
										}(),
										Variant: ui.ButtonPrimary,
										TestID:  "detail-save-btn",
										OnPress: saveAndClose,
										Style:   core.Style{Height: core.Pt(38), CornerRadius: 10, Padding: core.Symmetric(0, 14)},
									}
								},
								Else: func(*core.Scope) core.Node {
									return core.View{Style: core.Style{Width: core.Pt(38), Height: core.Pt(38)}}
								},
							},
						},
					}
				},
			},

			// 03a · 设置时间 Sheet (Inline Full-Width Calendar Grid + Time & Duration)
			v5Sheet(cx, dueSheetOpen.Get, func() { dueSheetOpen.Set(false) },
				core.View{
					Style: core.Style{Gap: 10},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
							Children: []core.Node{
								core.Text{
									Content:   "设置时间",
									Style:     core.Style{FontSize: 16, FontWeight: ui.Semibold},
									StyleFunc: ui.Colored(colors.Text),
								},
								core.View{
									Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
									Children: []core.Node{
										base.Button{
											Label: "清除日期",
											OnPress: func(core.PressEvent) {
												dueVal.Set(base.DateValue{})
												startVal.Set(base.DateValue{})
												dirty.Set(true)
												if !creating {
													persistExisting(false)
												}
												dueSheetOpen.Set(false)
											},
											Style: core.Style{Padding: core.Symmetric(4, 8)},
											Children: []core.Node{
												core.Text{Content: "清除", Style: core.Style{FontSize: 13}, StyleFunc: ui.Colored(colors.Muted)},
											},
										},
										ui.Button{
											Text:    "确定",
											Variant: ui.ButtonPrimary,
											OnPress: func() {
												if !creating && dirty.GetUntracked() {
													persistExisting(false)
												}
												dueSheetOpen.Set(false)
											},
											Style: core.Style{Height: core.Pt(30), CornerRadius: 8, Padding: core.Symmetric(0, 12)},
										},
									},
								},
							},
						},

						core.View{
							Style: core.Style{Direction: core.Row, Gap: 6},
							Children: []core.Node{
								datePresetBtn("今天", 0, false),
								datePresetBtn("明天", 1, false),
								datePresetBtn("下周", 7, false),
								datePresetBtn("无日期", 0, true),
							},
						},

						// Month Navigator for Inline Calendar
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(2, 4)},
							Children: []core.Node{
								core.Text{
									ContentFunc: func() string { return calMonth.Get().Format("2006年1月") },
									Style:       core.Style{FontSize: 14, FontWeight: ui.Semibold},
									StyleFunc:   ui.Colored(colors.Text),
								},
								core.View{
									Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
									Children: []core.Node{
										ui.IconButton{
											Icon:    lucide.ChevronLeft,
											Label:   "上个月",
											Size:    28,
											Tint:    colors.Muted,
											OnPress: func() { calMonth.Set(calMonth.GetUntracked().AddDate(0, -1, 0)) },
										},
										ui.IconButton{
											Icon:    lucide.ChevronRight,
											Label:   "下个月",
											Size:    28,
											Tint:    colors.Muted,
											OnPress: func() { calMonth.Set(calMonth.GetUntracked().AddDate(0, 1, 0)) },
										},
									},
								},
							},
						},

						fullBleedCalendarGrid(cx, calendarGridOptions{
							Compact:    true,
							MonthStart: calMonth.Get,
							SelectedDay: func() time.Time {
								s := dueVal.Get().Start
								if s.IsZero() {
									return time.Time{}
								}
								y, m, d := s.Date()
								return time.Date(y, m, d, 0, 0, 0, 0, loc)
							},
							Today: func() time.Time { return state.now().In(state.location()) },
							OnSelect: func(day time.Time) {
								cur := dueVal.GetUntracked()
								tod := base.TimeOfDay{}
								if !allDay.GetUntracked() && !cur.Start.IsZero() {
									tod = base.TimeOfDay{Hour: cur.Start.Hour(), Minute: cur.Start.Minute()}
								}
								dueVal.Set(base.DateValue{Start: base.NewDate(day.Year(), day.Month(), day.Day(), tod)})
								calMonth.Set(time.Date(day.Year(), day.Month(), 1, 0, 0, 0, 0, day.Location()))
								dirty.Set(true)
							},
						}),

						core.View{
							Style: core.Style{
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifySpaceBetween,
								Padding:        core.Symmetric(2, 2),
							},
							Children: []core.Node{
								core.Text{
									Content:   "全天任务",
									Style:     core.Style{FontSize: 13.5, FontWeight: ui.Medium},
									StyleFunc: ui.Colored(colors.Text),
								},
								ui.Switch{
									Checked: allDay.Get,
									OnChange: func(v bool) {
										allDay.Set(v)
										if !v && dueVal.GetUntracked().Start.IsZero() {
											now := state.now().In(state.locationUntracked())
											y, m, d := now.Date()
											dueVal.Set(base.DateValue{Start: base.NewDate(y, m, d, base.TimeOfDay{Hour: 14, Minute: 0})})
										} else if !v {
											s := dueVal.GetUntracked().Start
											if s.Hour() == 0 && s.Minute() == 0 {
												y, m, d := s.Date()
												dueVal.Set(base.DateValue{Start: base.NewDate(y, m, d, base.TimeOfDay{Hour: 14, Minute: 0})})
											}
										}
										dirty.Set(true)
									},
									Label:  "全天任务",
									TestID: "detail-allday-switch",
								},
							},
						},

						core.Show{
							When: func() bool { return !allDay.Get() },
							Then: func(*core.Scope) core.Node {
								return core.View{
									Style: core.Style{Gap: 8},
									Children: []core.Node{
										core.View{
											Style: core.Style{Direction: core.Row, Gap: 6},
											Children: []core.Node{
												timePresetBtn(9, 0),
												timePresetBtn(14, 0),
												timePresetBtn(18, 0),
												timePresetBtn(20, 0),
											},
										},
										core.View{
											Style: core.Style{Direction: core.Row, Gap: 6},
											Children: []core.Node{
												durationBtn(30, "30分钟"),
												durationBtn(60, "1小时"),
												durationBtn(120, "2小时"),
											},
										},
									},
								}
							},
						},
					},
				},
			),

			// 03b · 重复规则 Sheet
			v5Sheet(cx, recSheetOpen.Get, func() { recSheetOpen.Set(false) },
				core.View{
					Style: core.Style{Gap: 8},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Edges{Bottom: 4}},
							Children: []core.Node{
								core.Text{
									Content:   "重复规则",
									Style:     core.Style{FontSize: 16, FontWeight: ui.Semibold},
									StyleFunc: ui.Colored(colors.Text),
								},
								core.View{
									Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
									Children: []core.Node{
										base.Button{
											Label: "不重复",
											OnPress: func(core.PressEvent) {
												recRule.Set(nil)
												recEndDate.Set(nil)
												dirty.Set(true)
												if !creating {
													persistExisting(false)
												}
												recSheetOpen.Set(false)
											},
											Style: core.Style{Padding: core.Symmetric(4, 8)},
											Children: []core.Node{
												core.Text{Content: "不重复", Style: core.Style{FontSize: 13}, StyleFunc: ui.Colored(colors.Muted)},
											},
										},
										ui.Button{
											Text:    "确定",
											Variant: ui.ButtonPrimary,
											OnPress: func() {
												if !creating && dirty.GetUntracked() {
													persistExisting(false)
												}
												recSheetOpen.Set(false)
											},
											Style: core.Style{Height: core.Pt(30), CornerRadius: 8, Padding: core.Symmetric(0, 12)},
										},
									},
								},
							},
						},
						sheetChoiceRow("每天", ui.Icon(lucide.Repeat, 15, colors.Muted), func() bool {
							r := recRule.Get()
							return r != nil && r.Freq == "daily" && r.Interval == 1
						}, "rec-daily", func() {
							recRule.Set(&voice.RecurrenceRule{Freq: "daily", Interval: 1})
							dirty.Set(true)
						}),
						sheetChoiceRow("每周", ui.Icon(lucide.Repeat, 15, colors.Muted), func() bool {
							r := recRule.Get()
							return r != nil && r.Freq == "weekly" && r.Interval == 1
						}, "rec-weekly", func() {
							recRule.Set(&voice.RecurrenceRule{Freq: "weekly", Interval: 1})
							dirty.Set(true)
						}),
						sheetChoiceRow("每两周", ui.Icon(lucide.Repeat, 15, colors.Muted), func() bool {
							r := recRule.Get()
							return r != nil && r.Freq == "weekly" && r.Interval == 2
						}, "rec-biweekly", func() {
							recRule.Set(&voice.RecurrenceRule{Freq: "weekly", Interval: 2})
							dirty.Set(true)
						}),
						sheetChoiceRow("每月", ui.Icon(lucide.Repeat, 15, colors.Muted), func() bool {
							r := recRule.Get()
							return r != nil && r.Freq == "monthly"
						}, "rec-monthly", func() {
							recRule.Set(&voice.RecurrenceRule{Freq: "monthly", Interval: 1})
							dirty.Set(true)
						}),
						sheetChoiceRow("每年", ui.Icon(lucide.Repeat, 15, colors.Muted), func() bool {
							r := recRule.Get()
							return r != nil && r.Freq == "yearly"
						}, "rec-yearly", func() {
							recRule.Set(&voice.RecurrenceRule{Freq: "yearly", Interval: 1})
							dirty.Set(true)
						}),
						core.Show{
							When: func() bool {
								r := recRule.Get()
								return r != nil && r.Freq == "weekly"
							},
							Then: func(*core.Scope) core.Node {
								days := []struct{ code, label string }{
									{"MO", "一"}, {"TU", "二"}, {"WE", "三"}, {"TH", "四"}, {"FR", "五"}, {"SA", "六"}, {"SU", "日"},
								}
								btns := make([]core.Node, 0, len(days))
								for _, d := range days {
									dc, dl := d.code, d.label
									selected := func() bool {
										r := recRule.Get()
										return r != nil && slices.Contains(r.ByDay, dc)
									}
									btns = append(btns, base.Button{
										Label: "星期" + dl,
										OnPress: func(core.PressEvent) {
											r := recRule.GetUntracked()
											if r == nil {
												return
											}
											cp := *r
											cp.ByDay = slices.Clone(r.ByDay)
											if idx := slices.Index(cp.ByDay, dc); idx >= 0 {
												cp.ByDay = slices.Delete(cp.ByDay, idx, idx+1)
											} else {
												cp.ByDay = append(cp.ByDay, dc)
											}
											recRule.Set(&cp)
											dirty.Set(true)
											cx.PlayHaptic(core.HapticSelection)
										},
										Style: core.Style{
											FlexGrow:       1,
											FlexBasis:      core.Pt(0),
											Height:         core.Pt(32),
											CornerRadius:   7,
											BorderWidth:    1,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
										},
										StyleFunc: func() core.Style {
											if selected() {
												return core.Style{Background: colors.AccentFill(), BorderColor: colors.AccentFill()}
											}
											return core.Style{Background: colors.Inset(), BorderColor: colors.Border()}
										},
										Children: []core.Node{
											core.Text{
												Content: dl,
												Style:   core.Style{FontSize: 12.5, FontWeight: ui.Medium},
												StyleFunc: func() core.Style {
													if selected() {
														return core.Style{Color: colors.OnAccent()}
													}
													return core.Style{Color: colors.Text()}
												},
											},
										},
									})
								}
								return core.View{
									Style: core.Style{Gap: 6, Padding: core.Edges{Top: 6}},
									Children: []core.Node{
										core.Text{Content: "重复星期", Style: core.Style{FontSize: 12}, StyleFunc: ui.Colored(colors.Muted)},
										core.View{Style: core.Style{Direction: core.Row, Gap: 6}, Children: btns},
									},
								}
							},
						},
					},
				},
			),

			// 03c · 提醒设置 Sheet
			v5Sheet(cx, remSheetOpen.Get, func() { remSheetOpen.Set(false) },
				core.View{
					Style: core.Style{Gap: 4},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Edges{Bottom: 6}},
							Children: []core.Node{
								core.Text{
									Content:   "提醒与通知",
									Style:     core.Style{FontSize: 16, FontWeight: ui.Semibold},
									StyleFunc: ui.Colored(colors.Text),
								},
								ui.Button{
									Text:    "确定",
									Variant: ui.ButtonPrimary,
									OnPress: func() {
										if !creating && dirty.GetUntracked() {
											persistExisting(false)
										}
										remSheetOpen.Set(false)
									},
									Style: core.Style{Height: core.Pt(30), CornerRadius: 8, Padding: core.Symmetric(0, 12)},
								},
							},
						},
						sheetChoiceRow("准时提醒", ui.Icon(lucide.Bell, 15, colors.Muted), func() bool {
							m := remMinutes.Get()
							return remPolicy.Get() == "at_due" || (m != nil && *m == 0)
						}, "rem-0", func() {
							z := 0
							remPolicy.Set("custom")
							remMinutes.Set(&z)
							dirty.Set(true)
							if !creating {
								persistExisting(false)
							}
							remSheetOpen.Set(false)
						}),
						sheetChoiceRow("提前 15 分钟", ui.Icon(lucide.Bell, 15, colors.Muted), func() bool {
							m := remMinutes.Get()
							return m != nil && *m == 15
						}, "rem-15", func() {
							v := 15
							remPolicy.Set("custom")
							remMinutes.Set(&v)
							dirty.Set(true)
							if !creating {
								persistExisting(false)
							}
							remSheetOpen.Set(false)
						}),
						sheetChoiceRow("提前 30 分钟", ui.Icon(lucide.Bell, 15, colors.Muted), func() bool {
							m := remMinutes.Get()
							return m != nil && *m == 30
						}, "rem-30", func() {
							v := 30
							remPolicy.Set("custom")
							remMinutes.Set(&v)
							dirty.Set(true)
							if !creating {
								persistExisting(false)
							}
							remSheetOpen.Set(false)
						}),
						sheetChoiceRow("提前 1 小时", ui.Icon(lucide.Bell, 15, colors.Muted), func() bool {
							m := remMinutes.Get()
							return m != nil && *m == 60
						}, "rem-60", func() {
							v := 60
							remPolicy.Set("custom")
							remMinutes.Set(&v)
							dirty.Set(true)
							if !creating {
								persistExisting(false)
							}
							remSheetOpen.Set(false)
						}),
						sheetChoiceRow("提前 1 天", ui.Icon(lucide.Bell, 15, colors.Muted), func() bool {
							m := remMinutes.Get()
							return m != nil && *m == 1440
						}, "rem-1440", func() {
							v := 1440
							remPolicy.Set("custom")
							remMinutes.Set(&v)
							dirty.Set(true)
							if !creating {
								persistExisting(false)
							}
							remSheetOpen.Set(false)
						}),
						sheetChoiceRow("关闭提醒", ui.Icon(lucide.X, 15, colors.Muted), func() bool {
							p := remPolicy.Get()
							return p == "" || p == "none"
						}, "rem-none", func() {
							remPolicy.Set("none")
							remMinutes.Set(nil)
							dirty.Set(true)
							if !creating {
								persistExisting(false)
							}
							remSheetOpen.Set(false)
						}),
					},
				},
			),

			// 03d · 分类与优先级 Sheet
			v5Sheet(cx, catSheetOpen.Get, func() {
				catSheetOpen.Set(false)
				if !creating && dirty.GetUntracked() {
					persistExisting(false)
				}
			},
				core.View{
					Style: core.Style{Gap: 10},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
							Children: []core.Node{
								core.Text{
									Content:   "分类与优先级",
									Style:     core.Style{FontSize: 16, FontWeight: ui.Semibold},
									StyleFunc: ui.Colored(colors.Text),
								},
								ui.Button{
									Text:    "确定",
									Variant: ui.ButtonPrimary,
									OnPress: func() {
										catSheetOpen.Set(false)
										if !creating && dirty.GetUntracked() {
											persistExisting(false)
										}
									},
									Style: core.Style{Height: core.Pt(30), CornerRadius: 8, Padding: core.Symmetric(0, 12)},
								},
							},
						},
						core.Text{Content: "优先级", Style: core.Style{FontSize: 12, FontWeight: ui.Medium}, StyleFunc: ui.Colored(colors.Muted)},
						core.View{
							Style: core.Style{Direction: core.Row, Gap: 6},
							Children: func() []core.Node {
								opts := []struct {
									p     int
									label string
								}{{1, "高"}, {0, "普通"}, {-1, "低"}}
								nodes := make([]core.Node, 0, len(opts))
								for _, o := range opts {
									prio, lbl := o.p, o.label
									active := func() bool { return priority.Get() == prio }
									nodes = append(nodes, base.Button{
										Label:  lbl + "优先级",
										TestID: fmt.Sprintf("prio-%d", prio),
										OnPress: func(core.PressEvent) {
											priority.Set(prio)
											dirty.Set(true)
											cx.PlayHaptic(core.HapticSelection)
										},
										Style: core.Style{
											FlexGrow:       1,
											FlexBasis:      core.Pt(0),
											Height:         core.Pt(34),
											CornerRadius:   8,
											BorderWidth:    1,
											Direction:      core.Row,
											Gap:            4,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
										},
										StyleFunc: func() core.Style {
											if active() {
												if prio == 0 {
													return core.Style{Background: colors.Inset(), BorderColor: colors.Accent()}
												}
												c := priorityColor(cx, prio)
												return core.Style{Background: c, BorderColor: c}
											}
											if prio > 0 {
												c := priorityColor(cx, prio)
												return core.Style{Background: ui.Alpha(c, 0.10), BorderColor: ui.Alpha(c, 0.22)}
											}
											return core.Style{Background: colors.Inset(), BorderColor: colors.Border()}
										},
										Children: []core.Node{
											core.Show{
												When: func() bool { return prio > 0 },
												Then: func(*core.Scope) core.Node {
													return ui.Icon(lucide.Flag, 12, func() core.Color {
														if active() {
															return colors.OnAccent()
														}
														return priorityColor(cx, prio)
													})
												},
											},
											core.Text{
												Content: lbl,
												Style:   core.Style{FontSize: 12.5, FontWeight: ui.Semibold},
												StyleFunc: func() core.Style {
													if active() && prio > 0 {
														return core.Style{Color: colors.OnAccent()}
													}
													if prio > 0 {
														return core.Style{Color: priorityColor(cx, prio)}
													}
													return core.Style{Color: colors.Text()}
												},
											},
										},
									})
								}
								return nodes
							}(),
						},
						core.Text{Content: "所属分类", Style: core.Style{FontSize: 12, FontWeight: ui.Medium}, StyleFunc: ui.Colored(colors.Muted)},
						core.Show{
							When: func() bool { return len(state.viewCache.Get().Categories) == 0 },
							Then: func(*core.Scope) core.Node {
								return core.Text{
									Content:   "暂无分类，可在「我的 → 分类管理」创建",
									Style:     core.Style{FontSize: 13, Padding: core.All(8)},
									StyleFunc: ui.Colored(colors.Muted),
								}
							},
							Else: func(*core.Scope) core.Node {
								return core.Each(
									func() []api.Category { return state.viewCache.Get().Categories },
									func(c api.Category) int64 { return c.ID },
									func(cx *core.Scope, cat func() api.Category, _ func() int) core.Node {
										selected := func() bool { return slices.Contains(catIDs.Get(), cat().ID) }
										leading := core.View{
											Style: core.Style{Width: core.Pt(10), Height: core.Pt(10), CornerRadius: 5},
											StyleFunc: func() core.Style {
												return core.Style{Background: softenCategoryColor(cx, cat().Color)}
											},
										}
										return sheetChoiceRow(cat().Name, leading, selected, fmt.Sprintf("detail-cat-%d", cat().ID), func() {
											id := cat().ID
											cur := slices.Clone(catIDs.GetUntracked())
											if idx := slices.Index(cur, id); idx >= 0 {
												cur = slices.Delete(cur, idx, idx+1)
											} else {
												cur = append(cur, id)
											}
											catIDs.Set(cur)
											dirty.Set(true)
										})
									},
								)
							},
						},
					},
				},
			),

			// Status Sheet
			v5Sheet(cx, statusSheetOpen.Get, func() { statusSheetOpen.Set(false) },
				core.View{
					Style: core.Style{Gap: 4},
					Children: []core.Node{
						core.Text{
							Content:   "任务状态",
							Style:     core.Style{FontSize: 16, FontWeight: ui.Semibold, Padding: core.Edges{Bottom: 6, Left: 4}},
							StyleFunc: ui.Colored(colors.Text),
						},
						sheetChoiceRow("待办", ui.Icon(lucide.Circle, 16, colors.Muted), func() bool { return status.Get() == "pending" }, "status-pending", func() {
							status.Set("pending")
							dirty.Set(true)
							commitStatus()
							statusSheetOpen.Set(false)
						}),
						sheetChoiceRow("进行中", ui.Icon(lucide.Clock, 16, colors.Info), func() bool { return status.Get() == "in_progress" }, "status-in-progress", func() {
							status.Set("in_progress")
							dirty.Set(true)
							commitStatus()
							statusSheetOpen.Set(false)
						}),
						sheetChoiceRow("已完成", ui.Icon(lucide.Check, 16, colors.Up), func() bool { return status.Get() == "completed" }, "status-completed", func() {
							status.Set("completed")
							dirty.Set(true)
							commitStatus()
							statusSheetOpen.Set(false)
						}),
						sheetChoiceRow("已取消", ui.Icon(lucide.X, 16, colors.Muted), func() bool { return status.Get() == "cancelled" }, "status-cancelled", func() {
							status.Set("cancelled")
							dirty.Set(true)
							commitStatus()
							statusSheetOpen.Set(false)
						}),
						sheetChoiceRow("已跳过", ui.Icon(lucide.ChevronRight, 16, colors.Muted), func() bool { return status.Get() == "skipped" }, "status-skipped", func() {
							status.Set("skipped")
							dirty.Set(true)
							commitStatus()
							statusSheetOpen.Set(false)
						}),
					},
				},
			),

			// 03e · 任务动态 History Sheet
			v5Sheet(cx, historySheetOpen.Get, func() { historySheetOpen.Set(false) },
				core.View{
					TestID: "detail-history-sheet",
					Style:  core.Style{Gap: 8},
					Children: []core.Node{
						core.View{
							Style: core.Style{
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifySpaceBetween,
							},
							Children: []core.Node{
								core.View{
									Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
									Children: []core.Node{
										ui.Icon(lucide.RotateCcwClock, 17, colors.Accent),
										core.Text{
											Content:   "任务动态与详情",
											Style:     core.Style{FontSize: 16, FontWeight: ui.Semibold},
											StyleFunc: ui.Colored(colors.Text),
										},
									},
								},
								ui.IconButton{
									Icon:    lucide.X,
									Label:   "关闭",
									Size:    30,
									Tint:    colors.Muted,
									OnPress: func() { historySheetOpen.Set(false) },
								},
							},
						},
						// Filter Tabs: 全部 | 属性变更 | 同步记录
						core.View{
							Style: core.Style{Direction: core.Row, Gap: 8, Borders: core.Edges{Bottom: 1}},
							StyleFunc: func() core.Style {
								return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
							},
							Children: func() []core.Node {
								tabs := []struct{ key, label string }{
									{"all", "全部"}, {"prop", "属性变更"}, {"sync", "同步记录"},
								}
								out := make([]core.Node, 0, len(tabs))
								for _, t := range tabs {
									k, lbl := t.key, t.label
									active := func() bool { return activityFilter.Get() == k }
									out = append(out, base.Button{
										Label:   lbl,
										OnPress: func(core.PressEvent) { activityFilter.Set(k) },
										Style:   core.Style{Padding: core.Edges{Top: 4, Right: 8, Bottom: 8, Left: 8}},
										Children: []core.Node{
											core.Text{
												Content: lbl,
												Style:   core.Style{FontSize: 12.5, FontWeight: ui.Medium},
												StyleFunc: func() core.Style {
													if active() {
														return core.Style{Color: colors.Accent(), FontWeight: ui.Semibold}
													}
													return core.Style{Color: colors.Muted()}
												},
											},
											core.View{
												Style: core.Style{Position: core.Absolute, Right: core.Pt(4), Bottom: core.Pt(0), Left: core.Pt(4), Height: core.Pt(2), CornerRadius: 1},
												StyleFunc: func() core.Style {
													if active() {
														return core.Style{Background: colors.Accent()}
													}
													return core.Style{Background: core.Transparent}
												},
											},
										},
									})
								}
								return out
							}(),
						},
						boostedScroll(cx, core.Scroll{
							Style: core.Style{MaxHeight: core.Pt(320)},
							Children: []core.Node{
								core.Dynamic(func(cx *core.Scope) core.Node {
									if activitiesBusy.Get() {
										return core.View{
											Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.All(14)},
											Children: []core.Node{
												ui.Spinner{},
												core.Text{Content: "正在加载动态...", Style: core.Style{FontSize: 13}, StyleFunc: ui.Colored(colors.Muted)},
											},
										}
									}
									list := activities.Get()
									f := activityFilter.Get()
									var rows []core.Node
									for _, a := range list {
										summary, meta, kind := formatActivityEntry(a, state.location())
										if f != "all" && f != kind {
											continue
										}
										dotCol := colors.Accent
										if kind == "sync" {
											dotCol = colors.Up
										}
										rows = append(rows, historyTimelineRow(dotCol, summary, meta))
									}
									if len(rows) == 0 {
										// Fallback local lifecycle timeline when offline or no audit log yet
										if f == "all" || f == "sync" {
											syncTxt := fmt.Sprintf("已同步至服务器 · 版本 #%d", initial.Revision)
											syncCol := colors.Up
											if state.TaskHasPending(taskID) {
												syncTxt = "本地有待同步修改"
												syncCol = colors.Warn
											}
											rows = append(rows, historyTimelineRow(syncCol, syncTxt, state.session.Get().Server))
										}
										if f == "all" || f == "prop" {
											if initial.CompletedAt != nil {
												rows = append(rows, historyTimelineRow(colors.Up, "任务已完成", initial.CompletedAt.In(loc).Format("2006-01-02 15:04")))
											}
											if !initial.UpdatedAt.IsZero() {
												rows = append(rows, historyTimelineRow(colors.Accent, "最近更新", initial.UpdatedAt.In(loc).Format("2006-01-02 15:04")))
											}
											if !initial.CreatedAt.IsZero() {
												rows = append(rows, historyTimelineRow(colors.Muted, "创建任务", initial.CreatedAt.In(loc).Format("2006-01-02 15:04")))
											}
										}
									}
									return core.View{Children: rows}
								}),
							},
						}),
					},
				},
			),

			// Delete Confirmation AlertDialog
			ui.AlertDialog{
				Open: deleteConfirm.Get,
				OnOpenChange: func(open bool, _ base.Reason) {
					deleteConfirm.Set(open)
				},
				Title:       "删除任务",
				Description: "确定要删除这条任务吗？该操作会同步到服务器。",
				TestID:      "detail-delete-dialog",
				Actions: []ui.AlertAction{
					{
						Text:    "取消",
						Variant: ui.ButtonOutline,
						Role:    core.AlertCancel,
					},
					{
						Text:   "删除",
						Color:  colors.Danger,
						Role:   core.AlertDestructive,
						TestID: "detail-delete-confirm",
						OnPress: func() {
							latest, ok := state.FindTask(taskID)
							if !ok {
								latest = initial
							}
							if err := state.DeleteTask(latest); err == nil {
								nav.Pop(1)
							}
						},
					},
				},
			},
		},
	}

	return v5Page(cx, "task-detail-page", goBack, header, detailBody)
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

func sameInt(a, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func sortedIDs(ids []int64) []int64 {
	out := slices.Clone(ids)
	slices.Sort(out)
	return out
}

func nonNilIDs(ids []int64) []int64 {
	if ids == nil {
		return []int64{}
	}
	return ids
}
