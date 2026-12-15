package syncer

import (
	"testing"

	"nsgo-todo/internal/api"
	"nsgo-todo/internal/storage"
)

// Edits made while a flush is in flight must survive the flush: before, the
// flush's snapshot replaced the cache and those writes were silently lost.
func TestMergeLocalWritesKeepsWritesQueuedDuringFlush(t *testing.T) {
	base := storage.Cache{Tasks: []api.Task{{ID: 1, Title: "已有任务", Status: "pending", Revision: 3}}}
	snapshot, err := Enqueue(base, "POST", "/tasks", map[string]any{"title": "新任务"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	creation := snapshot.Outbox[0]

	// While the creation is being sent, the user edits another task and the
	// task being created.
	live, err := Enqueue(snapshot, "PUT", "/tasks/1", map[string]any{"title": "改过的标题"}, 3)
	if err != nil {
		t.Fatal(err)
	}
	live, err = Enqueue(live, "PATCH", "/tasks/-1/status", map[string]any{"status": "completed"}, 0)
	if err != nil {
		t.Fatal(err)
	}

	sent := Clone(snapshot)
	sent.Outbox[0].Sent = true
	flushed, err := ApplyTaskReceipt(sent, creation.ID, api.Task{ID: 99, Title: "新任务", Status: "pending", Revision: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(flushed.Outbox) != 0 {
		t.Fatalf("flush should have drained its own writes: %+v", flushed.Outbox)
	}

	merged, carried := MergeLocalWrites(flushed, snapshot, live)
	if !carried || len(merged.Outbox) != 2 {
		t.Fatalf("writes queued during the flush were dropped: carried=%v outbox=%+v", carried, merged.Outbox)
	}
	edit, status := merged.Outbox[0], merged.Outbox[1]
	if edit.TaskID != 1 || edit.Revision != 3 {
		t.Fatalf("edit of an existing task changed: %+v", edit)
	}
	if status.TaskID != 99 || status.Revision != 1 || status.Suffix != "/status" {
		t.Fatalf("write to the created task must target its server ID and revision: %+v", status)
	}
	view := View(merged)
	for _, task := range view.Tasks {
		if task.ID == 1 && task.Title != "改过的标题" {
			t.Fatalf("the queued edit no longer shows: %+v", task)
		}
		if task.ID == 99 && task.Status != "completed" {
			t.Fatalf("the queued status no longer shows: %+v", task)
		}
	}

	// Nothing queued meanwhile: the flush result stands as-is.
	if _, carried := MergeLocalWrites(flushed, snapshot, snapshot); carried {
		t.Fatal("no new writes, nothing to carry")
	}
}
