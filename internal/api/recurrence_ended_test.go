package api

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

// A recurring series whose end date has passed with nothing left to do is
// not a pending task, even though its stored status stays "pending": the
// pending list (used by the CLI and agents) leaves it out and both list and
// detail mark it recurrence_ended. Unbounded and still-running series stay.
func TestPendingListLeavesOutEndedRecurringSeries(t *testing.T) {
	router := setupE2ERouter(t)
	username := fmt.Sprintf("ended_%d", time.Now().UnixNano())
	if rec := doJSON(t, router, http.MethodPost, "/api/auth/register", "", map[string]any{
		"username": username, "email": username + "@example.com", "password": "secret123",
	}, nil); rec.Code != http.StatusCreated {
		t.Fatalf("register: %d %s", rec.Code, rec.Body.String())
	}
	login := decodeJSON[map[string]any](t, doJSON(t, router, http.MethodPost, "/api/auth/login", "", map[string]any{
		"username": username, "password": "secret123",
	}, nil))
	token, _ := login["token"].(string)

	create := func(body map[string]any) int64 {
		t.Helper()
		rec := doJSON(t, router, http.MethodPost, "/api/tasks", token, body, nil)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create %v: %d %s", body["title"], rec.Code, rec.Body.String())
		}
		return int64(decodeJSON[map[string]any](t, rec)["id"].(float64))
	}
	weekdays := map[string]any{"freq": "weekly", "interval": 1, "byday": []string{"MO", "TU", "WE", "TH", "FR"}}
	past := time.Now().UTC().AddDate(0, -5, 0)
	ended := create(map[string]any{
		"title": "已停更的日报", "start_time": past.Format(time.RFC3339),
		"recurrence_rule": weekdays, "recurrence_end_date": past.AddDate(0, 0, -1).Format(time.RFC3339),
	})
	running := create(map[string]any{
		"title": "仍在进行的周会", "start_time": time.Now().UTC().AddDate(0, 0, 1).Format(time.RFC3339),
		"recurrence_rule": weekdays, "recurrence_end_date": time.Now().UTC().AddDate(0, 2, 0).Format(time.RFC3339),
	})
	unbounded := create(map[string]any{
		"title": "无限重复", "start_time": past.Format(time.RFC3339),
		"recurrence_rule": map[string]any{"freq": "yearly", "interval": 1},
	})
	plain := create(map[string]any{"title": "普通任务"})

	list := func(path string) map[int64]map[string]any {
		t.Helper()
		rec := doJSON(t, router, http.MethodGet, path, token, nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
		}
		out := map[int64]map[string]any{}
		for _, item := range decodeJSON[[]map[string]any](t, rec) {
			out[int64(item["id"].(float64))] = item
		}
		return out
	}

	pending := list("/api/tasks?status=pending")
	if _, ok := pending[ended]; ok {
		t.Fatal("an ended recurring series must not be listed as pending")
	}
	for _, id := range []int64{running, unbounded, plain} {
		if item, ok := pending[id]; !ok || item["recurrence_ended"] == true {
			t.Fatalf("task %d must stay pending and not ended: %v", id, item)
		}
	}

	all := list("/api/tasks?status=pending&include_ended=true")
	if item, ok := all[ended]; !ok || item["recurrence_ended"] != true || item["status"] != "pending" {
		t.Fatalf("include_ended must return the series marked ended, got %v", item)
	}

	detail := decodeJSON[map[string]any](t, doJSON(t, router, http.MethodGet, fmt.Sprintf("/api/tasks/%d", ended), token, nil, nil))
	if detail["recurrence_ended"] != true {
		t.Fatalf("detail must mark the series ended: %v", detail)
	}
}
