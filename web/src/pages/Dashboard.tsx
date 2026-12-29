import { useEffect, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { AlertCircle, ArrowRight, CheckCircle2, ChevronRight, Clock3, MessageSquare, Stethoscope } from 'lucide-react';
import { getActivity, recentSessions, watchActivity, type ActivitySnapshot, type RecentSession, type TaskActivity } from '@/api/activity';
import { listBots, type Bot } from '@/api/bots';
import { getStatus, type SystemStatus } from '@/api/status';
import { botName, botQuery, botState, matchesBot } from './Bots/model';
import { elapsed, inspectSession, summarizeActivity, turnDestination } from './overview';
import { cn, formatUptime } from '@/lib/utils';

type Report = {
  status?: Pick<SystemStatus, 'version' | 'uptime_seconds' | 'projects_count'>;
  bots?: Bot[];
  activity?: ActivitySnapshot;
  sessions?: RecentSession[];
  asOf: number;
};

// One bounded snapshot; don't fetch chat bodies or keep a background poll alive.
// A failed section is explicitly unknown, never zero or a previous green result.
function useReport() {
  const [data, setData] = useState<Report>();
  const [refreshing, setRefreshing] = useState(true);
  const [streaming, setStreaming] = useState(false);
  useEffect(() => {
    let current: AbortController | undefined;
    let stream: AbortController | undefined;
    let queued = false;
    async function load() {
      // A burst of events while a slow snapshot is in flight triggers one
      // follow-up read, rather than starving the UI by aborting every request.
      if (current) { queued = true; return; }
      const controller = new AbortController();
      current = controller;
      const { signal } = controller;
      const timeout = window.setTimeout(() => controller.abort(), 15000);
      const [system, directory, running, recent] = await Promise.allSettled([
        getStatus(signal), listBots(signal), getActivity(signal), recentSessions(signal),
      ]);
      clearTimeout(timeout);
      if (current !== controller) return;
      const next: Report = { asOf: Date.now() };
      if (system.status === 'fulfilled' && system.value) {
        const { version, uptime_seconds, projects_count } = system.value;
        next.status = { version, uptime_seconds, projects_count };
      }
      if (directory.status === 'fulfilled' && Array.isArray(directory.value?.bots)) next.bots = directory.value.bots;
      if (running.status === 'fulfilled' && Array.isArray(running.value?.tasks) && Array.isArray(running.value?.recent)) next.activity = running.value;
      if (recent.status === 'fulfilled' && Array.isArray(recent.value?.sessions)) next.sessions = recent.value.sessions;
      current = undefined;
      setData(next);
      setRefreshing(false);
      if (queued) { queued = false; void load(); }
    }
    function refresh() {
      stream?.abort();
      current?.abort();
      stream = current = undefined;
      queued = false;
      setStreaming(false);
      if (document.hidden) return;
      setRefreshing(true);
      const events = new AbortController();
      stream = events;
      void watchActivity(events.signal, () => {
        if (stream !== events) return;
        setStreaming(true);
        void load();
      }).catch(() => { /* Show the snapshot timestamp, never a false live state. */ }).finally(() => {
        if (stream === events) setStreaming(false);
      });
      void load();
    }
    refresh();
    window.addEventListener('cc:refresh', refresh);
    document.addEventListener('visibilitychange', refresh);
    return () => {
      stream?.abort(); current?.abort(); stream = current = undefined;
      window.removeEventListener('cc:refresh', refresh);
      document.removeEventListener('visibilitychange', refresh);
    };
  }, []);
  return { data, refreshing, streaming };
}

function Section({ title, action, children }: { title: string; action?: ReactNode; children: ReactNode }) {
  return <section className="min-w-0 overflow-hidden rounded-2xl border border-slate-200 bg-white dark:border-white/10 dark:bg-[#191a1e]">
    <div className="flex flex-wrap items-center justify-between gap-2 px-5 pb-2 pt-4"><h2 className="font-semibold">{title}</h2>{action}</div>
    <div className="divide-y divide-gray-100 dark:divide-white/10">{children}</div>
  </section>;
}

const row = 'flex min-w-0 items-center gap-3 px-5 py-3 text-sm';
const interactive = 'hover:bg-slate-50 focus-visible:outline-offset-[-3px] dark:hover:bg-white/5';
const quiet = 'text-slate-600 dark:text-slate-300';
const actionClass = 'inline-flex items-center gap-1 text-sm font-medium text-accent hover:underline';

function TaskRow({ task, bots, asOf }: { task: TaskActivity; bots?: Bot[]; asOf: number }) {
  const { t, i18n } = useTranslation();
  const dest = turnDestination(task);
  const match = bots?.filter(b => matchesBot(b, task));
  const source = match?.length === 1 ? botName(match[0]) : task.platform;
  const when = task.finished_at ? new Date(task.finished_at) : null;
  const duration = elapsed(((when?.getTime() ?? asOf) - Date.parse(task.started_at ?? '')) / 1000);
  const label = task.label || task.session_id;
  const children = <>
    <div className="min-w-0 flex-1">
      <div className="font-medium">{task.project}{label && <span className={cn('ml-2 text-xs', quiet)}>{label}</span>}</div>
      <div className={cn('mt-1 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs', quiet)}>
        {source && <span>{source}</span>}
        {task.queued > 0 && <span>{t('admin.center.waiting', { n: task.queued })}</span>}
        {when && <time dateTime={task.finished_at}>{when.toLocaleString(i18n.language, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })}</time>}
        {task.scoped && <span>{t('admin.center.workspace')}</span>}
      </div>
    </div>
    <div className="text-right"><span className={cn('text-sm font-medium', task.state === 'failed' ? 'text-red-700 dark:text-red-300' :
      ['approval', 'input'].includes(task.state) ? 'text-amber-800 dark:text-amber-300' : '')}>{t(`admin.center.state.${task.state}`)}</span>
      <div className={cn('mt-1 flex items-center justify-end gap-1 text-xs tabular-nums', quiet)}><Clock3 size={12} aria-hidden />{duration}</div>
    </div>
    {dest && <ChevronRight aria-hidden size={16} className="shrink-0 text-slate-500" />}
  </>;
  return dest ? <Link className={cn(row, interactive)} to={dest}>{children}</Link> : <div className={row}>{children}</div>;
}

function BotRow({ bot }: { bot: Bot }) {
  const { t } = useTranslation();
  const state = botState(bot);
  const issue = !bot.configured ? 'removed' : state !== 'ready' ? state : bot.settings_pending ? 'pending' : 'tools';
  const path = !bot.configured || issue === 'pending' || issue === 'not_loaded' ? '/maintenance' : `/diagnostics?${botQuery(bot)}`;
  return <Link to={path} className={cn(row, interactive)}>
    <AlertCircle aria-hidden className="shrink-0 text-amber-700 dark:text-amber-300" size={17} />
    <div className="min-w-0 flex-1"><p className="font-medium">{botName(bot)}</p>
      <p className={cn('mt-1 text-xs', quiet)}>{bot.project} · {t(`admin.center.issue.${issue}`)}</p></div>
    <ChevronRight aria-hidden size={16} className="shrink-0" />
  </Link>;
}

export default function Dashboard() {
  const { t, i18n } = useTranslation();
  const { data, refreshing, streaming } = useReport();
  const [showAll, setShowAll] = useState(false);
  const heading = <h1 className="text-2xl font-semibold tracking-tight">{t('admin.center.overview')}</h1>;
  if (!data) return <div role="status" className="space-y-4">{heading}<p>{t('common.loading')}</p></div>;
  const { bots, status, sessions, activity, asOf } = data;
  const { attention, executing, queue, issues, online } = summarizeActivity(activity, bots);
  const partial = !status || !bots || !sessions || !activity;
  const taskRow = (task: TaskActivity, i: number) => <TaskRow key={`${task.project}-${task.session_id}-${task.started_at}-${i}`} task={task} bots={bots} asOf={asOf} />;
  const hint = (key: string) => <p className={cn('px-5 pb-5 pt-2 text-sm', quiet)}>{t(`admin.center.${key}`)}</p>;
  const later = activity?.recent ?? [];
  const facts = [
    ['online', bots ? `${online} / ${bots.length}` : '—', '/bots'],
    ['working', executing?.length ?? '—'], ['pending', attention?.length ?? '—'], ['queued', queue ?? '—'],
  ] as const;
  return <div className="space-y-6" aria-busy={refreshing}>
    <div className="flex flex-wrap items-center justify-between gap-3">
      {heading}
      <span className={cn('text-xs tabular-nums', quiet)} role="status">{refreshing ? t('common.loading') : t(streaming ? 'admin.center.live' : 'admin.center.snapshot', { time: new Date(asOf).toLocaleTimeString(i18n.language) })}</span>
    </div>
    {partial && <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl bg-amber-50 p-4 text-sm text-amber-900 dark:bg-amber-900/30 dark:text-amber-100" role="alert">
      {t('admin.center.partial')} <button type="button" className="font-semibold underline" onClick={() => window.dispatchEvent(new Event('cc:refresh'))}>{t('common.refresh')}</button>
    </div>}
    <div className="grid grid-cols-2 gap-x-4 gap-y-5 border-b border-slate-200 pb-6 dark:border-white/10 sm:grid-cols-4">
      {facts.map(([key, value, dest]) => <div key={key}>
        <div className={cn('text-sm', quiet)}>{t(`admin.center.${key}`)}</div>
        <div className="mt-1 text-2xl font-semibold tabular-nums">{dest ? <Link className="inline-flex items-center gap-2 hover:text-accent" to={dest}>{value}<ArrowRight aria-hidden size={16} /></Link> : value}</div>
      </div>)}
    </div>
    <div className="grid items-start gap-5 xl:grid-cols-[minmax(0,1.6fr)_minmax(18rem,1fr)]">
      <div className="min-w-0 space-y-5">
        <Section title={t('admin.center.attention')} action={<Link className={actionClass} to="/diagnostics"><Stethoscope size={16} aria-hidden />{t('admin.center.diagnostics')}</Link>}>
          {issues?.map((b,i) => <BotRow key={`${botQuery(b)}-${i}`} bot={b} />)}
          {attention?.map(taskRow)}
          {(!issues || !attention) ? hint('unknown') : !issues.length && !attention.length && (bots?.length ?
            <div className={cn(row, quiet)}><CheckCircle2 size={16} aria-hidden />{t('admin.center.clear')}</div> :
            <Link className={cn(row, actionClass)} to="/projects">{t('admin.center.onboard')}<ArrowRight size={15} /></Link>)}
        </Section>
        <Section title={t('admin.center.working')}>
          {!executing ? hint('unknown') : executing.length ? executing.map(taskRow) : hint('idle')}
        </Section>
        <Section title={t('admin.center.recent')} action={later.length > 5 && <button className={actionClass} onClick={() => setShowAll(!showAll)}>{showAll ? t('admin.center.less') : t('common.viewAll')}</button>}>
          {!activity ? hint('unknown') : later.length ? later.slice(0,showAll ? undefined : 5).map(taskRow) : hint('noRecent')}
        </Section>
      </div>
      <div className="min-w-0 space-y-5">
        <Section title={t('admin.center.service')} action={<Link className={actionClass} to="/maintenance">{t('admin.center.maintenance')}<ChevronRight size={14} /></Link>}>
          {status ? <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-3 px-5 pb-5 pt-2 text-sm">
            <dt className={quiet}>{t('dashboard.version')}</dt><dd className="text-right font-medium">{status.version || '—'}</dd>
            <dt className={quiet}>{t('dashboard.uptime')}</dt><dd className="text-right tabular-nums">{formatUptime(status.uptime_seconds)}</dd>
            <dt className={quiet}>{t('nav.projects')}</dt><dd className="text-right"><Link className={actionClass} to="/projects">{status.projects_count}<ChevronRight size={14} /></Link></dd>
          </dl> : hint('unknown')}
        </Section>
        <Section title={t('dashboard.recentSessions')} action={<Link className={actionClass} to="/chat">{t('common.viewAll')}</Link>}>
          {!sessions ? hint('unknown') : !sessions.length ? hint('noSessions') : sessions.map(s =>
            <Link to={inspectSession(s.project,s.id)} className={cn(row, interactive)} key={`${s.project}:${s.id}`}>
              <MessageSquare size={16} className="shrink-0 text-slate-500" aria-hidden />
              <div className="min-w-0 flex-1"><div className="truncate font-medium">{s.project} · {s.id}</div>
                <div className={cn('mt-1 text-xs', quiet)}>{s.platform && `${s.platform} · `}{new Date(s.updated_at).toLocaleString(i18n.language,{dateStyle:'short',timeStyle:'short'})}</div></div>
              <ChevronRight size={14} aria-hidden />
            </Link>)}
        </Section>
      </div>
    </div>
  </div>;
}
