package app

import (
	"time"

	"todo-native/internal/api"
)

// occurrenceAdvanceWait bounds how long the detail waits for the server's next
// occurrence (fetched right after a recurring status write) before giving up.
const occurrenceAdvanceWait = 20 * time.Second

// occurrenceAdvance remembers a recurring instance completed or skipped from
// its open detail, so the detail moves on to the series' next occurrence.
type occurrenceAdvance struct {
	from  api.Task
	until time.Time
}

// advanceOccurrenceIfReady opens the next pending occurrence of the series once
// it is known. It stops when the user selects something else, restores the
// instance (or the write fails back to pending), or the wait runs out.
func (a *App) advanceOccurrenceIfReady() {
	adv := a.occurrenceAdvance
	if adv == nil {
		return
	}
	if a.selectedOccurrence == nil || taskRowKey(*a.selectedOccurrence) != taskRowKey(adv.from) ||
		a.selectedOccurrence.Status == "pending" || time.Now().After(adv.until) {
		a.occurrenceAdvance = nil
		return
	}
	next, ok := a.nextPendingOccurrence(adv.from)
	if !ok {
		return
	}
	a.occurrenceAdvance = nil
	a.openTask(next)
}

func (a *App) nextPendingOccurrence(from api.Task) (api.Task, bool) {
	var best api.Task
	found := false
	for _, task := range a.cachedProjectedTasks(time.Now().In(a.location())) {
		if task.ID != from.ID || task.InstanceID == "" || task.InstanceID == from.InstanceID ||
			task.Status != "pending" || task.OccurrenceDate <= from.OccurrenceDate {
			continue
		}
		if entry, held := a.interaction.statuses[taskRowKey(task)]; held && entry.status != "pending" {
			continue
		}
		if !found || task.OccurrenceDate < best.OccurrenceDate {
			best, found = task, true
		}
	}
	return best, found
}
