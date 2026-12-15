import dayjs from 'dayjs';
import utc from 'dayjs/plugin/utc.js';
import timezone from 'dayjs/plugin/timezone.js';

dayjs.extend(utc);
dayjs.extend(timezone);

// Compact trailing time label for a task row, matching the macOS client:
// "今天 21:00" / "明天 10:00" / "12/13 09:00"; all-day tasks drop the clock,
// and other years show the year instead of the clock.
export function formatTaskRowTimeLabel(value, {
  timezoneName = 'UTC',
  allDay = false,
  todayLabel = 'Today',
  tomorrowLabel = 'Tomorrow',
  reference = null,
} = {}) {
  if (!value) return '';
  const tz = timezoneName || 'UTC';
  const target = dayjs(value).tz(tz);
  if (!target.isValid()) return '';
  const now = (reference ? dayjs(reference) : dayjs()).tz(tz);
  const clock = allDay ? '' : ` ${target.format('HH:mm')}`;
  const day = target.startOf('day');
  const today = now.startOf('day');
  if (day.isSame(today)) return `${todayLabel}${clock}`;
  if (day.isSame(today.add(1, 'day'))) return `${tomorrowLabel}${clock}`;
  if (target.year() !== now.year()) return target.format('YYYY/MM/DD');
  return `${target.format('MM/DD')}${clock}`;
}
