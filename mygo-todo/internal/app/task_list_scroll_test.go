package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"todo-native/internal/api"
)

// An open task must not pin the list: the selected row scrolls into view
// when it is chosen, and the user can then scroll it away.
func TestTaskListScrollsWhileTaskIsOpen(t *testing.T) {
	a := detailEntryApp(t, "all")
	for i := range 80 {
		a.tasks = append(a.tasks, api.Task{ID: int64(80 - i), Title: fmt.Sprintf("滚动任务 %03d", i), Status: "pending"})
	}
	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()
	if err := tt.Click(a.tasks[0].Title); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if a.highlightedTaskKey == "" {
		t.Fatal("opening a task did not highlight its row")
	}
	list, ok := tt.Access("任务列表")
	if !ok {
		t.Fatal("missing task list")
	}
	x, y := list.Bounds.X+list.Bounds.W/2, list.Bounds.Y+list.Bounds.H/2
	tt.Scroll(x, y, 0, 400)
	tt.Advance(time.Second)
	if a.taskListScroll.Y < 300 {
		t.Fatalf("list snapped back to the open task: scrolled to %v, want about 400", a.taskListScroll.Y)
	}

	// Choosing another row with the keyboard still brings it into view.
	tt.Scroll(x, y, 0, -4000)
	tt.Advance(time.Second)
	for range 40 {
		tt.Key(0, ui.KeyDown)
	}
	tt.Advance(time.Second)
	if a.taskListScroll.Y < 300 {
		t.Fatalf("keyboard selection far down did not scroll the list: %v", a.taskListScroll.Y)
	}
}
