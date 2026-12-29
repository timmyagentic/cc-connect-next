import { useCallback, useEffect, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { ArrowUpRight, ChevronDown, Copy, RefreshCw, RotateCcw } from 'lucide-react';
import { Button } from '@/components/ui';
import { listCronRuns, retryCronRun, type CronRun, type CronRunsPage, type CronSchedule } from '@/api/cron';
import { cn } from '@/lib/utils';
import { canRetryRun, resultPath, retryFailureNotice, runDuration, runTime } from './runDisplay.js';

const focus = 'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent';

function Stage({ label, value, duration }: { label: string; value: string; duration?: number }) {
  const { t, i18n } = useTranslation();
  return (
    <div className="min-w-0 space-y-1">
      <dt className="text-xs text-gray-600 dark:text-gray-400">{label}</dt>
      <dd className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
        <span className={cn('font-medium', {
          'text-red-700 dark:text-red-400': value === 'failed',
          'text-amber-800 dark:text-amber-300': ['timed_out', 'interrupted', 'unconfirmed'].includes(value),
          'text-emerald-700 dark:text-emerald-400': value === 'succeeded' || value === 'sent',
        })}>
          {t(`admin.runs.status.${value || 'unknown'}`)}
        </span>
        <span className="text-xs tabular-nums text-gray-600 dark:text-gray-400">{runDuration(duration, i18n.language)}</span>
      </dd>
    </div>
  );
}

const historyConfig = '[history]\nenabled = true';

function HistorySetup() {
  const { t } = useTranslation();
  const [copyNotice, setCopyNotice] = useState('');
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(historyConfig);
      setCopyNotice('copied');
    } catch {
      setCopyNotice('copyFailed');
    }
  };
  return (
    <div className="max-w-prose space-y-2 py-3">
      <p>{t('admin.runs.unavailable')}</p>
      <details>
        <summary className={cn('w-fit cursor-pointer rounded-lg bg-gray-100 px-3 py-3 font-medium hover:bg-gray-200 dark:bg-white/10 dark:hover:bg-white/15', focus)}>
          {t('admin.runs.setup')}
        </summary>
        <p className="mt-3">{t('admin.runs.privacy')}</p>
        <p className="mt-2">{t('admin.runs.configure')}</p>
        <div className="my-2 flex flex-wrap items-center justify-between gap-2 rounded-lg bg-gray-100 p-3 dark:bg-white/[0.06]">
          <pre className="select-all">{historyConfig}</pre>
          <Button type="button" variant="ghost" size="sm" className={cn('min-h-10', focus)} onClick={copy}>
            <Copy size={14} aria-hidden />{t('admin.runs.copy')}
          </Button>
        </div>
        {copyNotice && <p role="status" className="mb-2">{t(`admin.runs.${copyNotice}`)}</p>}
        <p>{t('admin.runs.restart')}</p>
      </details>
    </div>
  );
}

export default function RunHistory({ job, onRefresh }: { job: CronSchedule; onRefresh: () => Promise<void> }) {
  const { t, i18n } = useTranslation();
  const [page, setPage] = useState<CronRunsPage>();
  const [loading, setLoading] = useState(true);
  const [failed, setFailed] = useState(false);
  const [retrying, setRetrying] = useState(false);
  const [notice, setNotice] = useState('');
  const request = useRef<AbortController | null>(null);
  const heading = useRef<HTMLDivElement>(null);

  const load = useCallback(async (before?: string) => {
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setLoading(true);
    setFailed(false);
    try {
      const result = await listCronRuns(job, before, controller.signal);
      if (controller.signal.aborted) return;
      setPage(prev => before && result.available && prev
        ? { ...result, runs: [...prev.runs, ...result.runs] } : result);
    } catch {
      if (!controller.signal.aborted) setFailed(true);
    } finally {
      if (!controller.signal.aborted) setLoading(false);
    }
  }, [job]);

  useEffect(() => {
    void load();
    return () => request.current?.abort();
  }, [load]);
  useEffect(() => { heading.current?.scrollIntoView({ block: 'nearest' }); }, []);

  // Updating the schedule also supplies a fresh job to the history effect.
  // A manual refresh must not leave a past timestamp labeled as the next run.
  const refresh = async () => {
    setLoading(true);
    await onRefresh();
    setLoading(false);
  };

  const retry = async (run: CronRun) => {
    if (!canRetryRun(run) || retrying || !window.confirm(t('admin.runs.confirmRetry', { name: job.description || job.id }))) return;
    setRetrying(true);
    setNotice('');
    try {
      await retryCronRun(job, run.run_id);
      setNotice('submitted');
    } catch (error) {
      setNotice(retryFailureNotice(error));
    } finally {
      setRetrying(false);
    }
    if (!request.current?.signal.aborted) void refresh();
  };

  return (
    <section aria-label={t('admin.runs.title')} className="min-w-0 bg-gray-50 px-4 py-3 text-sm text-gray-800 dark:bg-white/[0.03] dark:text-gray-200 sm:px-6">
      <div ref={heading} className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="font-semibold">{t('admin.runs.title')}</h3>
        <Button size="sm" variant="ghost" className={cn('min-h-10', focus)} disabled={loading || retrying} onClick={() => { setNotice(''); void refresh(); }}>
          <RefreshCw size={14} aria-hidden />{t('common.refresh')}
        </Button>
      </div>
      {notice && <p role="status" className="py-2">{t(`admin.runs.${notice}`)}</p>}
      {loading && !page && (
        <div role="status" className="space-y-2 py-3">
          <span className="sr-only">{t('common.loading')}</span>
          <div className="h-12 rounded-lg bg-gray-200 dark:bg-white/[0.06] motion-safe:animate-pulse" />
        </div>
      )}
      {failed && (
        <div role="alert" className="flex flex-wrap items-center gap-3 py-2">
          {t('admin.runs.readError')}
          <Button variant="secondary" size="sm" className={cn('min-h-10', focus)} onClick={() => void load()}>{t('admin.runs.reload')}</Button>
        </div>
      )}
      {page && !page.available && <HistorySetup />}
      {page?.available && !page.runs.length && <p className="py-3">{t('admin.runs.empty')}</p>}
      {page?.available && (
        <ol aria-busy={loading} className="divide-y divide-gray-200 dark:divide-white/10">
          {page.runs.map((run, index) => {
            const result = resultPath(job.project, run);
            return (
              <li key={run.run_id} className="space-y-2 py-4">
                <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
                  <time className="font-medium tabular-nums" dateTime={run.started_at}>{runTime(run.started_at, i18n.language) || t('admin.runs.status.unknown')}</time>
                  <span className="text-xs text-gray-600 dark:text-gray-400">{t(`admin.runs.trigger.${run.trigger}`)}</span>
                </div>
                <dl className="grid grid-cols-3 gap-2 [overflow-wrap:anywhere] sm:gap-4">
                  <Stage label={t('admin.runs.scheduler')} value={run.scheduler_status} duration={run.scheduler_duration_ms} />
                  <Stage label={t('admin.runs.execution')} value={run.terminal_status || run.execution_status} duration={run.execution_duration_ms} />
                  <Stage label={t('admin.runs.delivery')} value={run.delivery_status} />
                </dl>
                {run.reason && <p className="text-sm text-amber-800 dark:text-amber-300">{t(`admin.runs.reason.${run.reason}`)}</p>}
                {result && (
                  <Link to={result} className={cn('inline-flex min-h-10 items-center gap-1 rounded font-medium underline underline-offset-4 hover:no-underline', focus)}>
                    {t('admin.runs.result')}<ArrowUpRight size={14} aria-hidden />
                  </Link>
                )}
                {index === 0 && !failed && !notice && canRetryRun(run) && (
                  <Button size="sm" variant="secondary" className={cn('min-h-10', focus)} disabled={loading || retrying} onClick={() => void retry(run)}>
                    <RotateCcw size={14} aria-hidden />{t('admin.runs.retry')}
                  </Button>
                )}
              </li>
            );
          })}
        </ol>
      )}
      {page?.has_more && (
        <Button size="sm" variant="secondary" className={cn('min-h-10', focus)} disabled={loading || retrying} onClick={() => void load(page.runs[page.runs.length - 1]?.run_id)}>
          <ChevronDown size={14} aria-hidden />{loading ? t('common.loading') : t('admin.runs.more')}
        </Button>
      )}
    </section>
  );
}
