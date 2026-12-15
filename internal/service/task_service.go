package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"todo-app/internal/models"
	"todo-app/internal/repository"

	"gorm.io/gorm"
)

type TaskService struct {
	taskRepo         *repository.TaskRepository
	taskActivityRepo *repository.TaskActivityRepository
	catRepo          *repository.CategoryRepository
	userRepo         *repository.UserRepository
	notifyRepo       *repository.NotificationRepository
	caldavSvc        *CaldavService
	changeNotifier   *TaskChangeNotifier
}

type RevisionConflictError struct {
	Latest *models.Task
}

type TaskActivityMeta struct {
	SubmittedAt  *time.Time
	SubmitSource string
}

type recurringOccurrencePatch struct {
	status      *models.TaskStatus
	title       *string
	description *string
	completedAt *time.Time
	deletedAt   *time.Time
}

const taskActivityMergeWindow = 15 * time.Minute

var errRecurringOccurrenceBlockedByEarlierPending = errors.New("earlier recurring occurrence must be handled first")

func (e *RevisionConflictError) Error() string {
	return "revision conflict"
}

func checkRevision(expected *int64, task *models.Task) error {
	if expected == nil || task == nil {
		return nil
	}
	if task.Revision <= 0 {
		task.Revision = 1
	}
	if *expected == task.Revision {
		return nil
	}
	return &RevisionConflictError{Latest: task}
}

func statusTimestampTransition(
	currentStatus models.TaskStatus,
	currentCompletedAt *time.Time,
	currentDeletedAt *time.Time,
	nextStatus models.TaskStatus,
	now time.Time,
) (models.TaskStatus, *time.Time, *time.Time, bool) {
	if nextStatus == "" {
		return currentStatus, cloneTimePointer(currentCompletedAt), cloneTimePointer(currentDeletedAt), false
	}
	if currentStatus == nextStatus {
		return currentStatus, cloneTimePointer(currentCompletedAt), cloneTimePointer(currentDeletedAt), false
	}

	completedAt := cloneTimePointer(currentCompletedAt)
	deletedAt := cloneTimePointer(currentDeletedAt)
	switch nextStatus {
	case models.TaskStatusCompleted:
		next := now.UTC()
		completedAt = &next
		deletedAt = nil
	case models.TaskStatusCancelled:
		next := now.UTC()
		deletedAt = &next
		completedAt = nil
	case models.TaskStatusSkipped:
		completedAt = nil
		deletedAt = nil
	default:
		completedAt = nil
		deletedAt = nil
	}
	return nextStatus, completedAt, deletedAt, true
}

func NewTaskService(
	taskRepo *repository.TaskRepository,
	taskActivityRepo *repository.TaskActivityRepository,
	catRepo *repository.CategoryRepository,
	userRepo *repository.UserRepository,
	notifyRepo *repository.NotificationRepository,
) *TaskService {
	return &TaskService{
		taskRepo:         taskRepo,
		taskActivityRepo: taskActivityRepo,
		catRepo:          catRepo,
		userRepo:         userRepo,
		notifyRepo:       notifyRepo,
		changeNotifier:   NewTaskChangeNotifier(),
	}
}

func (s *TaskService) withTaskTransaction(userID int64, fn func(*TaskService) error) error {
	return s.taskRepo.WithTransaction(func(tx *gorm.DB) error {
		if err := repository.LockTaskUser(tx, userID); err != nil {
			return err
		}
		scoped := *s
		scoped.taskRepo = repository.NewTaskRepository(tx)
		scoped.catRepo = repository.NewCategoryRepository(tx)
		scoped.userRepo = repository.NewUserRepository(tx)
		scoped.notifyRepo = repository.NewNotificationRepository(tx)
		if s.taskActivityRepo != nil {
			scoped.taskActivityRepo = repository.NewTaskActivityRepository(tx)
		}
		return fn(&scoped)
	})
}

func (s *TaskService) SetCaldavService(caldavSvc *CaldavService) {
	s.caldavSvc = caldavSvc
}

func (s *TaskService) notifyTaskChanged(userID int64) {
	if s.changeNotifier != nil {
		s.changeNotifier.Notify(userID)
	}
}

func (s *TaskService) touchTaskForSync(task *models.Task) error {
	if task == nil || task.ID <= 0 {
		return nil
	}
	if task.Revision <= 0 {
		task.Revision = 1
	}
	task.Revision += 1
	return s.saveTaskRevision(task)
}

func (s *TaskService) saveTaskRevision(task *models.Task) error {
	err := s.taskRepo.UpdateIfRevision(task, task.Revision-1)
	if errors.Is(err, repository.ErrTaskRevisionConflict) {
		latest, getErr := s.taskRepo.GetByIDAndUser(task.ID, task.UserID)
		if getErr != nil {
			return getErr
		}
		return &RevisionConflictError{Latest: latest}
	}
	return err
}

func (s *TaskService) ListChangesAfter(userID, cursor int64, limit int) ([]models.Task, []models.TaskDeleteLog, int64, bool, error) {
	return s.taskRepo.ListChangesAfter(userID, cursor, limit)
}

func (s *TaskService) ListChangedSinceSnapshot(userID int64, since time.Time, limit int) ([]models.Task, []models.TaskDeleteLog, time.Time, error) {
	return s.taskRepo.ListChangedSinceSnapshot(userID, since, limit)
}

func normalizeTaskReminderPolicy(
	policy models.TaskReminderPolicy,
	minutes *int,
	startTime *time.Time,
) (models.TaskReminderPolicy, *int, error) {
	if policy == "" {
		policy = models.TaskReminderInherit
	}
	switch policy {
	case models.TaskReminderInherit, models.TaskReminderNone:
		if minutes != nil {
			return "", nil, errors.New("reminder_minutes_before requires reminder_policy offset")
		}
		return policy, nil, nil
	case models.TaskReminderOffset:
		if startTime == nil {
			return "", nil, errors.New("start_time is required for reminder_policy offset")
		}
		if minutes == nil {
			return "", nil, errors.New("reminder_minutes_before is required for reminder_policy offset")
		}
		if *minutes < 0 || *minutes > 10080 {
			return "", nil, errors.New("reminder_minutes_before must be between 0 and 10080")
		}
		value := *minutes
		return policy, &value, nil
	default:
		return "", nil, errors.New("invalid reminder_policy")
	}
}

func (s *TaskService) Create(userID int64, req *models.CreateTaskRequest) (*models.Task, error) {
	var task *models.Task
	err := s.withTaskTransaction(userID, func(scoped *TaskService) error {
		var err error
		task, err = scoped.createInTransaction(userID, req)
		if err != nil {
			return err
		}
		return scoped.syncTaskReminder(userID, task)
	})
	if err != nil {
		return nil, err
	}
	s.notifyTaskChanged(userID)
	return task, nil
}

func (s *TaskService) createInTransaction(userID int64, req *models.CreateTaskRequest) (*models.Task, error) {
	if err := normalizeTaskTimes(req.ClientTimezone, req.StartTimeLocal, req.EndTimeLocal, &req.StartTime, &req.EndTime); err != nil {
		return nil, err
	}
	normalizedRule, err := normalizeAndValidateRecurrenceRule(req.RecurrenceRule, req.StartTime, req.DueDate)
	if err != nil {
		return nil, err
	}
	if err := validateTaskTimeRange(req.StartTime, req.EndTime); err != nil {
		return nil, err
	}
	reminderPolicy, reminderMinutes, err := normalizeTaskReminderPolicy(
		req.ReminderPolicy,
		req.ReminderMinutesBefore,
		req.StartTime,
	)
	if err != nil {
		return nil, err
	}

	// Validate categories
	if len(req.CategoryIDs) > 0 {
		for _, catID := range req.CategoryIDs {
			_, err := s.catRepo.GetByIDAndUser(catID, userID)
			if err != nil {
				return nil, fmt.Errorf("invalid category ID %d", catID)
			}
		}
	}

	task := &models.Task{
		UserID:                userID,
		Title:                 req.Title,
		Description:           req.Description,
		Priority:              req.Priority,
		StartTime:             req.StartTime,
		EndTime:               req.EndTime,
		DueDate:               req.DueDate,
		AllDay:                req.AllDay,
		ReminderPolicy:        reminderPolicy,
		ReminderMinutesBefore: reminderMinutes,
		Revision:              1,
		RecurrenceRule:        normalizedRule,
		RecurrenceEndDate:     req.RecurrenceEndDate,
	}

	if err := s.taskRepo.Create(task); err != nil {
		return nil, err
	}

	// Set categories in transaction
	if len(req.CategoryIDs) > 0 {
		if err := s.taskRepo.UpdateCategories(task.ID, req.CategoryIDs); err != nil {
			return nil, err
		}
	}

	// Reload with categories
	savedTask, err := s.taskRepo.GetByID(task.ID)
	if err != nil {
		return nil, err
	}

	return savedTask, nil
}

func (s *TaskService) GetByID(userID, taskID int64) (*models.Task, error) {
	task, err := s.taskRepo.GetByIDAndUser(taskID, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("task not found")
		}
		return nil, err
	}
	return task, nil
}

func (s *TaskService) List(userID int64, filters map[string]interface{}) ([]models.Task, error) {
	return s.taskRepo.List(userID, filters)
}

// MarkEndedRecurringSeries sets RecurrenceEnded on pending recurring series
// that can produce nothing more: a bounded rule (end date or count) with no
// unfinished occurrence left. Unbounded series never end, so a far-off next
// occurrence can never be mistaken for an ended series. The series' stored
// status stays as it is.
func (s *TaskService) MarkEndedRecurringSeries(userID int64, tasks []models.Task, now time.Time) error {
	candidates := false
	for i := range tasks {
		if isBoundedPendingSeries(&tasks[i]) {
			candidates = true
			break
		}
	}
	if !candidates {
		return nil
	}
	next, err := s.ListNextPendingOccurrences(userID, now)
	if err != nil {
		return err
	}
	live := make(map[int64]bool, len(next))
	for _, item := range next {
		live[item.TaskID] = true
	}
	for i := range tasks {
		tasks[i].RecurrenceEnded = isBoundedPendingSeries(&tasks[i]) && !live[tasks[i].ID]
	}
	return nil
}

func isBoundedPendingSeries(task *models.Task) bool {
	if task == nil || task.RecurrenceRule == nil || task.Status != models.TaskStatusPending {
		return false
	}
	return task.RecurrenceEndDate != nil || task.RecurrenceRule.Count > 0
}

func (s *TaskService) ListOccurrences(
	userID int64,
	statuses []models.TaskStatus,
	limit,
	cursor int,
) ([]models.TaskInstance, int, bool, error) {
	rows, hasMore, err := s.taskRepo.ListTaskOccurrencesByStatus(userID, statuses, limit, cursor)
	if err != nil {
		return nil, cursor, false, err
	}
	if len(rows) == 0 {
		return []models.TaskInstance{}, cursor, false, nil
	}

	taskIDSet := make(map[int64]struct{}, len(rows))
	for _, row := range rows {
		if row.TaskID > 0 {
			taskIDSet[row.TaskID] = struct{}{}
		}
	}
	taskIDs := make([]int64, 0, len(taskIDSet))
	for taskID := range taskIDSet {
		taskIDs = append(taskIDs, taskID)
	}
	tasks, err := s.taskRepo.GetTasksByIDsAndUser(userID, taskIDs)
	if err != nil {
		return nil, cursor, false, err
	}
	taskByID := make(map[int64]*models.Task, len(tasks))
	for i := range tasks {
		taskByID[tasks[i].ID] = &tasks[i]
	}

	tz := s.resolveUserTimezone(userID)
	instances := make([]models.TaskInstance, 0, len(rows))
	for _, row := range rows {
		task := taskByID[row.TaskID]
		if task == nil || task.RecurrenceRule == nil {
			continue
		}
		instance := taskInstanceFromOccurrenceRow(task, &row, tz)
		instances = append(instances, instance)
	}

	nextCursor := cursor + len(rows)
	return instances, nextCursor, hasMore, nil
}

func (s *TaskService) ListNextPendingOccurrences(userID int64, from time.Time) ([]models.TaskInstance, error) {
	recurringTasks, err := s.taskRepo.ListRecurringTasks(userID)
	if err != nil {
		return nil, err
	}
	if len(recurringTasks) == 0 {
		return []models.TaskInstance{}, nil
	}

	taskIDs := make([]int64, 0, len(recurringTasks))
	for _, task := range recurringTasks {
		if task.ID > 0 {
			taskIDs = append(taskIDs, task.ID)
		}
	}

	tz := s.resolveUserTimezone(userID)
	loc := loadLocationOrUTC(tz)

	// Compute "start of today" in the user's local timezone so that today's
	// occurrences are included even when the user's UTC offset shifts midnight
	// to a different UTC date (e.g. UTC+8: local 00:00 = UTC-1 16:00 yesterday).
	fromRef := from
	if fromRef.IsZero() {
		fromRef = time.Now()
	}
	fromLocal := fromRef.In(loc)
	fromDate := time.Date(fromLocal.Year(), fromLocal.Month(), fromLocal.Day(), 0, 0, 0, 0, loc).UTC()
	searchStart := fromDate.AddDate(-3, 0, 0)
	horizon := fromDate.AddDate(3, 0, 0)
	fromCutoff := fromRef.UTC()
	latestOccurrenceDates, err := s.taskRepo.ListLatestTaskOccurrenceDates(userID, taskIDs)
	if err != nil {
		return nil, err
	}
	horizonByTask := make(map[int64]time.Time, len(recurringTasks))
	extendedHorizon := horizon
	for i := range recurringTasks {
		task := &recurringTasks[i]
		taskHorizon := horizon
		if latestDate, ok := latestOccurrenceDates[task.ID]; ok {
			taskHorizon = extendRecurringSearchHorizon(horizon, latestDate, task.RecurrenceRule)
		}
		horizonByTask[task.ID] = taskHorizon
		if taskHorizon.After(extendedHorizon) {
			extendedHorizon = taskHorizon
		}
	}

	rows, err := s.taskRepo.ListTaskOccurrencesForTasksInRange(userID, taskIDs, searchStart, extendedHorizon)
	if err != nil {
		return nil, err
	}

	occurrenceByTaskDate := make(map[string]*models.TaskOccurrence, len(rows))
	for i := range rows {
		row := &rows[i]
		key := fmt.Sprintf("%d|%s", row.TaskID, row.OccurrenceDate.UTC().Format("2006-01-02"))
		occurrenceByTaskDate[key] = row
	}
	instances := make([]models.TaskInstance, 0, len(recurringTasks))
	for i := range recurringTasks {
		task := &recurringTasks[i]
		if task.RecurrenceRule == nil {
			continue
		}
		taskHorizon := horizonByTask[task.ID]
		if taskHorizon.IsZero() {
			taskHorizon = horizon
		}
		occurrences := buildTaskOccurrenceStarts(task, searchStart, taskHorizon, tz)
		var earliestPending *models.TaskInstance
		var firstAfterFromPending *models.TaskInstance
		for _, occurrenceStart := range occurrences {
			localOcc := occurrenceStart.In(loc)
			// Encode local calendar date as UTC 00:00 (occurrenceDate convention).
			dateOnly := time.Date(localOcc.Year(), localOcc.Month(), localOcc.Day(), 0, 0, 0, 0, time.UTC)
			key := fmt.Sprintf("%d|%s", task.ID, dateOnly.Format("2006-01-02"))
			override := occurrenceByTaskDate[key]
			status := task.Status
			if override != nil && override.Status != "" {
				status = override.Status
			}
			if status != models.TaskStatusPending {
				continue
			}

			instance := models.TaskInstance{
				InstanceID:            buildOccurrenceInstanceID(task.ID, dateOnly),
				TaskID:                task.ID,
				ReminderPolicy:        task.ReminderPolicy,
				ReminderMinutesBefore: cloneIntPointer(task.ReminderMinutesBefore),
				Title:                 task.Title,
				Description:           "",
				Status:                status,
				Priority:              task.Priority,
				StartTime:             occurrenceStart.UTC(),
				AllDay:                task.AllDay,
				IsRecurring:           true,
				OriginalDate:          dateOnly,
				Categories:            task.Categories,
			}
			if task.EndTime != nil && task.StartTime != nil {
				duration := task.EndTime.Sub(*task.StartTime)
				if duration > 0 {
					end := occurrenceStart.UTC().Add(duration)
					instance.EndTime = &end
				}
			}
			if override != nil {
				if override.InstanceID != "" {
					instance.InstanceID = override.InstanceID
				}
				if strings.TrimSpace(override.Title) != "" {
					instance.Title = override.Title
				}
				if override.Description != "" {
					instance.Description = override.Description
				}
				applyScheduleOverride := true
				if override.StartTime != nil && !override.ScheduleOverride {
					overrideLocalDate := override.StartTime.In(loc).Format("2006-01-02")
					occurrenceLocalDate := dateOnly.Format("2006-01-02")
					if overrideLocalDate != occurrenceLocalDate {
						applyScheduleOverride = false
					}
				}
				if applyScheduleOverride {
					if override.ScheduleOverride {
						instance.EndTime = cloneTimePointer(override.EndTime)
					}
					if override.StartTime != nil {
						instance.StartTime = override.StartTime.UTC()
					}
					if override.EndTime != nil {
						end := override.EndTime.UTC()
						instance.EndTime = &end
					}
					instance.AllDay = override.AllDay
				}
			}

			if !instance.StartTime.After(fromCutoff) {
				if earliestPending == nil || instance.StartTime.Before(earliestPending.StartTime) {
					candidate := instance
					earliestPending = &candidate
				}
				continue
			}
			if instance.Status == models.TaskStatusPending && (firstAfterFromPending == nil || instance.StartTime.Before(firstAfterFromPending.StartTime)) {
				candidate := instance
				firstAfterFromPending = &candidate
			}
		}

		// Moved instances can originate before the search window or beyond its
		// horizon. Their persisted identity is independent of the new date.
		for _, row := range rows {
			if row.TaskID != task.ID || !row.ScheduleOverride || !validOccurrenceDate(task, row.OccurrenceDate, tz) {
				continue
			}
			instance := taskInstanceFromOccurrenceRow(task, &row, tz)
			if instance.Status != models.TaskStatusPending {
				continue
			}
			if !instance.StartTime.After(fromCutoff) {
				if earliestPending == nil || instance.StartTime.Before(earliestPending.StartTime) {
					earliestPending = &instance
				}
			} else if firstAfterFromPending == nil || instance.StartTime.Before(firstAfterFromPending.StartTime) {
				firstAfterFromPending = &instance
			}
		}
		if earliestPending != nil && earliestPending.Status == models.TaskStatusPending {
			instances = append(instances, *earliestPending)
			continue
		}
		if firstAfterFromPending != nil {
			instances = append(instances, *firstAfterFromPending)
		}
	}

	sort.Slice(instances, func(i, j int) bool {
		if !instances[i].StartTime.Equal(instances[j].StartTime) {
			return instances[i].StartTime.Before(instances[j].StartTime)
		}
		if instances[i].TaskID != instances[j].TaskID {
			return instances[i].TaskID < instances[j].TaskID
		}
		return instances[i].InstanceID < instances[j].InstanceID
	})

	return instances, nil
}

func (s *TaskService) ListActivities(userID, taskID int64, limit int) ([]models.TaskActivity, error) {
	if _, err := s.taskRepo.GetByIDAndUser(taskID, userID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("task not found")
		}
		return nil, err
	}
	if s.taskActivityRepo == nil {
		return []models.TaskActivity{}, nil
	}
	return s.taskActivityRepo.ListByTask(userID, taskID, limit)
}

func (s *TaskService) Update(
	userID, taskID int64,
	req *models.UpdateTaskRequest,
	fieldMask map[string]bool,
	expectedRevision *int64,
	activityMeta *TaskActivityMeta,
) (*models.Task, error) {
	var task *models.Task
	err := s.withTaskTransaction(userID, func(scoped *TaskService) error {
		var err error
		task, err = scoped.updateInTransaction(userID, taskID, req, fieldMask, expectedRevision, activityMeta)
		if err != nil {
			return err
		}
		return scoped.syncTaskReminder(userID, task)
	})
	if err != nil {
		return nil, err
	}
	s.notifyTaskChanged(userID)
	return task, nil
}

func (s *TaskService) updateInTransaction(
	userID, taskID int64,
	req *models.UpdateTaskRequest,
	fieldMask map[string]bool,
	expectedRevision *int64,
	activityMeta *TaskActivityMeta,
) (*models.Task, error) {
	if err := normalizeTaskTimes(req.ClientTimezone, req.StartTimeLocal, req.EndTimeLocal, &req.StartTime, &req.EndTime); err != nil {
		return nil, err
	}

	task, err := s.taskRepo.GetByIDAndUser(taskID, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("task not found")
		}
		return nil, err
	}
	wasRecurring := task.RecurrenceRule != nil
	if err := checkRevision(expectedRevision, task); err != nil {
		return nil, err
	}
	updateTZ := s.resolveUserTimezone(userID)
	updateLoc := loadLocationOrUTC(updateTZ)
	occurrenceDateValue, hasOccurrenceContext, err := parseOccurrenceDate(req.InstanceID, req.OccurrenceDate)
	if err != nil {
		return nil, err
	}
	beforeSnapshot := snapshotTaskForActivity(task)
	baseChanged := false
	categoriesChanged := false
	var completedAnchorDate time.Time
	hasCompletedAnchor := false
	var completedAnchorTimestamp *time.Time
	var occurrenceStatusValue *models.TaskStatus
	var occurrenceDescriptionValue *string
	var occurrenceTitleValue *string

	// Update fields
	if fieldMask["title"] {
		trimmedTitle := strings.TrimSpace(req.Title)
		if trimmedTitle == "" && !(task.RecurrenceRule != nil && hasOccurrenceContext) {
			return nil, errors.New("title cannot be empty")
		}
		if task.RecurrenceRule != nil && hasOccurrenceContext {
			occurrenceTitleValue = &trimmedTitle
		} else if task.Title != trimmedTitle {
			task.Title = trimmedTitle
			baseChanged = true
		}
	}
	if fieldMask["description"] {
		if task.RecurrenceRule != nil && hasOccurrenceContext {
			next := req.Description
			occurrenceDescriptionValue = &next
		} else {
			if task.Description != req.Description {
				task.Description = req.Description
				baseChanged = true
			}
		}
	}
	if fieldMask["priority"] && req.Priority != nil {
		if task.Priority != *req.Priority {
			task.Priority = *req.Priority
			baseChanged = true
		}
	}
	if fieldMask["status"] {
		if req.Status == "" {
			return nil, errors.New("status cannot be empty")
		}
		if task.RecurrenceRule != nil && hasOccurrenceContext {
			next := req.Status
			occurrenceStatusValue = &next
		} else {
			nextStatus, nextCompletedAt, nextDeletedAt, changed := statusTimestampTransition(
				task.Status,
				task.CompletedAt,
				task.DeletedAt,
				req.Status,
				time.Now().UTC(),
			)
			if changed {
				task.Status = nextStatus
				task.CompletedAt = nextCompletedAt
				task.DeletedAt = nextDeletedAt
				baseChanged = true
			}
		}
	}
	if fieldMask["start_time"] {
		task.StartTime = req.StartTime
		baseChanged = true
	}
	if fieldMask["end_time"] {
		task.EndTime = req.EndTime
		baseChanged = true
	}
	if fieldMask["due_date"] {
		task.DueDate = req.DueDate
		baseChanged = true
	}
	if fieldMask["all_day"] && req.AllDay != nil {
		if task.AllDay != *req.AllDay {
			task.AllDay = *req.AllDay
			baseChanged = true
		}
	}
	if fieldMask["reminder_policy"] || fieldMask["reminder_minutes_before"] {
		candidatePolicy := task.ReminderPolicy
		candidateMinutes := task.ReminderMinutesBefore
		if fieldMask["reminder_policy"] {
			if req.ReminderPolicy == nil {
				return nil, errors.New("reminder_policy cannot be null")
			}
			candidatePolicy = *req.ReminderPolicy
			if candidatePolicy != models.TaskReminderOffset && !fieldMask["reminder_minutes_before"] {
				candidateMinutes = nil
			}
		}
		if fieldMask["reminder_minutes_before"] {
			candidateMinutes = req.ReminderMinutesBefore
		}
		normalizedPolicy, normalizedMinutes, err := normalizeTaskReminderPolicy(
			candidatePolicy,
			candidateMinutes,
			task.StartTime,
		)
		if err != nil {
			return nil, err
		}
		minutesChanged := (task.ReminderMinutesBefore == nil) != (normalizedMinutes == nil)
		if task.ReminderMinutesBefore != nil && normalizedMinutes != nil && *task.ReminderMinutesBefore != *normalizedMinutes {
			minutesChanged = true
		}
		if task.ReminderPolicy != normalizedPolicy || minutesChanged {
			task.ReminderPolicy = normalizedPolicy
			task.ReminderMinutesBefore = normalizedMinutes
			baseChanged = true
		}
	}
	if fieldMask["recurrence_rule"] {
		normalizedRule, err := normalizeAndValidateRecurrenceRule(req.RecurrenceRule, task.StartTime, task.DueDate)
		if err != nil {
			return nil, err
		}
		task.RecurrenceRule = normalizedRule
		baseChanged = true
		// Recurring task base should stay pending; keep the original completion on anchor occurrence only.
		if task.RecurrenceRule != nil && task.Status == models.TaskStatusCompleted {
			completedAnchorTimestamp = cloneTimePointer(task.CompletedAt)
			task.Status = models.TaskStatusPending
			task.CompletedAt = nil
			task.DeletedAt = nil
			baseChanged = true
			if anchor, ok := resolveTaskOccurrenceAnchorDate(task); ok {
				localAnchor := anchor.In(updateLoc)
				// Encode local calendar date as UTC 00:00 (occurrenceDate convention).
				completedAnchorDate = time.Date(localAnchor.Year(), localAnchor.Month(), localAnchor.Day(), 0, 0, 0, 0, time.UTC)
				hasCompletedAnchor = true
			}
		}
	}
	if fieldMask["recurrence_end_date"] {
		task.RecurrenceEndDate = req.RecurrenceEndDate
		baseChanged = true
	}
	if baseChanged {
		if err := validateTaskTimeRange(task.StartTime, task.EndTime); err != nil {
			return nil, err
		}
	}

	if baseChanged {
		if task.Revision <= 0 {
			task.Revision = 1
		}
		task.Revision += 1

		if err := s.saveTaskRevision(task); err != nil {
			return nil, err
		}
	}
	if hasCompletedAnchor {
		completedStatus := models.TaskStatusCompleted
		if err := s.upsertRecurringOccurrence(task, completedAnchorDate, recurringOccurrencePatch{
			status:      &completedStatus,
			completedAt: completedAnchorTimestamp,
		}); err != nil {
			return nil, err
		}
	}
	recurrenceJustEnabled := !wasRecurring && task.RecurrenceRule != nil
	if recurrenceJustEnabled && !hasOccurrenceContext {
		description := task.Description
		if strings.TrimSpace(description) != "" {
			if anchor, ok := resolveTaskOccurrenceAnchorDate(task); ok {
				localAnchor := anchor.In(updateLoc)
				// Encode local calendar date as UTC 00:00 (occurrenceDate convention).
				anchorDate := time.Date(localAnchor.Year(), localAnchor.Month(), localAnchor.Day(), 0, 0, 0, 0, time.UTC)
				if err := s.upsertRecurringOccurrence(task, anchorDate, recurringOccurrencePatch{
					description: &description,
				}); err != nil {
					return nil, err
				}
			}
		}
	}
	occurrencePatchNeeded := task.RecurrenceRule != nil && hasOccurrenceContext &&
		(occurrenceTitleValue != nil || occurrenceStatusValue != nil || occurrenceDescriptionValue != nil)
	if occurrencePatchNeeded {
		if occurrenceStatusValue != nil && s.shouldEnforceRecurringOccurrenceOrder(userID, task, occurrenceDateValue, *occurrenceStatusValue) {
			if err := s.ensureRecurringOccurrenceIsNextPending(userID, task, occurrenceDateValue); err != nil {
				return nil, err
			}
		}
		if err := s.upsertRecurringOccurrence(task, occurrenceDateValue, recurringOccurrencePatch{
			status:      occurrenceStatusValue,
			title:       occurrenceTitleValue,
			description: occurrenceDescriptionValue,
		}); err != nil {
			return nil, err
		}
		if !baseChanged {
			if err := s.touchTaskForSync(task); err != nil {
				return nil, err
			}
		}
	}

	// Update categories
	if fieldMask["category_ids"] {
		// Validate categories
		for _, catID := range req.CategoryIDs {
			_, err := s.catRepo.GetByIDAndUser(catID, userID)
			if err != nil {
				return nil, fmt.Errorf("invalid category ID %d", catID)
			}
		}
		if err := s.taskRepo.UpdateCategories(task.ID, req.CategoryIDs); err != nil {
			return nil, err
		}
		categoriesChanged = true
		if !baseChanged {
			if err := s.touchTaskForSync(task); err != nil {
				return nil, err
			}
		}
	}

	updatedTask := task
	if baseChanged || categoriesChanged {
		updatedTask, err = s.taskRepo.GetByID(task.ID)
		if err != nil {
			return nil, err
		}
		afterSnapshot := snapshotTaskForActivity(updatedTask)
		if err := s.recordTaskActivity(userID, updatedTask.ID, beforeSnapshot, afterSnapshot, activityMeta); err != nil {
			log.Printf("Warning: failed to record task activity after task update for user %d task %d: %v", userID, updatedTask.ID, err)
		}
	}
	return updatedTask, nil
}

func (s *TaskService) UpdateStatus(
	userID, taskID int64,
	status models.TaskStatus,
	instanceID, occurrenceDate string,
	expectedRevision *int64,
	activityMeta *TaskActivityMeta,
) (*models.Task, error) {
	var task *models.Task
	err := s.withTaskTransaction(userID, func(scoped *TaskService) error {
		var err error
		task, err = scoped.updateStatusInTransaction(userID, taskID, status, instanceID, occurrenceDate, expectedRevision, activityMeta)
		if err != nil {
			return err
		}
		return scoped.syncTaskReminder(userID, task)
	})
	if err != nil {
		return nil, err
	}
	s.notifyTaskChanged(userID)
	return task, nil
}

func (s *TaskService) updateStatusInTransaction(
	userID, taskID int64,
	status models.TaskStatus,
	instanceID, occurrenceDate string,
	expectedRevision *int64,
	activityMeta *TaskActivityMeta,
) (*models.Task, error) {
	task, err := s.taskRepo.GetByIDAndUser(taskID, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("task not found")
		}
		return nil, err
	}
	if err := checkRevision(expectedRevision, task); err != nil {
		return nil, err
	}
	beforeSnapshot := snapshotTaskForActivity(task)

	if task.RecurrenceRule != nil {
		date, found, err := parseOccurrenceDate(instanceID, occurrenceDate)
		if err != nil {
			return nil, err
		}
		if found {
			if s.shouldEnforceRecurringOccurrenceOrder(userID, task, date, status) {
				if err := s.ensureRecurringOccurrenceIsNextPending(userID, task, date); err != nil {
					return nil, err
				}
			}
			if err := s.upsertRecurringOccurrence(task, date, recurringOccurrencePatch{
				status: &status,
			}); err != nil {
				return nil, err
			}
			if err := s.touchTaskForSync(task); err != nil {
				return nil, err
			}
			return task, nil
		}
	}

	nextStatus, nextCompletedAt, nextDeletedAt, changed := statusTimestampTransition(
		task.Status,
		task.CompletedAt,
		task.DeletedAt,
		status,
		time.Now().UTC(),
	)
	if changed {
		task.Status = nextStatus
		task.CompletedAt = nextCompletedAt
		task.DeletedAt = nextDeletedAt
		if task.Revision <= 0 {
			task.Revision = 1
		}
		task.Revision += 1
		if err := s.saveTaskRevision(task); err != nil {
			return nil, err
		}
	}
	updatedTask, err := s.taskRepo.GetByID(task.ID)
	if err != nil {
		return nil, err
	}
	afterSnapshot := snapshotTaskForActivity(updatedTask)
	if err := s.recordTaskActivity(userID, updatedTask.ID, beforeSnapshot, afterSnapshot, activityMeta); err != nil {
		log.Printf("Warning: failed to record task activity after task status update for user %d task %d: %v", userID, updatedTask.ID, err)
	}
	return updatedTask, nil
}

func (s *TaskService) shouldEnforceRecurringOccurrenceOrder(userID int64, task *models.Task, occurrenceDate time.Time, status models.TaskStatus) bool {
	switch status {
	case models.TaskStatusCompleted, models.TaskStatusCancelled, models.TaskStatusSkipped:
	default:
		return false
	}
	if task == nil || task.RecurrenceRule == nil {
		return false
	}
	existing, err := s.taskRepo.GetTaskOccurrence(userID, task.ID, occurrenceDate)
	if err == nil && existing != nil && existing.Status != models.TaskStatusPending {
		return false
	}
	return true
}

func (s *TaskService) ensureRecurringOccurrenceIsNextPending(userID int64, task *models.Task, occurrenceDate time.Time) error {
	if task == nil || task.RecurrenceRule == nil {
		return nil
	}
	baseStart, _ := deriveOccurrenceRangeFromTask(task, occurrenceDate, s.resolveUserTimezone(userID))
	from := occurrenceDate.UTC()
	if baseStart != nil {
		from = baseStart.UTC()
	}
	nextPending, err := s.ListNextPendingOccurrences(userID, from)
	if err != nil {
		return err
	}
	requestedDate := occurrenceDate.UTC().Truncate(24 * time.Hour)
	for _, item := range nextPending {
		if item.TaskID != task.ID {
			continue
		}
		if item.OriginalDate.UTC().Truncate(24 * time.Hour).Equal(requestedDate) {
			return nil
		}
		return fmt.Errorf(
			"%w: next pending occurrence is %s",
			errRecurringOccurrenceBlockedByEarlierPending,
			item.OriginalDate.UTC().Format("2006-01-02"),
		)
	}
	return fmt.Errorf("%w: no pending occurrence found", errRecurringOccurrenceBlockedByEarlierPending)
}

func requiresRecurringOccurrenceContext(task *models.Task, status models.TaskStatus, hasOccurrenceContext bool) bool {
	return false
}

func (s *TaskService) UpdateSchedule(
	userID, taskID int64,
	req *models.UpdateTaskScheduleRequest,
	expectedRevision *int64,
	activityMeta *TaskActivityMeta,
) (*models.Task, error) {
	var task *models.Task
	err := s.withTaskTransaction(userID, func(scoped *TaskService) error {
		var err error
		task, err = scoped.updateScheduleInTransaction(userID, taskID, req, expectedRevision, activityMeta)
		if err != nil {
			return err
		}
		return scoped.syncTaskReminder(userID, task)
	})
	if err != nil {
		return nil, err
	}
	s.notifyTaskChanged(userID)
	return task, nil
}

func (s *TaskService) updateScheduleInTransaction(
	userID, taskID int64,
	req *models.UpdateTaskScheduleRequest,
	expectedRevision *int64,
	activityMeta *TaskActivityMeta,
) (*models.Task, error) {
	task, err := s.taskRepo.GetByIDAndUser(taskID, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("task not found")
		}
		return nil, err
	}
	if err := checkRevision(expectedRevision, task); err != nil {
		return nil, err
	}
	beforeSnapshot := snapshotTaskForActivity(task)

	task.StartTime = req.StartTime
	task.EndTime = req.EndTime
	task.AllDay = req.AllDay
	if err := validateTaskTimeRange(task.StartTime, task.EndTime); err != nil {
		return nil, err
	}
	if task.Revision <= 0 {
		task.Revision = 1
	}
	task.Revision += 1

	if err := s.saveTaskRevision(task); err != nil {
		return nil, err
	}
	updatedTask, err := s.taskRepo.GetByID(task.ID)
	if err != nil {
		return nil, err
	}
	afterSnapshot := snapshotTaskForActivity(updatedTask)
	if err := s.recordTaskActivity(userID, updatedTask.ID, beforeSnapshot, afterSnapshot, activityMeta); err != nil {
		log.Printf("Warning: failed to record task activity after task schedule update for user %d task %d: %v", userID, updatedTask.ID, err)
	}
	return updatedTask, nil
}

func (s *TaskService) Delete(userID, taskID int64, expectedRevision *int64) error {
	err := s.withTaskTransaction(userID, func(scoped *TaskService) error {
		return scoped.deleteInTransaction(userID, taskID, expectedRevision)
	})
	if err != nil {
		return err
	}
	s.notifyTaskChanged(userID)
	return nil
}

func (s *TaskService) deleteInTransaction(userID, taskID int64, expectedRevision *int64) error {
	// Verify ownership
	task, err := s.taskRepo.GetByIDAndUser(taskID, userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("task not found")
		}
		return err
	}
	if err := checkRevision(expectedRevision, task); err != nil {
		return err
	}

	// Delete related notifications first
	if err := s.notifyRepo.DeleteByTask(taskID); err != nil {
		return err
	}
	if err := s.taskRepo.DeleteWithDeleteLog(userID, taskID, time.Now().UTC()); err != nil {
		return err
	}
	return nil
}

func (s *TaskService) ListChangedSince(userID int64, since time.Time, limit int) ([]models.Task, []models.TaskDeleteLog, error) {
	changed, err := s.taskRepo.ListChangedSince(userID, since, limit)
	if err != nil {
		return nil, nil, err
	}
	deleted, err := s.taskRepo.ListDeletedSince(userID, since, limit)
	if err != nil {
		return nil, nil, err
	}
	return changed, deleted, nil
}

func (s *TaskService) SubscribeTaskChanges(userID int64) (<-chan struct{}, func()) {
	if s.changeNotifier == nil || userID <= 0 {
		return nil, func() {}
	}
	return s.changeNotifier.Subscribe(userID)
}

func (s *TaskService) resolveUserTimezone(userID int64) string {
	user, err := s.userRepo.GetByID(userID)
	if err != nil || user == nil || user.Timezone == "" {
		return "UTC"
	}
	return user.Timezone
}

func (s *TaskService) hasDeliveredAutoReminderAt(taskID int64, notifyAt time.Time) (bool, error) {
	notifications, err := s.notifyRepo.GetByTask(taskID)
	if err != nil {
		return false, err
	}
	for _, notification := range notifications {
		if notification.Source != models.NotificationSourceDefaultAuto {
			continue
		}
		if notification.Status != models.NotifyStatusSent || notification.SentAt == nil {
			continue
		}
		if notification.NotifyAt.UTC().Equal(notifyAt.UTC()) {
			return true, nil
		}
	}
	return false, nil
}

func (s *TaskService) syncTaskReminder(userID int64, task *models.Task) error {
	if task == nil {
		return nil
	}

	if err := s.notifyRepo.DeleteActiveByTask(task.ID); err != nil {
		return err
	}

	if task.Status != models.TaskStatusPending {
		return nil
	}

	user, err := s.userRepo.GetByID(userID)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	var reminderStart *time.Time
	reminderAllDay := task.AllDay
	if task.RecurrenceRule != nil {
		instance, err := nextPendingReminderInstance(s.taskRepo, task, now, user.Timezone, user.DefaultMorningTime)
		if err != nil {
			return err
		}
		if instance != nil {
			reminderStart, reminderAllDay = &instance.StartTime, instance.AllDay
		}
	} else if task.StartTime != nil {
		start := task.StartTime.UTC()
		reminderStart = &start
	}
	if reminderStart == nil {
		return nil
	}

	minutes, enabled := resolveTaskReminderMinutes(task, user)
	if !enabled {
		return nil
	}
	explicitReminder := task.ReminderPolicy == models.TaskReminderOffset

	resolvedStart := resolveReminderStartForTask(
		reminderStart.UTC(),
		reminderAllDay,
		user.Timezone,
		user.DefaultMorningTime,
	)
	notifyAt := resolvedStart.Add(-time.Duration(minutes) * time.Minute)
	if !notifyAt.After(now) {
		if explicitReminder {
			delivered, err := s.hasDeliveredAutoReminderAt(task.ID, notifyAt)
			if err != nil {
				return err
			}
			if delivered {
				return nil
			}
			return errors.New("explicit reminder time must be in the future")
		}
		return nil
	}

	defaultSetting, err := s.notifyRepo.GetDefaultSetting(userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) && !explicitReminder {
			return nil
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("no default notification setting for explicit reminder")
		}
		return err
	}

	notification := &models.Notification{
		TaskID:       task.ID,
		Source:       models.NotificationSourceDefaultAuto,
		DeliveryMode: models.NotificationDeliveryCurrentDefault,
		Channel:      defaultSetting.Channel,
		Config:       defaultSetting.Config,
		NotifyAt:     notifyAt,
		NextRetryAt:  &notifyAt,
		DedupeKey:    fmt.Sprintf("%d|%s|%s", task.ID, models.NotificationSourceDefaultAuto, notifyAt.UTC().Format(time.RFC3339)),
		RetryCount:   0,
		Status:       models.NotifyStatusPending,
	}
	return s.notifyRepo.ReplaceActiveByTaskSource(notification)
}

type taskActivitySnapshot struct {
	Title                 string
	Description           string
	Priority              models.Priority
	Status                models.TaskStatus
	StartTime             *time.Time
	EndTime               *time.Time
	DueDate               *time.Time
	AllDay                bool
	ReminderPolicy        models.TaskReminderPolicy
	ReminderMinutesBefore *int
	CategoryIDs           []int64
	RecurrenceRule        *models.RecurrenceRule
	RecurrenceEndDate     *time.Time
}

func snapshotTaskForActivity(task *models.Task) taskActivitySnapshot {
	if task == nil {
		return taskActivitySnapshot{}
	}
	return taskActivitySnapshot{
		Title:                 task.Title,
		Description:           task.Description,
		Priority:              task.Priority,
		Status:                task.Status,
		StartTime:             cloneTimePointer(task.StartTime),
		EndTime:               cloneTimePointer(task.EndTime),
		DueDate:               cloneTimePointer(task.DueDate),
		AllDay:                task.AllDay,
		ReminderPolicy:        task.ReminderPolicy,
		ReminderMinutesBefore: cloneIntPointer(task.ReminderMinutesBefore),
		CategoryIDs:           normalizeCategoryIDs(task.Categories),
		RecurrenceRule:        cloneRecurrenceRule(task.RecurrenceRule),
		RecurrenceEndDate:     cloneTimePointer(task.RecurrenceEndDate),
	}
}

func cloneIntPointer(value *int) *int {
	if value == nil {
		return nil
	}
	next := *value
	return &next
}

func cloneTimePointer(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	next := value.UTC()
	return &next
}

func cloneRecurrenceRule(rule *models.RecurrenceRule) *models.RecurrenceRule {
	if rule == nil {
		return nil
	}
	cloned := &models.RecurrenceRule{
		Freq:             rule.Freq,
		Timezone:         rule.Timezone,
		Interval:         rule.Interval,
		Count:            rule.Count,
		LunarMonth:       rule.LunarMonth,
		LunarDay:         rule.LunarDay,
		LunarIsLeapMonth: rule.LunarIsLeapMonth,
	}
	if len(rule.ExRules) > 0 {
		cloned.ExRules = make([]models.RecurrenceRule, len(rule.ExRules))
		for i := range rule.ExRules {
			cloned.ExRules[i] = *cloneRecurrenceRule(&rule.ExRules[i])
			cloned.ExRules[i].ExRules = nil
		}
	}
	if len(rule.ByDay) > 0 {
		cloned.ByDay = append([]string(nil), rule.ByDay...)
	}
	if len(rule.ByMonth) > 0 {
		cloned.ByMonth = append([]int(nil), rule.ByMonth...)
	}
	if len(rule.ByDate) > 0 {
		cloned.ByDate = append([]int(nil), rule.ByDate...)
	}
	return cloned
}

func normalizeCategoryIDs(categories []models.Category) []int64 {
	if len(categories) == 0 {
		return []int64{}
	}
	ids := make([]int64, 0, len(categories))
	for _, category := range categories {
		if category.ID <= 0 {
			continue
		}
		ids = append(ids, category.ID)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func normalizeActivityTime(value *time.Time) interface{} {
	if value == nil {
		return nil
	}
	return value.UTC().Format(time.RFC3339Nano)
}

func normalizeActivityRecurrence(rule *models.RecurrenceRule) interface{} {
	if rule == nil {
		return nil
	}
	raw, err := json.Marshal(rule)
	if err != nil {
		return nil
	}
	var normalized interface{}
	if err := json.Unmarshal(raw, &normalized); err != nil {
		return nil
	}
	return normalized
}

func normalizeActivityValue(value interface{}) interface{} {
	raw, err := json.Marshal(value)
	if err != nil {
		return value
	}
	var normalized interface{}
	if err := json.Unmarshal(raw, &normalized); err != nil {
		return value
	}
	return normalized
}

func activityValuesEqual(left, right interface{}) bool {
	return reflect.DeepEqual(normalizeActivityValue(left), normalizeActivityValue(right))
}

func appendActivityFieldChange(
	changes models.TaskActivityChanges,
	field string,
	from interface{},
	to interface{},
) {
	if activityValuesEqual(from, to) {
		return
	}
	changes[field] = models.TaskActivityFieldChange{
		From: normalizeActivityValue(from),
		To:   normalizeActivityValue(to),
	}
}

func buildTaskActivityChanges(before, after taskActivitySnapshot) models.TaskActivityChanges {
	changes := models.TaskActivityChanges{}
	appendActivityFieldChange(changes, "title", before.Title, after.Title)
	appendActivityFieldChange(changes, "description", before.Description, after.Description)
	appendActivityFieldChange(changes, "priority", before.Priority, after.Priority)
	appendActivityFieldChange(changes, "status", before.Status, after.Status)
	appendActivityFieldChange(changes, "start_time", normalizeActivityTime(before.StartTime), normalizeActivityTime(after.StartTime))
	appendActivityFieldChange(changes, "end_time", normalizeActivityTime(before.EndTime), normalizeActivityTime(after.EndTime))
	appendActivityFieldChange(changes, "due_date", normalizeActivityTime(before.DueDate), normalizeActivityTime(after.DueDate))
	appendActivityFieldChange(changes, "all_day", before.AllDay, after.AllDay)
	appendActivityFieldChange(changes, "reminder_policy", before.ReminderPolicy, after.ReminderPolicy)
	appendActivityFieldChange(changes, "reminder_minutes_before", before.ReminderMinutesBefore, after.ReminderMinutesBefore)
	appendActivityFieldChange(changes, "category_ids", before.CategoryIDs, after.CategoryIDs)
	appendActivityFieldChange(
		changes,
		"recurrence_rule",
		normalizeActivityRecurrence(before.RecurrenceRule),
		normalizeActivityRecurrence(after.RecurrenceRule),
	)
	appendActivityFieldChange(
		changes,
		"recurrence_end_date",
		normalizeActivityTime(before.RecurrenceEndDate),
		normalizeActivityTime(after.RecurrenceEndDate),
	)
	return changes
}

func resolveActivityOccurredAt(meta *TaskActivityMeta) time.Time {
	if meta == nil || meta.SubmittedAt == nil {
		return time.Now().UTC()
	}
	submitted := meta.SubmittedAt.UTC()
	if submitted.IsZero() {
		return time.Now().UTC()
	}
	clockSkew := submitted.Sub(time.Now().UTC())
	if clockSkew > 24*time.Hour || clockSkew < -24*time.Hour {
		return time.Now().UTC()
	}
	return submitted
}

func (s *TaskService) recordTaskActivity(
	userID, taskID int64,
	before, after taskActivitySnapshot,
	meta *TaskActivityMeta,
) error {
	if s.taskActivityRepo == nil {
		return nil
	}
	changes := buildTaskActivityChanges(before, after)
	if len(changes) == 0 {
		return nil
	}
	return s.taskActivityRepo.RecordWithMerge(
		userID,
		taskID,
		resolveActivityOccurredAt(meta),
		func() string {
			if meta == nil {
				return ""
			}
			return meta.SubmitSource
		}(),
		changes,
		taskActivityMergeWindow,
	)
}

// ExpandRecurringTasks expands recurring tasks within a date range
func (s *TaskService) ExpandRecurringTasks(userID int64, start, end time.Time) ([]models.TaskInstance, error) {
	tasks, err := s.taskRepo.GetRecurringTasks(userID, start, end)
	if err != nil {
		return nil, err
	}
	occurrenceRows, err := s.taskRepo.ListTaskOccurrencesInRange(userID, start, end)
	if err != nil {
		return nil, err
	}
	// A moved occurrence can enter this range even when its series anchor or
	// recurrence end is outside it. Fetch only those additional series.
	known := make(map[int64]bool, len(tasks))
	for _, task := range tasks {
		known[task.ID] = true
	}
	var extraIDs []int64
	for _, row := range occurrenceRows {
		if row.ScheduleOverride && !known[row.TaskID] {
			extraIDs = append(extraIDs, row.TaskID)
			known[row.TaskID] = true
		}
	}
	if len(extraIDs) > 0 {
		extra, err := s.taskRepo.GetTasksByIDsAndUser(userID, extraIDs)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, extra...)
	}
	occurrenceByTaskDate := make(map[string]*models.TaskOccurrence, len(occurrenceRows))
	for i := range occurrenceRows {
		row := &occurrenceRows[i]
		key := fmt.Sprintf("%d|%s", row.TaskID, row.OccurrenceDate.UTC().Format("2006-01-02"))
		occurrenceByTaskDate[key] = row
	}

	tz := s.resolveUserTimezone(userID)
	loc := loadLocationOrUTC(tz)
	var instances []models.TaskInstance

	for _, task := range tasks {
		if task.RecurrenceRule == nil {
			continue
		}
		occurrences := buildTaskOccurrenceStarts(&task, start, end, tz)
		for _, occurrenceStart := range occurrences {
			localOcc := occurrenceStart.In(loc)
			// Encode local calendar date as UTC 00:00 (occurrenceDate convention).
			dateOnly := time.Date(localOcc.Year(), localOcc.Month(), localOcc.Day(), 0, 0, 0, 0, time.UTC)
			instanceID := buildOccurrenceInstanceID(task.ID, dateOnly)
			instance := models.TaskInstance{
				InstanceID:            instanceID,
				TaskID:                task.ID,
				ReminderPolicy:        task.ReminderPolicy,
				ReminderMinutesBefore: cloneIntPointer(task.ReminderMinutesBefore),
				Title:                 task.Title,
				Description:           "",
				Status:                task.Status,
				Priority:              task.Priority,
				StartTime:             occurrenceStart.UTC(),
				AllDay:                task.AllDay,
				IsRecurring:           true,
				OriginalDate:          dateOnly,
				Categories:            task.Categories,
			}

			// Calculate end time
			if task.EndTime != nil && task.StartTime != nil {
				duration := task.EndTime.Sub(*task.StartTime)
				if duration > 0 {
					endTime := occurrenceStart.UTC().Add(duration)
					instance.EndTime = &endTime
				}
			}

			overrideKey := fmt.Sprintf("%d|%s", task.ID, dateOnly.Format("2006-01-02"))
			if override := occurrenceByTaskDate[overrideKey]; override != nil {
				if override.ScheduleOverride {
					continue // appended once below, using the effective time range
				}
				if override.InstanceID != "" {
					instance.InstanceID = override.InstanceID
				}
				if strings.TrimSpace(override.Title) != "" {
					instance.Title = override.Title
				}
				if override.Status != "" {
					instance.Status = override.Status
				}
				instance.Description = override.Description
				if override.StartTime != nil {
					instance.StartTime = override.StartTime.UTC()
				}
				if override.EndTime != nil {
					endTime := override.EndTime.UTC()
					instance.EndTime = &endTime
				}
				instance.AllDay = override.AllDay
			}

			instances = append(instances, instance)
		}
		for _, row := range occurrenceRows {
			if row.TaskID != task.ID || !row.ScheduleOverride || !validOccurrenceDate(&task, row.OccurrenceDate, tz) {
				continue
			}
			instance := taskInstanceFromOccurrenceRow(&task, &row, tz)
			if instance.StartTime.Before(end) && ((instance.EndTime != nil && instance.EndTime.After(start)) || (instance.EndTime == nil && !instance.StartTime.Before(start))) {
				instances = append(instances, instance)
			}
		}
	}

	return instances, nil
}

func (s *TaskService) upsertRecurringOccurrence(
	task *models.Task,
	occurrenceDate time.Time,
	patch recurringOccurrencePatch,
) error {
	if task == nil {
		return nil
	}
	dateOnly := occurrenceDate.UTC().Truncate(24 * time.Hour)
	tz := s.resolveUserTimezone(task.UserID)
	baseStart, baseEnd := deriveOccurrenceRangeFromTask(task, dateOnly, tz)

	existing, err := s.taskRepo.GetTaskOccurrence(task.UserID, task.ID, dateOnly)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}

	occurrence := &models.TaskOccurrence{
		UserID:         task.UserID,
		TaskID:         task.ID,
		OccurrenceDate: dateOnly,
		InstanceID:     buildOccurrenceInstanceID(task.ID, dateOnly),
		Title:          "",
		Status:         task.Status,
		CompletedAt:    cloneTimePointer(task.CompletedAt),
		DeletedAt:      cloneTimePointer(task.DeletedAt),
		Description:    "",
		StartTime:      cloneTimePointer(baseStart),
		EndTime:        cloneTimePointer(baseEnd),
		AllDay:         task.AllDay,
	}
	if existing != nil {
		occurrence = existing
	}
	if occurrence.InstanceID == "" {
		occurrence.InstanceID = buildOccurrenceInstanceID(task.ID, dateOnly)
	}
	if occurrence.Status == "" {
		occurrence.Status = task.Status
		if occurrence.Status == "" {
			occurrence.Status = models.TaskStatusPending
		}
	}
	if occurrence.Status == models.TaskStatusCompleted && occurrence.CompletedAt == nil {
		occurrence.CompletedAt = cloneTimePointer(task.CompletedAt)
	}
	if occurrence.Status == models.TaskStatusCancelled && occurrence.DeletedAt == nil {
		occurrence.DeletedAt = cloneTimePointer(task.DeletedAt)
	}
	if !occurrence.ScheduleOverride {
		occurrence.AllDay = task.AllDay
	}
	if occurrence.StartTime == nil && baseStart != nil {
		occurrence.StartTime = cloneTimePointer(baseStart)
	}
	if occurrence.EndTime == nil && baseEnd != nil && !occurrence.ScheduleOverride {
		occurrence.EndTime = cloneTimePointer(baseEnd)
	}
	if patch.status != nil {
		nextStatus, nextCompletedAt, nextDeletedAt, changed := statusTimestampTransition(
			occurrence.Status,
			occurrence.CompletedAt,
			occurrence.DeletedAt,
			*patch.status,
			time.Now().UTC(),
		)
		if changed {
			occurrence.Status = nextStatus
			occurrence.CompletedAt = nextCompletedAt
			occurrence.DeletedAt = nextDeletedAt
		}
	}
	if patch.completedAt != nil {
		occurrence.CompletedAt = cloneTimePointer(patch.completedAt)
	}
	if patch.deletedAt != nil {
		occurrence.DeletedAt = cloneTimePointer(patch.deletedAt)
	}
	if patch.description != nil {
		occurrence.Description = *patch.description
	}
	if patch.title != nil {
		occurrence.Title = strings.TrimSpace(*patch.title)
	}

	if taskOccurrenceMatchesSeriesDefault(occurrence, task, baseStart, baseEnd) {
		return s.taskRepo.DeleteTaskOccurrence(task.UserID, task.ID, dateOnly)
	}
	return s.taskRepo.UpsertTaskOccurrence(occurrence)
}

func taskOccurrenceMatchesSeriesDefault(
	occurrence *models.TaskOccurrence,
	task *models.Task,
	baseStart *time.Time,
	baseEnd *time.Time,
) bool {
	if occurrence == nil || task == nil {
		return false
	}
	if occurrence.ScheduleOverride {
		return false
	}
	if occurrence.Status != task.Status {
		return false
	}
	if strings.TrimSpace(occurrence.Description) != "" {
		return false
	}
	if strings.TrimSpace(occurrence.Title) != "" {
		return false
	}
	if occurrence.CompletedAt != nil || occurrence.DeletedAt != nil {
		return false
	}
	effectiveStart := occurrence.StartTime
	if effectiveStart == nil {
		effectiveStart = baseStart
	}
	effectiveEnd := occurrence.EndTime
	if effectiveEnd == nil {
		effectiveEnd = baseEnd
	}
	if !timesEqual(effectiveStart, baseStart) {
		return false
	}
	if !timesEqual(effectiveEnd, baseEnd) {
		return false
	}
	if occurrence.AllDay != task.AllDay {
		return false
	}
	return true
}

func taskInstanceFromOccurrenceRow(task *models.Task, row *models.TaskOccurrence, userTimezone string) models.TaskInstance {
	baseStart, baseEnd := deriveOccurrenceRangeFromTask(task, row.OccurrenceDate, userTimezone)
	start := cloneTimePointer(baseStart)
	end := cloneTimePointer(baseEnd)
	allDay := task.AllDay
	if row.StartTime != nil {
		start = cloneTimePointer(row.StartTime)
	}
	if row.EndTime != nil || row.ScheduleOverride {
		end = cloneTimePointer(row.EndTime)
	}
	allDay = row.AllDay
	if start == nil {
		dateOnly := row.OccurrenceDate.UTC().Truncate(24 * time.Hour)
		start = &dateOnly
	}

	instanceID := strings.TrimSpace(row.InstanceID)
	if instanceID == "" {
		instanceID = buildOccurrenceInstanceID(task.ID, row.OccurrenceDate)
	}

	instance := models.TaskInstance{
		InstanceID:            instanceID,
		TaskID:                task.ID,
		ReminderPolicy:        task.ReminderPolicy,
		ReminderMinutesBefore: cloneIntPointer(task.ReminderMinutesBefore),
		Title:                 task.Title,
		Description:           row.Description,
		Status:                row.Status,
		Priority:              task.Priority,
		StartTime:             start.UTC(),
		AllDay:                allDay,
		IsRecurring:           true,
		OriginalDate:          row.OccurrenceDate.UTC().Truncate(24 * time.Hour),
		CreatedAt:             row.CreatedAt.UTC(),
		CompletedAt:           cloneTimePointer(row.CompletedAt),
		DeletedAt:             cloneTimePointer(row.DeletedAt),
		Categories:            task.Categories,
	}
	if strings.TrimSpace(row.Title) != "" {
		instance.Title = row.Title
	}
	if instance.Status == "" {
		instance.Status = task.Status
	}
	if end != nil {
		normalized := end.UTC()
		instance.EndTime = &normalized
	}
	return instance
}

// deriveOccurrenceRangeFromTask computes the start/end UTC instants for one
// occurrence of a recurring task.
//
// occurrenceDate encoding convention: values are stored as
// time.Date(Y, M, D, 0, 0, 0, 0, time.UTC) where Y/M/D are the user's *local*
// calendar date, NOT a UTC date. The time.UTC location tag is only a storage
// marker — the semantic meaning is "local date, time portion stripped". All
// write paths (ExpandRecurringTasks, ListNextPendingOccurrences, Update, etc.)
// follow this convention. Consumers must interpret Y/M/D as local-date, not as
// a UTC instant.
func deriveOccurrenceRangeFromTask(task *models.Task, occurrenceDate time.Time, userTimezone string) (*time.Time, *time.Time) {
	if task == nil {
		return nil, nil
	}
	// occurrenceDate carries a local Y/M/D encoded as UTC 00:00; extract it directly.
	date := occurrenceDate.UTC().Truncate(24 * time.Hour)
	anchor := task.StartTime
	if anchor == nil {
		anchor = task.DueDate
	}
	if anchor == nil {
		start := date
		return &start, nil
	}

	loc := loadLocationOrUTC(userTimezone)
	if task.RecurrenceRule != nil && strings.TrimSpace(task.RecurrenceRule.Timezone) != "" {
		loc = loadLocationOrUTC(task.RecurrenceRule.Timezone)
	}
	localAnchor := anchor.In(loc)
	start := time.Date(
		date.Year(),
		date.Month(),
		date.Day(),
		localAnchor.Hour(),
		localAnchor.Minute(),
		localAnchor.Second(),
		localAnchor.Nanosecond(),
		loc,
	).UTC()

	var duration time.Duration
	hasDuration := false
	if task.StartTime != nil && task.EndTime != nil {
		if task.AllDay {
			// All-day ranges are calendar dates. Measuring their UTC instants
			// across a DST boundary would turn a two-day range into 47/49
			// hours and make recurring instances end on the wrong local date.
			anchorLocal := task.StartTime.In(loc)
			endLocal := task.EndTime.In(loc)
			anchorDate := time.Date(anchorLocal.Year(), anchorLocal.Month(), anchorLocal.Day(), 0, 0, 0, 0, time.UTC)
			endDate := time.Date(endLocal.Year(), endLocal.Month(), endLocal.Day(), 0, 0, 0, 0, time.UTC)
			days := int(endDate.Sub(anchorDate) / (24 * time.Hour))
			if days > 0 {
				end := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, days).UTC()
				return &start, &end
			}
		}
		duration = task.EndTime.UTC().Sub(task.StartTime.UTC())
		hasDuration = duration > 0
	} else if task.EndTime != nil && task.DueDate != nil {
		duration = task.EndTime.UTC().Sub(task.DueDate.UTC())
		hasDuration = duration > 0
	}
	if !hasDuration {
		return &start, nil
	}
	end := start.Add(duration)
	return &start, &end
}

func timesEqual(left, right *time.Time) bool {
	if left == nil && right == nil {
		return true
	}
	if left == nil || right == nil {
		return false
	}
	return left.UTC().Equal(right.UTC())
}

var instanceIDPattern = regexp.MustCompile(`^\d+_(\d{8})$`)

func buildOccurrenceInstanceID(taskID int64, occurrenceDate time.Time) string {
	return fmt.Sprintf("%d_%s", taskID, occurrenceDate.UTC().Format("20060102"))
}

func resolveTaskOccurrenceAnchorDate(task *models.Task) (time.Time, bool) {
	if task == nil {
		return time.Time{}, false
	}
	if task.StartTime != nil {
		return task.StartTime.UTC(), true
	}
	if task.DueDate != nil {
		return task.DueDate.UTC(), true
	}
	return time.Time{}, false
}

func parseOccurrenceDate(instanceID, occurrenceDate string) (time.Time, bool, error) {
	if trimmed := strings.TrimSpace(occurrenceDate); trimmed != "" {
		parsed, err := time.Parse("2006-01-02", trimmed)
		if err != nil {
			return time.Time{}, false, errors.New("occurrence_date must use YYYY-MM-DD format")
		}
		return parsed.UTC().Truncate(24 * time.Hour), true, nil
	}

	trimmedInstanceID := strings.TrimSpace(instanceID)
	if trimmedInstanceID == "" {
		return time.Time{}, false, nil
	}

	matches := instanceIDPattern.FindStringSubmatch(trimmedInstanceID)
	if len(matches) != 2 {
		return time.Time{}, false, errors.New("invalid instance_id format")
	}

	parsed, err := time.Parse("20060102", matches[1])
	if err != nil {
		return time.Time{}, false, errors.New("invalid instance_id date")
	}
	return parsed.UTC().Truncate(24 * time.Hour), true, nil
}

func buildRRuleString(rule *models.RecurrenceRule, dtStart *time.Time, until *time.Time) string {
	return buildRRuleStringWithDateUntil(rule, dtStart, until, false)
}

// buildRRuleStringWithDateUntil keeps the recurrence engine's UTC UNTIL
// representation while allowing calendar exports of all-day events to use
// the RFC 5545 DATE form required when DTSTART is VALUE=DATE.
func buildRRuleStringWithDateUntil(rule *models.RecurrenceRule, dtStart *time.Time, until *time.Time, dateUntil bool) string {
	if dtStart == nil {
		dtStart = &time.Time{}
	}

	rruleStr := fmt.Sprintf("DTSTART:%s\n", dtStart.UTC().Format("20060102T150405Z"))

	// Fix 4: Ensure FREQ is uppercase
	freq := strings.ToUpper(rule.Freq)
	rruleStr += fmt.Sprintf("RRULE:FREQ=%s", freq)

	if rule.Interval > 0 {
		rruleStr += fmt.Sprintf(";INTERVAL=%d", rule.Interval)
	}

	if len(rule.ByDay) > 0 {
		rruleStr += ";BYDAY="
		for i, day := range rule.ByDay {
			if i > 0 {
				rruleStr += ","
			}
			// Ensure day codes are uppercase
			rruleStr += strings.ToUpper(day)
		}
	}

	if len(rule.ByDate) > 0 {
		monthDays := make([]string, 0, len(rule.ByDate))
		for _, day := range rule.ByDate {
			if day < 1 || day > 31 {
				continue
			}
			monthDays = append(monthDays, strconv.Itoa(day))
		}
		if len(monthDays) > 0 {
			rruleStr += ";BYMONTHDAY=" + strings.Join(monthDays, ",")
		}
	}
	if len(rule.ByMonth) > 0 {
		months := make([]string, 0, len(rule.ByMonth))
		for _, month := range rule.ByMonth {
			if month >= 1 && month <= 12 {
				months = append(months, strconv.Itoa(month))
			}
		}
		if len(months) > 0 {
			rruleStr += ";BYMONTH=" + strings.Join(months, ",")
		}
	}

	if until != nil {
		if dateUntil {
			rruleStr += fmt.Sprintf(";UNTIL=%s", until.UTC().Format("20060102"))
		} else {
			rruleStr += fmt.Sprintf(";UNTIL=%s", until.UTC().Format("20060102T150405Z"))
		}
	}

	if rule.Count > 0 {
		rruleStr += fmt.Sprintf(";COUNT=%d", rule.Count)
	}

	return rruleStr
}

func normalizeTaskTimes(clientTimezone, startLocal, endLocal string, start, end **time.Time) error {
	startLocal = strings.TrimSpace(startLocal)
	endLocal = strings.TrimSpace(endLocal)
	clientTimezone = strings.TrimSpace(clientTimezone)

	if startLocal == "" && endLocal == "" {
		return nil
	}

	if clientTimezone == "" {
		return errors.New("client_timezone is required when local time fields are provided")
	}

	loc, err := time.LoadLocation(clientTimezone)
	if err != nil {
		return errors.New("invalid client_timezone")
	}

	if startLocal != "" {
		parsed, err := parseClientLocalTime(startLocal, loc)
		if err != nil {
			return fmt.Errorf("invalid start_time_local: %w", err)
		}
		utc := parsed.UTC()
		*start = &utc
	}

	if endLocal != "" {
		parsed, err := parseClientLocalTime(endLocal, loc)
		if err != nil {
			return fmt.Errorf("invalid end_time_local: %w", err)
		}
		utc := parsed.UTC()
		*end = &utc
	}

	return nil
}

func parseClientLocalTime(value string, loc *time.Location) (time.Time, error) {
	layouts := []string{
		"2006-01-02T15:04:05.000",
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04",
		"2006-01-02 15:04",
		"2006-01-02",
	}

	for _, layout := range layouts {
		if parsed, err := time.ParseInLocation(layout, value, loc); err == nil {
			return parsed, nil
		}
	}

	return time.Time{}, errors.New("unsupported datetime format")
}

func validateTaskTimeRange(start, end *time.Time) error {
	if start == nil || end == nil {
		return nil
	}
	if end.Before(*start) {
		return errors.New("end_time must be greater than or equal to start_time")
	}
	return nil
}
