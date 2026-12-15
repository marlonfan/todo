package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"todo-native/internal/api"
	"todo-native/internal/storage"
)

// Inbox is "not yet filed into a category", as on the web client. A task
// captured in the inbox with a parsed time ("今天晚上9点前…") must stay visible
// there while also appearing in Today.
func TestInboxKeepsDatedUncategorizedTasks(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, loc)
	tonight := time.Date(2026, 12, 15, 21, 0, 0, 0, loc)
	tasks := []api.Task{
		{ID: 1, Status: "pending", Title: "今晚完成供应商沟通", DueDate: &tonight},
		{ID: 2, Status: "pending", Title: "未定日期的想法"},
		{ID: 3, Status: "pending", Title: "已归类任务", StartTime: &tonight, Categories: []api.Category{{ID: 9}}},
		{ID: 4, Status: "completed", Title: "已完成"},
	}
	ids := func(list []api.Task) []int64 {
		out := []int64{}
		for _, task := range list {
			out = append(out, task.ID)
		}
		return out
	}
	inbox := filteredTasks(tasks, "inbox", "", now)
	if len(inbox) != 2 || !containsID(inbox, 1) || !containsID(inbox, 2) {
		t.Fatalf("inbox must hold every pending uncategorized task, got %v", ids(inbox))
	}
	today := filteredTasks(tasks, "today", "", now)
	if len(today) != 2 || !containsID(today, 1) || !containsID(today, 3) {
		t.Fatalf("today must still include the dated inbox task, got %v", ids(today))
	}

	a := New(storage.Store{Dir: t.TempDir()})
	defer a.Close()
	a.session = api.Session{User: api.User{Timezone: "Asia/Shanghai"}}
	a.adoptCache(storage.Cache{Tasks: tasks})
	if got := a.pageCount("inbox"); got != 2 {
		t.Fatalf("inbox badge must match the inbox list, got %d", got)
	}
}

func containsID(list []api.Task, id int64) bool {
	for _, task := range list {
		if task.ID == id {
			return true
		}
	}
	return false
}

// Switching lists must swap the whole list at once. Before, every row ran its
// own collapse/expand lifecycle, which read as a venetian-blind effect.
func TestSwitchingTaskListsDoesNotCollapseRows(t *testing.T) {
	a := New(storage.Store{Dir: t.TempDir()})
	defer a.Close()
	a.client, _ = api.New(api.DefaultServer, "")
	a.session = api.Session{Server: api.DefaultServer, User: api.User{ID: 1, Timezone: "UTC"}}
	soon := time.Now().UTC().Add(-time.Hour)
	cat := []api.Category{{ID: 7, Name: "工作"}}
	a.adoptCache(storage.Cache{Server: api.DefaultServer, UserID: 1, SavedAt: time.Now(), Tasks: []api.Task{
		{ID: 1, Title: "收集箱想法", Status: "pending"},
		{ID: 2, Title: "今天第一件", Status: "pending", StartTime: &soon, Categories: cat},
		{ID: 3, Title: "今天第二件", Status: "pending", StartTime: &soon, Categories: cat},
	}})
	a.page = "inbox"
	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()
	if _, ok := tt.Access("任务行 收集箱想法"); !ok {
		t.Fatal("inbox row missing")
	}

	a.page = "today"
	// The tester's clock stays put, so any enter animation is still at its
	// first frame here: rows must already be laid out at full height.
	tt.Frame()
	first, ok1 := tt.Access("任务行 今天第一件")
	second, ok2 := tt.Access("任务行 今天第二件")
	if !ok1 || !ok2 {
		t.Fatalf("today rows missing: %v", tt.Texts())
	}
	// A collapsing row keeps its layout box but is clipped to nothing, so
	// check what is painted: each new row's checkbox must already be drawn.
	img := tt.Image()
	for _, row := range []ui.Rect{first.Bounds, second.Bounds} {
		bg := img.RGBAAt(int(row.X+row.W/2), int(row.Y+row.H-2))
		painted := 0
		for y := int(row.Y + taskRowPadY); y < int(row.Y+taskRowPadY+32); y++ {
			for x := int(row.X + 8); x < int(row.X+40); x++ {
				if img.RGBAAt(x, y) != bg {
					painted++
				}
			}
		}
		if painted == 0 {
			t.Fatalf("row at %v is not painted on the first frame after a list switch (collapsed)", row)
		}
	}
}

// Rows are one dense line: trailing metadata shares the title's line, and on
// hover the row actions take its place instead of reserving an empty strip.
func TestTaskRowTrailingMetaSwapsWithActionsOnHover(t *testing.T) {
	now := time.Now()
	later := now.Add(2 * time.Hour)
	a := New(storage.Store{Dir: t.TempDir()})
	defer a.Close()
	a.page = "all"
	tasks := []api.Task{
		{ID: 1, Title: "收集箱里的短任务", Status: "pending"},
		{ID: 2, Title: "有时间和分类的任务", Status: "pending", StartTime: &later, Categories: []api.Category{{ID: 3, Name: "工作", Emoji: "💼"}}},
		{ID: 3, Title: "低优先级任务", Status: "pending", Priority: -1},
	}
	a.editing, a.draft.Task.ID = true, 3
	tt := ui.NewTester(func(c *ui.Context) {
		applyAppTheme(c)
		ui.Column(c).Width(taskListDefaultWidth - 12).Gap(3).Children(func() {
			for _, task := range tasks {
				ui.Box(c.Key(task.ID)).FillWidth().Children(func() { a.taskListItem(c, task, now) })
			}
		})
	}, 420, 200)
	tt.Frame()

	plain, _ := tt.Access("任务行 " + tasks[0].Title)
	dated, _ := tt.Access("任务行 " + tasks[1].Title)
	if plain.Bounds.H != taskSingleRowHeight || dated.Bounds.H != taskSingleRowHeight {
		t.Fatalf("rows with and without metadata must share one dense height: %v %v", plain.Bounds, dated.Bounds)
	}
	timeText, _ := taskRowTimeLabel(tasks[1], now, a.location(), false)
	title, _ := tt.Find(tasks[1].Title)
	timeRect, ok := tt.Find(timeText)
	category, okCat := tt.Find("💼 工作")
	if !ok || !okCat {
		t.Fatalf("trailing metadata missing: %v", tt.Texts())
	}
	if timeRect.X < title.X+title.W || timeRect.Y > title.Y+title.H || category.X > timeRect.X {
		t.Fatalf("metadata must trail the title on its line, time last: title=%v category=%v time=%v", title, category, timeRect)
	}
	if !tt.HasText("低优先级") {
		t.Fatalf("selected low-priority row keeps its hint: %v", tt.Texts())
	}

	tt.Move(dated.Bounds.X+60, dated.Bounds.Y+dated.Bounds.H/2)
	tt.Frame()
	more, ok := tt.Access("更多操作 " + tasks[1].Title)
	if !ok || more.Bounds.X+more.Bounds.W != dated.Bounds.X+dated.Bounds.W-8 {
		t.Fatalf("row actions must sit at the trailing edge on hover: %v", more)
	}
	hoverTitle, _ := tt.Find(tasks[1].Title)
	if hoverTitle != title {
		t.Fatalf("hover must not re-wrap or move the title: %v -> %v", title, hoverTitle)
	}
	// Count painted pixels of the time label in the gaps around the hover
	// icons (grip at -69..-55, ellipsis at -32..-16 from the row's end).
	inked := func() int {
		img := tt.Image()
		right := dated.Bounds.X + dated.Bounds.W
		bg := img.RGBAAt(int(dated.Bounds.X+190), int(timeRect.Y+timeRect.H/2))
		n := 0
		for _, span := range [][2]float32{{right - 53, right - 34}, {right - 14, right - 9}} {
			for y := int(timeRect.Y); y < int(timeRect.Y+timeRect.H); y++ {
				for x := int(max(span[0], timeRect.X)); x < int(span[1]); x++ {
					if img.RGBAAt(x, y) != bg {
						n++
					}
				}
			}
		}
		return n
	}
	if n := inked(); n != 0 {
		t.Fatalf("trailing metadata should give way to row actions on hover (%d px still drawn)", n)
	}
	tt.Move(1, 199)
	tt.Frame()
	if inked() == 0 {
		t.Fatal("metadata must come back once the pointer leaves")
	}
}

// A quick-added task must either stay in the list it was typed into or say
// where it went: the original report was a task "vanishing" from the inbox.
func TestQuickAddStaysVisibleOrNamesItsDestination(t *testing.T) {
	for _, tc := range []struct {
		page, title, toast string
	}{
		{"inbox", "今天晚上9点前完成供应商模式的供给内容准备沟通", ""},
		{"today", "明天下午3点 见客户", "已添加到「即将到来」"},
		{"upcoming", "整理周报", ""},
		{"today", "下午3点 复盘", ""},
	} {
		t.Run(tc.page+"/"+tc.title, func(t *testing.T) {
			a := New(storage.Store{Dir: t.TempDir()})
			defer a.Close()
			a.client, _ = api.New(api.DefaultServer, "")
			a.session.User = api.User{ID: 1, Timezone: "Asia/Shanghai", DefaultTaskStartTime: "09:00", DefaultAfternoonTime: "15:00"}
			a.page = tc.page
			a.ensureQuickDraft()
			a.quick.Draft.Title = tc.title
			a.submitQuickTask()
			if len(a.tasks) != 1 {
				t.Fatalf("task not created: %v", a.failure)
			}
			visible := false
			for _, task := range a.cachedTaskList(tc.page, "", time.Now().In(a.location())) {
				visible = visible || task.ID == a.tasks[0].ID
			}
			toast := ""
			for _, pending := range a.pendingToasts {
				toast = pending.Title
			}
			if toast != tc.toast {
				t.Fatalf("toast = %q, want %q", toast, tc.toast)
			}
			if tc.toast == "" && !visible {
				t.Fatalf("task added in %s silently left the list: %+v", tc.page, a.tasks[0])
			}
		})
	}
}
