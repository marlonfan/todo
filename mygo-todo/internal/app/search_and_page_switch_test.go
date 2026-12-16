package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"todo-native/internal/api"
)

// Search results scroll freely: the chosen result scrolls into view when
// it changes, not in every frame.
func TestSearchResultsScrollWhileAResultIsChosen(t *testing.T) {
	a := detailEntryApp(t, "all")
	for i := range 40 {
		a.tasks = append(a.tasks, api.Task{ID: int64(40 - i), Title: fmt.Sprintf("搜索任务 %03d", i), Status: "pending"})
	}
	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()
	a.openTaskSearch()
	tt.Frame()
	a.query = "搜索任务"
	tt.Frame()
	results, ok := tt.Access("搜索结果列表")
	if !ok {
		t.Fatal("missing search results")
	}
	before, _ := tt.Access("搜索结果 " + a.tasks[0].Title)
	tt.Scroll(results.Bounds.X+results.Bounds.W/2, results.Bounds.Y+results.Bounds.H/2, 0, 300)
	tt.Advance(time.Second)
	after, _ := tt.Access("搜索结果 " + a.tasks[0].Title)
	if after.Bounds.Y > before.Bounds.Y-200 {
		t.Fatalf("results snapped back to the chosen one: first row %v -> %v", before.Bounds.Y, after.Bounds.Y)
	}
}

// Opening a result closes the search and clears it, so the list shows every
// task again and the next search starts empty.
func TestOpeningASearchResultClearsTheSearch(t *testing.T) {
	a := detailEntryApp(t, "all")
	a.tasks = []api.Task{{ID: 1, Title: "供应商沟通", Status: "pending"}, {ID: 2, Title: "整理周报", Status: "pending"}}
	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()
	a.openTaskSearch()
	tt.Frame()
	a.query = "供应商"
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Advance(time.Second)
	if a.search.Open || a.query != "" {
		t.Fatalf("search stayed open or kept %q", a.query)
	}
	if a.selectedTaskID != 1 || !tt.HasText("整理周报") {
		t.Fatal("result not open or list still filtered", a.selectedTaskID, tt.Texts())
	}
	a.openTaskSearch()
	tt.Frame()
	if field, ok := tt.AccessByRole(ui.RoleTextField, "搜索任务"); !ok || field.Value != "" {
		t.Fatalf("next search did not start empty: %+v", field)
	}
}

// Switching between task lists keeps the open task.
func TestSwitchingListsKeepsTheOpenTask(t *testing.T) {
	a := detailEntryApp(t, "all")
	a.tasks = []api.Task{{ID: 1, Title: "保留的任务", Status: "pending"}, {ID: 2, Title: "另一个任务", Status: "pending"}}
	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()
	if err := tt.Click("保留的任务"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	for _, page := range []string{"inbox", "today", "completed", "all"} {
		a.changePage(page)
		tt.Advance(time.Second)
		if !a.editing || a.selectedTaskID != 1 || a.page != page {
			t.Fatalf("switching to %s dropped the open task (editing=%v selected=%d)", page, a.editing, a.selectedTaskID)
		}
	}
	a.changePage("calendar")
	tt.Advance(time.Second)
	if a.editing || a.selectedTaskID != 0 {
		t.Fatal("leaving the task lists kept the task open")
	}
}
