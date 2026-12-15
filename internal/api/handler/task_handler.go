package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
	"todo-app/internal/api/middleware"
	"todo-app/internal/models"
	"todo-app/internal/repository"
	"todo-app/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
)

const taskSyncMaxWaitDuration = 25 * time.Second

type TaskHandler struct {
	taskService         *service.TaskService
	notifyService       *service.NotifyService
	mutationReceiptRepo *repository.TaskMutationReceiptRepository
}

func parseIfMatchRevision(c *gin.Context) (*int64, error) {
	value := strings.TrimSpace(c.GetHeader("If-Match"))
	if value == "" {
		return nil, nil
	}
	value = strings.Trim(value, "\"")
	revision, err := strconv.ParseInt(value, 10, 64)
	if err != nil || revision <= 0 {
		return nil, errors.New("invalid If-Match header")
	}
	return &revision, nil
}

func parseClientSubmittedAt(c *gin.Context) *time.Time {
	raw := strings.TrimSpace(c.GetHeader("X-Client-Submitted-At"))
	if raw == "" {
		return nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		parsed, err = time.Parse(time.RFC3339, raw)
		if err != nil {
			return nil
		}
	}
	normalized := parsed.UTC()
	return &normalized
}

func parseTaskActivityMeta(c *gin.Context) *service.TaskActivityMeta {
	meta := &service.TaskActivityMeta{
		SubmittedAt:  parseClientSubmittedAt(c),
		SubmitSource: strings.TrimSpace(c.GetHeader("X-Client-Submit-Source")),
	}
	if meta.SubmittedAt == nil && meta.SubmitSource == "" {
		return nil
	}
	return meta
}

func parseClientOpID(c *gin.Context) string {
	value := strings.TrimSpace(c.GetHeader("X-Client-Op-Id"))
	if value == "" {
		return ""
	}
	if len(value) > 128 {
		return value[:128]
	}
	return value
}

func parseOccurrenceStatuses(raw string) ([]models.TaskStatus, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return []models.TaskStatus{
			models.TaskStatusCompleted,
			models.TaskStatusCancelled,
			models.TaskStatusSkipped,
		}, nil
	}
	parts := strings.Split(trimmed, ",")
	seen := make(map[models.TaskStatus]struct{})
	statuses := make([]models.TaskStatus, 0, len(parts))
	for _, part := range parts {
		value := models.TaskStatus(strings.TrimSpace(part))
		switch value {
		case models.TaskStatusPending, models.TaskStatusCompleted, models.TaskStatusCancelled, models.TaskStatusSkipped:
		default:
			return nil, errors.New("invalid status filter")
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		statuses = append(statuses, value)
	}
	if len(statuses) == 0 {
		return nil, errors.New("status filter cannot be empty")
	}
	return statuses, nil
}

func respondTaskError(c *gin.Context, err error) {
	if errors.Is(err, service.ErrMutationPersistence) {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "could not persist task operation"})
		return
	}
	if errors.Is(err, service.ErrOperationMismatch) {
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	}
	var conflict *service.RevisionConflictError
	if errors.As(err, &conflict) {
		c.JSON(http.StatusConflict, gin.H{
			"error":  "revision conflict",
			"latest": conflict.Latest,
		})
		return
	}
	if strings.Contains(strings.ToLower(err.Error()), "task not found") {
		c.JSON(http.StatusNotFound, gin.H{"error": "task not found"})
		return
	}
	c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
}

func NewTaskHandler(
	taskService *service.TaskService,
	notifyService *service.NotifyService,
	mutationReceiptRepo *repository.TaskMutationReceiptRepository,
) *TaskHandler {
	return &TaskHandler{
		taskService:         taskService,
		notifyService:       notifyService,
		mutationReceiptRepo: mutationReceiptRepo,
	}
}

func mutationFingerprint(c *gin.Context, payload interface{}, fields map[string]bool) string {
	raw, _ := json.Marshal(struct {
		Payload interface{}
		Fields  map[string]bool
	}{payload, fields})
	sum := sha256.Sum256(append([]byte(c.Request.Method+"\n"+c.Request.URL.Path+"\n"), raw...))
	return hex.EncodeToString(sum[:])
}

func (h *TaskHandler) respondTaskWithReminders(c *gin.Context, status int, task *models.Task) {
	if task == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "task response is unavailable"})
		return
	}
	notifications, err := h.notifyService.GetTaskNotifications(task.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(status, models.TaskWithReminderResponse{
		Task:            *task,
		ReminderSummary: models.NotificationResponses(notifications),
	})
}

func (h *TaskHandler) Create(c *gin.Context) {
	userID := middleware.GetUserID(c)
	clientOpID := parseClientOpID(c)

	var req models.CreateTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	task, replayed, err := h.taskService.ExecuteMutation(userID, clientOpID, "create", 0, mutationFingerprint(c, req, nil), func(scoped *service.TaskService) (*models.Task, error) {
		return scoped.Create(userID, &req)
	})
	if err != nil {
		respondTaskError(c, err)
		return
	}
	status := http.StatusCreated
	if replayed {
		status = http.StatusOK
	}
	h.respondTaskWithReminders(c, status, task)
}

func (h *TaskHandler) Get(c *gin.Context) {
	userID := middleware.GetUserID(c)

	taskID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid task ID"})
		return
	}

	task, err := h.taskService.GetByID(userID, taskID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	one := []models.Task{*task}
	if err := h.taskService.MarkEndedRecurringSeries(userID, one, time.Now()); err != nil {
		log.Printf("Warning: failed to mark ended recurring series for user %d task %d: %v", userID, taskID, err)
	}

	c.JSON(http.StatusOK, one[0])
}

func (h *TaskHandler) List(c *gin.Context) {
	userID := middleware.GetUserID(c)

	filters := make(map[string]interface{})

	if status := c.Query("status"); status != "" {
		filters["status"] = status
	}

	if catID := c.Query("category_id"); catID != "" {
		if id, err := strconv.ParseInt(catID, 10, 64); err == nil {
			filters["category_id"] = id
		}
	}

	if start := c.Query("start"); start != "" {
		if t, err := time.Parse(time.RFC3339, start); err == nil {
			filters["start"] = t
		}
	}

	if end := c.Query("end"); end != "" {
		if t, err := time.Parse(time.RFC3339, end); err == nil {
			filters["end"] = t
		}
	}

	tasks, err := h.taskService.List(userID, filters)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if err := h.taskService.MarkEndedRecurringSeries(userID, tasks, time.Now()); err != nil {
		log.Printf("Warning: failed to mark ended recurring series for user %d: %v", userID, err)
	}
	// "Pending" means something is still to do: an ended series has nothing
	// left, so it is left out unless include_ended=true asks for it.
	if filters["status"] == string(models.TaskStatusPending) && c.Query("include_ended") != "true" {
		kept := tasks[:0]
		for _, task := range tasks {
			if !task.RecurrenceEnded {
				kept = append(kept, task)
			}
		}
		tasks = kept
	}

	c.JSON(http.StatusOK, tasks)
}

func (h *TaskHandler) ListOccurrences(c *gin.Context) {
	userID := middleware.GetUserID(c)

	statuses, err := parseOccurrenceStatuses(c.Query("status"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	limit := 200
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		parsed, parseErr := strconv.Atoi(raw)
		if parseErr != nil || parsed <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid limit"})
			return
		}
		if parsed > 500 {
			parsed = 500
		}
		limit = parsed
	}

	cursor := 0
	if raw := strings.TrimSpace(c.Query("cursor")); raw != "" {
		parsed, parseErr := strconv.Atoi(raw)
		if parseErr != nil || parsed < 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid cursor"})
			return
		}
		cursor = parsed
	}

	items, nextCursor, hasMore, err := h.taskService.ListOccurrences(userID, statuses, limit, cursor)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"items":       items,
		"next_cursor": nextCursor,
		"has_more":    hasMore,
	})
}

func (h *TaskHandler) ListNextOccurrences(c *gin.Context) {
	userID := middleware.GetUserID(c)

	from := time.Now().UTC()
	if raw := strings.TrimSpace(c.Query("from")); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid from date format"})
			return
		}
		from = parsed.UTC()
	}

	items, err := h.taskService.ListNextPendingOccurrences(userID, from)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, items)
}

func (h *TaskHandler) ListActivities(c *gin.Context) {
	userID := middleware.GetUserID(c)

	taskID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid task ID"})
		return
	}

	limit := 200
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		parsed, parseErr := strconv.Atoi(raw)
		if parseErr != nil || parsed <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid limit"})
			return
		}
		if parsed > 500 {
			parsed = 500
		}
		limit = parsed
	}

	activities, err := h.taskService.ListActivities(userID, taskID, limit)
	if err != nil {
		if strings.Contains(err.Error(), "task not found") {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, activities)
}

func resolveTaskSyncCursor(
	since time.Time,
	changed []models.Task,
	deleted []models.TaskDeleteLog,
	limit int,
	now time.Time,
) (time.Time, bool) {
	nextSince := since.UTC()
	if limit <= 0 {
		limit = 500
	}

	maxChanged := time.Time{}
	for _, task := range changed {
		if task.UpdatedAt.After(maxChanged) {
			maxChanged = task.UpdatedAt.UTC()
		}
	}
	maxDeleted := time.Time{}
	for _, item := range deleted {
		if item.DeletedAt.After(maxDeleted) {
			maxDeleted = item.DeletedAt.UTC()
		}
	}

	changedHasMore := len(changed) >= limit
	deletedHasMore := len(deleted) >= limit
	hasMore := changedHasMore || deletedHasMore
	if hasMore {
		var boundary time.Time
		if changedHasMore && !maxChanged.IsZero() {
			boundary = maxChanged
		}
		if deletedHasMore && !maxDeleted.IsZero() && (boundary.IsZero() || maxDeleted.Before(boundary)) {
			boundary = maxDeleted
		}
		if !boundary.IsZero() && boundary.After(nextSince) {
			nextSince = boundary
		}
		return nextSince, true
	}

	if maxChanged.After(nextSince) {
		nextSince = maxChanged
	}
	if maxDeleted.After(nextSince) {
		nextSince = maxDeleted
	}
	if now.After(nextSince) {
		nextSince = now.UTC()
	}
	return nextSince, false
}

func parseTaskSyncWaitDuration(raw string) (time.Duration, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0, nil
	}

	var waitDuration time.Duration
	if strings.ContainsAny(value, "hms") {
		parsed, err := time.ParseDuration(value)
		if err != nil {
			return 0, err
		}
		waitDuration = parsed
	} else {
		seconds, err := strconv.Atoi(value)
		if err != nil {
			return 0, err
		}
		waitDuration = time.Duration(seconds) * time.Second
	}
	if waitDuration <= 0 {
		return 0, nil
	}
	if waitDuration > taskSyncMaxWaitDuration {
		return taskSyncMaxWaitDuration, nil
	}
	return waitDuration, nil
}

func hasTaskSyncChanges(changed []models.Task, deleted []models.TaskDeleteLog) bool {
	return len(changed) > 0 || len(deleted) > 0
}

func (h *TaskHandler) Sync(c *gin.Context) {
	userID := middleware.GetUserID(c)

	since := time.Unix(0, 0).UTC()
	if raw := strings.TrimSpace(c.Query("since")); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid since date format"})
			return
		}
		since = parsed.UTC()
	}

	limit := 500
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid limit"})
			return
		}
		if parsed > 2000 {
			parsed = 2000
		}
		limit = parsed
	}

	waitDuration, err := parseTaskSyncWaitDuration(c.Query("wait"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid wait duration"})
		return
	}

	sequenceMode := c.Query("cursor") != ""
	cursor := int64(0)
	if sequenceMode {
		cursor, err = strconv.ParseInt(strings.TrimPrefix(c.Query("cursor"), "v1:"), 10, 64)
		if err != nil || cursor < 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid sync cursor"})
			return
		}
	}
	nextCursor := cursor
	sequenceHasMore := false
	queryChanges := func() ([]models.Task, []models.TaskDeleteLog, time.Time, error) {
		if sequenceMode {
			changed, deleted, next, more, err := h.taskService.ListChangesAfter(userID, cursor, limit)
			nextCursor, sequenceHasMore = next, more
			return changed, deleted, time.Now().UTC(), err
		}
		return h.taskService.ListChangedSinceSnapshot(userID, since, limit)
	}

	changed, deleted, cursorUpperBound, err := queryChanges()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	waited := false
	woke := false
	if waitDuration > 0 && !hasTaskSyncChanges(changed, deleted) {
		changes, unsubscribe := h.taskService.SubscribeTaskChanges(userID)
		defer unsubscribe()

		changed, deleted, cursorUpperBound, err = queryChanges()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		if !hasTaskSyncChanges(changed, deleted) {
			waited = true
			waitCtx, cancel := context.WithTimeout(c.Request.Context(), waitDuration)
			defer cancel()
			select {
			case <-changes:
				woke = true
			case <-waitCtx.Done():
				if c.Request.Context().Err() != nil {
					return
				}
			}

			changed, deleted, cursorUpperBound, err = queryChanges()
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
		}
	}

	nextSince, hasMore := resolveTaskSyncCursor(since, changed, deleted, limit, cursorUpperBound)
	serverAt := time.Now().UTC()
	if sequenceMode {
		hasMore = sequenceHasMore
	}

	c.JSON(http.StatusOK, gin.H{
		"next_cursor": "v1:" + strconv.FormatInt(nextCursor, 10),
		"tasks":       changed,
		"deleted":     deleted,
		"next_since":  nextSince.Format(time.RFC3339Nano),
		"has_more":    hasMore,
		"server_at":   serverAt.Format(time.RFC3339Nano),
		"waited":      waited,
		"woke":        woke,
	})
}

func (h *TaskHandler) Update(c *gin.Context) {
	userID := middleware.GetUserID(c)
	clientOpID := parseClientOpID(c)

	taskID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid task ID"})
		return
	}

	var req models.UpdateTaskRequest
	if err := c.ShouldBindBodyWith(&req, binding.JSON); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var raw map[string]json.RawMessage
	if err := c.ShouldBindBodyWith(&raw, binding.JSON); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}

	fieldMask := make(map[string]bool, len(raw))
	for field := range raw {
		fieldMask[field] = true
	}
	if fieldMask["start_time_local"] {
		fieldMask["start_time"] = true
	}
	if fieldMask["end_time_local"] {
		fieldMask["end_time"] = true
	}

	expectedRevision, err := parseIfMatchRevision(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	task, _, err := h.taskService.ExecuteMutation(userID, clientOpID, "update", taskID, mutationFingerprint(c, req, fieldMask), func(scoped *service.TaskService) (*models.Task, error) {
		return scoped.Update(userID, taskID, &req, fieldMask, expectedRevision, parseTaskActivityMeta(c))
	})
	if err != nil {
		respondTaskError(c, err)
		return
	}
	c.JSON(http.StatusOK, task)
}

func (h *TaskHandler) UpdateStatus(c *gin.Context) {
	userID := middleware.GetUserID(c)
	clientOpID := parseClientOpID(c)

	taskID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid task ID"})
		return
	}

	var req models.UpdateTaskStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	expectedRevision, err := parseIfMatchRevision(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	task, _, err := h.taskService.ExecuteMutation(userID, clientOpID, "status", taskID, mutationFingerprint(c, req, nil), func(scoped *service.TaskService) (*models.Task, error) {
		return scoped.UpdateStatus(userID, taskID, req.Status, req.InstanceID, req.OccurrenceDate, expectedRevision, parseTaskActivityMeta(c))
	})
	if err != nil {
		respondTaskError(c, err)
		return
	}
	c.JSON(http.StatusOK, task)
}

func (h *TaskHandler) UpdateSchedule(c *gin.Context) {
	userID := middleware.GetUserID(c)
	clientOpID := parseClientOpID(c)

	taskID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid task ID"})
		return
	}

	var req models.UpdateTaskScheduleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	expectedRevision, err := parseIfMatchRevision(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	task, _, err := h.taskService.ExecuteMutation(userID, clientOpID, "schedule", taskID, mutationFingerprint(c, req, nil), func(scoped *service.TaskService) (*models.Task, error) {
		return scoped.UpdateSchedule(userID, taskID, &req, expectedRevision, parseTaskActivityMeta(c))
	})
	if err != nil {
		respondTaskError(c, err)
		return
	}
	c.JSON(http.StatusOK, task)
}

func (h *TaskHandler) Delete(c *gin.Context) {
	userID := middleware.GetUserID(c)
	clientOpID := parseClientOpID(c)

	taskID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid task ID"})
		return
	}

	expectedRevision, err := parseIfMatchRevision(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	_, _, err = h.taskService.ExecuteMutation(userID, clientOpID, "delete", taskID, mutationFingerprint(c, nil, nil), func(scoped *service.TaskService) (*models.Task, error) {
		return nil, scoped.Delete(userID, taskID, expectedRevision)
	})
	if err != nil {
		respondTaskError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *TaskHandler) CreateNotification(c *gin.Context) {
	userID := middleware.GetUserID(c)
	clientOpID := parseClientOpID(c)

	taskID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid task ID"})
		return
	}

	// Verify task ownership
	_, err = h.taskService.GetByID(userID, taskID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "task not found"})
		return
	}

	var req models.CreateNotificationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	notification, replayed, err := h.notifyService.CreateNotification(userID, taskID, &req, clientOpID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	status := http.StatusCreated
	if replayed {
		status = http.StatusOK
	}
	c.JSON(status, notification.ToResponse())
}

func (h *TaskHandler) ListNotifications(c *gin.Context) {
	userID := middleware.GetUserID(c)

	taskID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid task ID"})
		return
	}

	// Verify task ownership
	_, err = h.taskService.GetByID(userID, taskID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "task not found"})
		return
	}

	notifications, err := h.notifyService.GetTaskNotifications(taskID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, models.NotificationResponses(notifications))
}

func (h *TaskHandler) UpdateNotification(c *gin.Context) {
	userID := middleware.GetUserID(c)
	taskID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid task ID"})
		return
	}
	notificationID, err := strconv.ParseInt(c.Param("notificationId"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid notification ID"})
		return
	}
	var req models.UpdateNotificationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	notification, err := h.notifyService.UpdateNotification(userID, taskID, notificationID, &req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, notification.ToResponse())
}

func (h *TaskHandler) DeleteNotification(c *gin.Context) {
	userID := middleware.GetUserID(c)
	taskID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid task ID"})
		return
	}
	notificationID, err := strconv.ParseInt(c.Param("notificationId"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid notification ID"})
		return
	}
	if err := h.notifyService.DeleteTaskNotification(userID, taskID, notificationID); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.Status(http.StatusNoContent)
}
