import { shouldIncludeTaskInTodayView, shouldIncludeTaskInUpcomingView } from './taskListOverdue.js';

// Names the view a quick-added task went to when the current view will not
// show it (e.g. "明天…" typed while viewing 今天), so it never silently
// disappears. Returns '' when the task stays visible where it was added.
export function quickCreateDestinationView(view, task, timezoneName, reference = null) {
  const pending = { ...(task || {}), status: 'pending' };
  if (view === 'today' && !shouldIncludeTaskInTodayView(pending, timezoneName, reference)) {
    return shouldIncludeTaskInUpcomingView(pending, timezoneName, reference) ? 'upcoming' : 'allTasks';
  }
  if (view === 'upcoming' && !shouldIncludeTaskInUpcomingView(pending, timezoneName, reference)) {
    return 'allTasks';
  }
  return '';
}
