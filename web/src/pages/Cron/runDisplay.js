// Format an instant supplied by the scheduler; never extrapolate from the
// previous run or evaluate a cron expression in the browser's time zone.
export function runTime(value, locale) {
  if (!value || value.startsWith('0001-')) return '';
  const date = new Date(value);
  if (!Number.isFinite(date.getTime())) return '';
  return date.toLocaleString(locale, {
    year: 'numeric', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit',
    second: '2-digit', hourCycle: 'h23', timeZoneName: 'short',
  });
}

export function runDuration(ms, locale) {
  if (!Number.isFinite(ms) || ms < 0) return '';
  const seconds = ms >= 1000;
  return new Intl.NumberFormat(locale, {
    style: 'unit', unit: seconds ? 'second' : 'millisecond', maximumFractionDigits: 2,
  }).format(seconds ? ms / 1000 : ms);
}

export function resultPath(project, run) {
  if (!project || !run.session_id || run.execution_status !== 'succeeded') return '';
  return `/chat/${encodeURIComponent(project)}?session=${encodeURIComponent(run.session_id)}`;
}

export function canRetryRun(run) {
  return run.can_retry === true && run.scheduler_status === 'failed' &&
    run.execution_status === 'not_started' && !run.terminal_status &&
    run.delivery_status === 'not_sent' && !run.execution_started_at && !run.execution_finished_at;
}

// A conflict is an explicit refusal; a lost response may hide a reservation.
export function retryFailureNotice(error) {
  return error?.status === 409 ? 'rejected' : 'uncertain';
}
