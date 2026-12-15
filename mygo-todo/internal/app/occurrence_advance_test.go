package app

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"todo-native/internal/api"
	"todo-native/internal/storage"
)

func TestSkippingOpenOccurrenceAdvancesToNextOne(t *testing.T) {
	for _, status := range []string{"skipped", "completed"} {
		t.Run(status, func(t *testing.T) {
			a := New(storage.Store{Dir: t.TempDir()})
			defer a.Close()
			a.client, _ = api.New(api.DefaultServer, "")
			a.session = api.Session{Server: api.DefaultServer, User: api.User{ID: 1, Timezone: "UTC"}}
			day := dayStart(time.Now().UTC())
			series := api.Task{ID: 4, Title: "每日站会", Status: "pending", Revision: 1, StartTime: &day, RecurrenceRule: json.RawMessage(`{"freq":"daily"}`)}
			occ := func(d int) api.Occurrence {
				at := day.AddDate(0, 0, d).Add(9 * time.Hour)
				return api.Occurrence{TaskID: 4, InstanceID: "4_" + at.Format("20060102"), Status: "pending", StartTime: at, OriginalDate: dayStart(at)}
			}
			a.adoptCache(storage.Cache{Server: api.DefaultServer, UserID: 1, Tasks: []api.Task{series}, Next: []api.Occurrence{occ(0)}})
			tt := ui.NewTester(a.view, 1280, 800)
			current := a.cachedTaskList("all", "", time.Now())[0]
			a.openTask(current)
			tt.Frame()
			if a.selectedOccurrence == nil || a.selectedOccurrence.InstanceID != current.InstanceID {
				t.Fatalf("occurrence not open: %+v", a.selectedOccurrence)
			}

			a.setTaskStatus(*a.selectedOccurrence, status)
			tt.Frame()
			if a.selectedOccurrence == nil || a.selectedOccurrence.InstanceID != current.InstanceID || a.occurrenceAdvance == nil {
				t.Fatal("detail must wait on the acted instance until the next one is known")
			}

			// The server's refreshed next-occurrence list arrives with the receipt.
			state := a.cache
			state.Next = []api.Occurrence{occ(1)}
			a.adoptCache(state)
			tt.Frame()
			if a.selectedOccurrence == nil || a.selectedOccurrence.InstanceID != occ(1).InstanceID {
				t.Fatalf("detail did not advance to the next occurrence: %+v", a.selectedOccurrence)
			}
			if a.occurrenceAdvance != nil {
				t.Fatal("advance must clear once it has moved on")
			}
		})
	}
}

func TestOccurrenceAdvanceStopsWhenUserMovesOn(t *testing.T) {
	a := New(storage.Store{Dir: t.TempDir()})
	defer a.Close()
	a.client, _ = api.New(api.DefaultServer, "")
	from := api.Task{ID: 4, InstanceID: "4_20261215", OccurrenceDate: "2026-12-15", Status: "skipped"}
	a.selectedOccurrence = &api.Task{ID: 9, InstanceID: "9_20261215"}
	a.occurrenceAdvance = &occurrenceAdvance{from: from, until: time.Now().Add(time.Minute)}
	a.advanceOccurrenceIfReady()
	if a.occurrenceAdvance != nil || a.selectedOccurrence.ID != 9 {
		t.Fatal("selecting another task must cancel the pending advance")
	}
	restored := from
	restored.Status = "pending"
	a.selectedOccurrence = &restored
	a.occurrenceAdvance = &occurrenceAdvance{from: from, until: time.Now().Add(time.Minute)}
	a.advanceOccurrenceIfReady()
	if a.occurrenceAdvance != nil {
		t.Fatal("restoring the instance must cancel the pending advance")
	}
}
