package syncer

import (
	"strings"

	"nsgo-todo/internal/storage"
)

// MergeLocalWrites folds writes the user queued while a flush was running
// back into the flush's result. A flush works on a snapshot taken when it
// started; taking its result as the new cache as-is would silently drop
// every edit made meanwhile, which never reached the server either.
//
// flushed is the flush's result, snapshot the state it started from and live
// the cache now. Writes in live but not in snapshot are appended; those that
// target a task the flush just created get its server ID, and the new
// revision when they were written against the creation. It reports whether
// any write was carried over, so the caller flushes again.
func MergeLocalWrites(flushed, snapshot, live storage.Cache) (storage.Cache, bool) {
	out := Clone(flushed)
	// The flush never touches profile preferences.
	out.ProfileChanges = live.ProfileChanges

	known := make(map[string]bool, len(snapshot.Outbox))
	for _, op := range snapshot.Outbox {
		known[op.ID] = true
	}
	// Local IDs of creations the flush acknowledged, by server ID.
	created := map[int64]int64{}
	for _, op := range snapshot.Outbox {
		if op.Method != "POST" || op.TaskID >= 0 {
			continue
		}
		for serverID, key := range out.ReminderKeys {
			if serverID > 0 && key == "local:"+op.ID {
				created[op.TaskID] = serverID
			}
		}
	}
	revisionOf := func(id int64) int64 {
		for _, t := range out.Tasks {
			if t.ID == id {
				return t.Revision
			}
		}
		return 0
	}

	carried := false
	for _, op := range live.Outbox {
		if known[op.ID] {
			continue
		}
		carried = true
		if serverID, ok := created[op.TaskID]; ok {
			op.TaskID, op.Local.ID, op.Base.ID = serverID, serverID, serverID
			if op.Revision == 0 {
				rev := revisionOf(serverID)
				op.Revision, op.Base.Revision, op.Local.Revision = rev, rev, rev
			}
		}
		for oldID, newID := range out.CategoryAliases {
			op.Body = rewriteCategories(op.Body, oldID, newID)
		}
		out.Outbox = append(out.Outbox, op)
		if op.Method == "POST" {
			if key := live.ReminderKeys[op.TaskID]; strings.HasPrefix(key, "local:") {
				if out.ReminderKeys == nil {
					out.ReminderKeys = map[int64]string{}
				}
				out.ReminderKeys[op.TaskID] = key
			}
		}
	}
	out.NextLocalID = min(out.NextLocalID, live.NextLocalID)

	knownCats := make(map[string]bool, len(snapshot.CategoryOutbox))
	for _, op := range snapshot.CategoryOutbox {
		knownCats[op.ID] = true
	}
	for _, op := range live.CategoryOutbox {
		if knownCats[op.ID] {
			continue
		}
		carried = true
		out.CategoryOutbox = append(out.CategoryOutbox, op)
	}
	out.NextCategoryID = min(out.NextCategoryID, live.NextCategoryID)
	return out, carried
}
