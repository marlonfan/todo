package app

import (
	"testing"
	"time"

	"todo-native/internal/api"
)

func TestCompletionFeedbackSurvivesFastOccurrenceProjectionReplacement(t *testing.T) {
	now := time.Now()
	before := api.Task{ID: 7, Title: "本次任务", Status: "pending", InstanceID: "7_20261111", OccurrenceDate: "2026-11-11"}
	a := &App{}
	a.interaction.recordStatus(before, "completed", "acknowledged", now)
	next := before
	next.InstanceID = "7_20261112"
	next.OccurrenceDate = "2026-11-12"
	// A fast server response has already replaced today's occurrence in Next.
	// The completed row is gone at once and only the next occurrence shows.
	visible := a.interactionTasks([]api.Task{next}, "all", "", now)
	if len(visible) != 1 || visible[0].InstanceID != next.InstanceID || len(a.interaction.statuses) != 0 {
		t.Fatal("completed occurrence must give way to the next one immediately", visible)
	}
}
