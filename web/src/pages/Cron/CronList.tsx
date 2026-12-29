import { useEffect, useState, useCallback, useMemo, useRef } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import {
  Clock, Play, Plus, Trash2, Terminal, MessageSquare, Power,
  ChevronDown, History, Pencil,
} from 'lucide-react';
import { Button, Modal, Input, Textarea, EmptyState } from '@/components/ui';
import {
  listCronJobs, listCronSchedules, createCronJob, updateCronJob, deleteCronJob,
  triggerCronJob, getCronCapabilities, type CronJob, type CronSchedule,
} from '@/api/cron';
import RunHistory from './RunHistory';
import HistoryPreferences from './HistoryPreferences';
import { runTime } from './runDisplay.js';
import { listProjects, type ProjectSummary } from '@/api/projects';
import { listSessions } from '@/api/sessions';
import { buildScheduledSessionTargets, type ScheduledSessionTarget } from './sessionTargets.js';
import { cronModelFields, cronModelAvailability } from './modelFields.js';
import { cronBackendFields, cronBackendAvailability } from './backendFields.js';
import { cronReasoningEffortFields, cronReasoningEffortCapability } from './reasoningEffortFields.js';
import { cn } from '@/lib/utils';

const actionClass = 'inline-flex min-h-10 min-w-10 items-center justify-center rounded-lg text-gray-600 hover:bg-gray-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-accent disabled:opacity-50 dark:text-gray-300 dark:hover:bg-white/[0.08]';

const MODE_OPTIONS = ['bypassPermissions', 'acceptEdits', 'auto', 'plan', 'dontAsk'] as const;

/* ── Cron presets ── */
interface CronPreset {
  label: string;
  labelZh: string;
  expr: string;
}

const PRESETS: CronPreset[] = [
  { label: 'Every minute',  labelZh: '每分钟',     expr: '* * * * *'    },
  { label: 'Every 5 min',   labelZh: '每 5 分钟',  expr: '*/5 * * * *'  },
  { label: 'Every 15 min',  labelZh: '每 15 分钟', expr: '*/15 * * * *' },
  { label: 'Every 30 min',  labelZh: '每 30 分钟', expr: '*/30 * * * *' },
  { label: 'Every hour',    labelZh: '每小时',     expr: '0 * * * *'    },
  { label: 'Every 2 hours', labelZh: '每 2 小时',  expr: '0 */2 * * *'  },
  { label: 'Every 6 hours', labelZh: '每 6 小时',  expr: '0 */6 * * *'  },
  { label: 'Daily 6:00',    labelZh: '每天 6:00',  expr: '0 6 * * *'    },
  { label: 'Daily 9:00',    labelZh: '每天 9:00',  expr: '0 9 * * *'    },
  { label: 'Daily 12:00',   labelZh: '每天 12:00', expr: '0 12 * * *'   },
  { label: 'Daily 18:00',   labelZh: '每天 18:00', expr: '0 18 * * *'   },
  { label: 'Daily 22:00',   labelZh: '每天 22:00', expr: '0 22 * * *'   },
  { label: 'Weekdays 9:00', labelZh: '工作日 9:00',expr: '0 9 * * 1-5'  },
  { label: 'Weekly Mon 9AM',labelZh: '每周一 9:00',expr: '0 9 * * 1'    },
  { label: 'Monthly 1st',   labelZh: '每月 1 号',  expr: '0 0 1 * *'    },
];

function describeCron(expr: string, language: string): string {
  const preset = PRESETS.find(p => p.expr === expr);
  if (!preset) return expr;
  if (language.startsWith('zh')) return preset.labelZh;
  return language.startsWith('en') ? preset.label : expr;
}

/* ── Cron Schedule Picker (dropdown + custom input) ── */
const CUSTOM_VALUE = '__custom__';

function CronPicker({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  const { i18n } = useTranslation();
  const isZh = i18n.language?.startsWith('zh');
  const isPreset = PRESETS.some(p => p.expr === value);
  const [custom, setCustom] = useState(!isPreset && !!value);

  const selectValue = custom ? CUSTOM_VALUE : value;

  const handleSelect = (v: string) => {
    if (v === CUSTOM_VALUE) {
      setCustom(true);
    } else {
      setCustom(false);
      onChange(v);
    }
  };

  return (
    <div className="space-y-2">
      <div className="relative">
        <select
          value={selectValue}
          onChange={e => handleSelect(e.target.value)}
          className={cn(
            'w-full px-3 py-2 text-sm rounded-lg transition-all duration-200 appearance-none pr-8',
            'border border-gray-300/90 dark:border-white/[0.1]',
            'bg-white/90 backdrop-blur-sm dark:bg-[rgba(0,0,0,0.45)]',
            'text-gray-900 dark:text-white',
            'focus:outline-none focus:ring-2 focus:ring-accent/45 focus:border-accent',
          )}
        >
          <option value="" disabled>{isZh ? '选择执行频率' : 'Select schedule'}</option>
          {PRESETS.map(p => (
            <option key={p.expr} value={p.expr}>
              {isZh ? p.labelZh : p.label} ({p.expr})
            </option>
          ))}
          <option value={CUSTOM_VALUE}>{isZh ? '✏ 自定义表达式' : '✏ Custom expression'}</option>
        </select>
        <ChevronDown size={14} className="absolute right-2.5 top-1/2 -translate-y-1/2 text-gray-400 pointer-events-none" />
      </div>
      {custom && (
        <Input
          placeholder="0 9 * * 1-5"
          value={value}
          onChange={e => onChange(e.target.value)}
          className="font-mono text-xs"
        />
      )}
    </div>
  );
}

/* ── Select dropdown ── */
function Select({ label, value, onChange, options, placeholder }: {
  label?: string;
  value: string;
  onChange: (v: string) => void;
  options: { value: string; label: string; disabled?: boolean }[];
  placeholder?: string;
}) {
  return (
    <div className="space-y-1.5">
      {label && <label className="block text-sm font-medium text-gray-700 dark:text-gray-300">{label}</label>}
      <div className="relative">
        <select
          value={value}
          aria-label={label}
          onChange={e => onChange(e.target.value)}
          className={cn(
            'w-full px-3 py-2 text-sm rounded-lg transition-all duration-200 appearance-none pr-8',
            'border border-gray-300/90 dark:border-white/[0.1]',
            'bg-white/90 backdrop-blur-sm dark:bg-[rgba(0,0,0,0.45)]',
            'text-gray-900 dark:text-white',
            'focus:outline-none focus:ring-2 focus:ring-accent/45 focus:border-accent',
          )}
        >
          {placeholder && <option value="">{placeholder}</option>}
          {options.map(o => <option key={o.value} value={o.value} disabled={o.disabled}>{o.label}</option>)}
        </select>
        <ChevronDown size={14} className="absolute right-2.5 top-1/2 -translate-y-1/2 text-gray-400 pointer-events-none" />
      </div>
    </div>
  );
}

/* ── Toggle ── */
function Toggle({ checked, onChange, label }: { checked: boolean; onChange: (v: boolean) => void; label?: string }) {
  return (
    <label className="inline-flex items-center gap-2 cursor-pointer">
      <button
        type="button"
        role="switch"
        aria-checked={checked}
        onClick={() => onChange(!checked)}
        className={cn(
          'relative w-9 h-5 rounded-full transition-colors duration-200 shrink-0',
          checked ? 'bg-accent' : 'bg-gray-300 dark:bg-gray-600',
        )}
      >
        <span className={cn(
          'block w-3.5 h-3.5 rounded-full bg-white shadow-sm transition-transform duration-200',
          checked ? 'translate-x-[18px]' : 'translate-x-[3px]',
          'mt-[3px]',
        )} />
      </button>
      {label && <span className="text-sm text-gray-700 dark:text-gray-300">{label}</span>}
    </label>
  );
}

/* ── Job form type ── */
interface JobForm {
  project: string;
  session_key: string;
  cron_expr: string;
  prompt: string;
  exec: string;
  description: string;
  silent: boolean;
  enabled: boolean;
  mode: string;
  model: string;
  reasoning_effort: string;
  backend: string;
  session_mode: string;
  _type: 'prompt' | 'exec';
}

const emptyForm: JobForm = {
  project: '', session_key: '', cron_expr: '', prompt: '', exec: '',
  description: '', silent: false, enabled: true, mode: '', model: '', reasoning_effort: '', backend: '', session_mode: '', _type: 'prompt',
};

/* ── Main page ── */
export default function CronList() {
  const { t, i18n } = useTranslation();
  const [params, setParams] = useSearchParams();
  const selectedID = params.get('job');
  const [jobs, setJobs] = useState<CronSchedule[]>([]);
  const request = useRef<AbortController | null>(null);
  const [failed, setFailed] = useState(false);
  const [notice, setNotice] = useState('');
  const [projects, setProjects] = useState<ProjectSummary[]>([]);
  const [loading, setLoading] = useState(true);

  const [editJob, setEditJob] = useState<CronJob | null>(null);
  const [showForm, setShowForm] = useState(false);
  const [form, setForm] = useState<JobForm>({ ...emptyForm });
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState('');
  const [busy, setBusy] = useState(false);
  const [sessionTargets, setSessionTargets] = useState<ScheduledSessionTarget[]>([]);

  const [modelAvailability, setModelAvailability] = useState<string>();
  const [backendAvailability, setBackendAvailability] = useState<string>();
  const [reasoningCapability, setReasoningCapability] = useState<ReturnType<typeof cronReasoningEffortCapability>>({ state: undefined, values: [] });
  const isEdit = !!editJob;
  const modelUnsupported = form._type === 'prompt' && !!form.model.trim() && modelAvailability === 'unavailable';
  const reasoningUnsupported = form._type === 'prompt' && !!form.reasoning_effort.trim()
    && reasoningCapability.state === 'unavailable'
    && (!editJob || form.project !== editJob.project || form.reasoning_effort !== (editJob.reasoning_effort || ''));
  const backendUnsupported = form._type === 'prompt' && !!form.backend
    && backendAvailability === 'unavailable'
    && (!editJob || form.project !== editJob.project || form.backend !== (editJob.backend || ''));
  const backendOptions = ['exec', 'app_server'].map(value => ({ value, label: value }));
  if (form.backend && !backendOptions.some(option => option.value === form.backend)) {
    backendOptions.unshift({ value: form.backend, label: form.backend });
  }
  const reasoningOptions = reasoningCapability.values.map(value => ({ value, label: value }));
  if (form.reasoning_effort && !reasoningCapability.values.includes(form.reasoning_effort)) {
    reasoningOptions.unshift({ value: form.reasoning_effort, label: form.reasoning_effort });
  }

  useEffect(() => {
    setModelAvailability(undefined);
    setBackendAvailability(undefined);
    setReasoningCapability({ state: undefined, values: [] });
    if (!form.project) return;
    let cancelled = false;
    getCronCapabilities(form.project).then(manifest => {
      if (!cancelled) {
        setModelAvailability(cronModelAvailability(manifest));
        setBackendAvailability(cronBackendAvailability(manifest));
        setReasoningCapability(cronReasoningEffortCapability(manifest));
      }
    }).catch(() => { /* Save-time validation remains authoritative when discovery fails. */ });
    return () => { cancelled = true; };
  }, [form.project]);

  const projectOptions = useMemo(
    () => projects.map(p => ({ value: p.name, label: p.name })),
    [projects],
  );

  useEffect(() => {
    if (!form.project) { setSessionTargets([]); return; }
    let cancelled = false;
    listSessions(form.project).then(data => {
      if (cancelled) return;
      setSessionTargets(buildScheduledSessionTargets(data.sessions || []));
    }).catch(() => { if (!cancelled) setSessionTargets([]); });
    return () => { cancelled = true; };
  }, [form.project]);

  const fetchData = useCallback(async () => {
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setLoading(true);
    setFailed(false);
    try {
      const [cronData, projData] = await Promise.all([listCronSchedules(controller.signal), listProjects()]);
      if (controller.signal.aborted) return;
      setJobs(cronData.jobs || []);
      setProjects(projData.projects || []);
    } catch {
      if (!controller.signal.aborted) setFailed(true);
    } finally {
      if (!controller.signal.aborted) setLoading(false);
    }
  }, []);

  useEffect(() => {
    fetchData();
    const handler = () => fetchData();
    window.addEventListener('cc:refresh', handler);
    return () => {
      request.current?.abort();
      window.removeEventListener('cc:refresh', handler);
    };
  }, [fetchData]);

  const openAdd = () => {
    setSaveError('');
    setEditJob(null);
    setForm({ ...emptyForm });
    setShowForm(true);
  };

  const openEdit = (job: CronJob) => {
    setSaveError('');
    setEditJob(job);
    setForm({
      project: job.project,
      session_key: job.session_key,
      cron_expr: job.cron_expr,
      prompt: job.prompt,
      exec: job.exec || '',
      description: job.description,
      silent: !!job.silent,
      enabled: job.enabled,
      mode: job.mode || '',
      model: job.model || '',
      reasoning_effort: job.reasoning_effort || '',
      backend: job.backend || '',
      session_mode: job.session_mode || '',
      _type: job.exec ? 'exec' : 'prompt',
    });
    setShowForm(true);
  };

  const handleSave = async () => {
    if (modelUnsupported || reasoningUnsupported || backendUnsupported) return;
    setSaving(true);
    setSaveError('');
    const activePrompt = form._type === 'prompt' ? form.prompt : '';
    const activeExec   = form._type === 'exec'   ? form.exec   : '';
    try {
      const modelFields = cronModelFields(form._type, form.model, editJob || undefined);
      const reasoningFields = cronReasoningEffortFields(form._type, form.reasoning_effort, editJob || undefined);
      const backendFields = cronBackendFields(form._type, form.backend, editJob || undefined);
      if (isEdit && editJob) {
        const updates: Record<string, any> = { ...modelFields, ...reasoningFields, ...backendFields };
        if (form.cron_expr !== editJob.cron_expr) updates.cron_expr = form.cron_expr;
        if (form.description !== editJob.description) updates.description = form.description;
        if (activePrompt !== editJob.prompt) updates.prompt = activePrompt;
        if (activeExec !== editJob.exec) updates.exec = activeExec;
        if (form.project !== editJob.project) updates.project = form.project;
        if (form.session_key !== editJob.session_key) updates.session_key = form.session_key;
        if (form.silent !== !!editJob.silent) updates.silent = form.silent;
        if (form.enabled !== editJob.enabled) updates.enabled = form.enabled;
        if ((form.mode || '') !== (editJob.mode || '')) updates.mode = form.mode;
        if (form.session_mode !== (editJob.session_mode || '')) updates.session_mode = form.session_mode;
        if (Object.keys(updates).length > 0) {
          await updateCronJob(editJob.id, updates);
        }
      } else {
        const body: any = { ...form, prompt: activePrompt, exec: activeExec };
        delete body._type;
        delete body.model;
        delete body.reasoning_effort;
        delete body.backend;
        Object.assign(body, modelFields, reasoningFields, backendFields);
        if (!body.prompt) delete body.prompt;
        if (!body.exec) delete body.exec;
        await createCronJob(body);
      }
      setShowForm(false);
      fetchData();
    } catch (error) {
      const key = error instanceof Error ? error.message : '';
      setSaveError(['cron.modelPromptOnly', 'cron.reasoningEffortPromptOnly', 'cron.backendPromptOnly'].includes(key) ? key : 'admin.runs.actionError');
    } finally {
      setSaving(false);
    }
  };

  const selectJob = (id?: string) => {
    const next = new URLSearchParams(params);
    if (id) next.set('job', id);
    else next.delete('job');
    setParams(next);
  };

  const perform = async (job: CronSchedule, action: 'edit' | 'delete' | 'toggle' | 'trigger') => {
    if (busy) return;
    if (action === 'delete' && !window.confirm(t('common.confirmDelete'))) return;
    if (action === 'trigger' && !window.confirm(t('admin.runs.confirmTrigger', { name: job.description || job.id }))) return;
    setBusy(true);
    setNotice('');
    try {
      if (action === 'edit') {
        // Only the explicit editor needs the private task definition.
        const { jobs: definitions } = await listCronJobs(job.project);
        const detail = definitions?.find(item => item.id === job.id && item.project === job.project);
        if (detail) openEdit(detail);
        else setNotice('missing');
        return;
      }
      if (action === 'delete') {
        await deleteCronJob(job.id);
        if (selectedID === job.id) selectJob();
      } else if (action === 'toggle') {
        await updateCronJob(job.id, { enabled: !job.enabled });
      } else {
        await triggerCronJob(job.id);
        setNotice('submitted');
      }
      await fetchData();
    } catch {
      setNotice(action === 'trigger' ? 'uncertain' : 'actionError');
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="min-w-0 space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 className="text-xl font-semibold text-gray-900 dark:text-white">{t('cron.title')}</h2>
        <div className="flex flex-wrap gap-2">
          <HistoryPreferences />
          <Button onClick={openAdd} disabled={busy || loading || failed}><Plus size={16} aria-hidden /> {t('cron.add')}</Button>
        </div>
      </div>
      {notice && <p role="status" className="text-sm">{t(`admin.runs.${notice}`)}</p>}
      {loading && !jobs.length && (
        <div role="status" className="space-y-3">
          <span className="sr-only">{t('common.loading')}</span>
          {[0, 1].map(i => <div key={i} className="h-24 rounded-xl bg-gray-200 dark:bg-white/[0.06] motion-safe:animate-pulse" />)}
        </div>
      )}
      {failed && (
        <div role="alert" className="flex flex-wrap items-center gap-3 text-sm">
          {t('admin.runs.listError')}
          <Button variant="secondary" onClick={() => void fetchData()}>{t('admin.runs.reload')}</Button>
        </div>
      )}
      {!loading && !failed && selectedID && !jobs.some(job => job.id === selectedID) && (
        <p role="status" className="text-sm">{t('admin.runs.missing')}</p>
      )}
      {!loading && !failed && !jobs.length && <EmptyState message={t('cron.noJobs')} icon={Clock} />}
      {jobs.length > 0 && (
        <ul aria-busy={loading || busy} className="min-w-0 divide-y divide-gray-200 rounded-xl border border-gray-200 bg-white dark:divide-white/10 dark:border-white/10 dark:bg-white/[0.02]">
          {jobs.map(job => {
            const expanded = job.id === selectedID;
            const name = job.description || job.id;
            const toggle = job.enabled ? t('admin.runs.disable') : t('admin.runs.enable');
            const next = job.enabled ? runTime(job.next_run, i18n.language) : '';
            const disabled = busy || loading || failed;
            return (
              <li key={job.id} className="min-w-0 [overflow-wrap:anywhere]">
                <div className="grid min-w-0 gap-3 p-4 sm:grid-cols-2 sm:items-center sm:gap-4 sm:px-6 xl:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto]">
                  <div className="min-w-0 space-y-1">
                    <h3 className="flex items-center gap-2 font-medium text-gray-900 dark:text-white">
                      {job.shell ? <Terminal size={16} aria-hidden className="shrink-0" /> : <MessageSquare size={16} aria-hidden className="shrink-0" />}
                      {name}
                    </h3>
                    <p className="text-sm text-gray-600 dark:text-gray-300">
                      {job.project} · {describeCron(job.cron_expr, i18n.language)}
                      {job.mute ? ` · ${t('admin.runs.status.muted')}` : job.silent && ` · ${t('cron.silent')}`}
                    </p>
                    {!job.shell && (job.model || job.backend || job.reasoning_effort) && (
                      <p className="text-xs text-gray-600 dark:text-gray-400">
                        {[job.model, job.backend, job.reasoning_effort || t('cron.reasoningEffortInherit')].filter(Boolean).join(' · ')}
                      </p>
                    )}
                  </div>
                  <div className="min-w-0 space-y-1 text-sm tabular-nums">
                    <p className="flex flex-wrap items-baseline gap-x-2">
                      <span className="text-gray-600 dark:text-gray-400">{t('admin.runs.next')}</span>
                      {next
                        ? <time dateTime={job.next_run}>{next}</time>
                        : <span>{job.enabled ? t('admin.runs.unscheduled') : t('admin.runs.paused')}</span>}
                    </p>
                    <p className="flex flex-wrap items-baseline gap-x-2 text-xs text-gray-600 dark:text-gray-400">
                      <span>{t('cron.lastRun')}</span>
                      <span>{runTime(job.last_run, i18n.language) || t('admin.runs.never')}</span>
                      {job.last_failed && <span className="text-red-700 dark:text-red-400">{t('admin.runs.scheduler')}: {t('admin.runs.status.failed')}</span>}
                    </p>
                  </div>
                  <div role="group" aria-label={name} className="flex flex-wrap items-center gap-1 sm:col-span-2 sm:justify-end xl:col-span-1">
                    <button type="button" aria-expanded={expanded} onClick={() => selectJob(expanded ? undefined : job.id)}
                      className={cn(actionClass, 'gap-2 px-2 text-sm font-medium', expanded && 'bg-gray-100 dark:bg-white/[0.08]')}>
                      <History size={16} aria-hidden />{t('admin.runs.title')}
                    </button>
                    <button type="button" className={actionClass} title={t('cron.editJob')} aria-label={t('cron.editJob')} disabled={disabled} onClick={() => void perform(job, 'edit')}>
                      <Pencil size={16} aria-hidden />
                    </button>
                    <button type="button" className={actionClass} title={t('cron.trigger')} aria-label={t('cron.trigger')} disabled={disabled} onClick={() => void perform(job, 'trigger')}>
                      <Play size={16} aria-hidden />
                    </button>
                    <button type="button" className={actionClass} title={toggle} aria-label={toggle} disabled={disabled} onClick={() => void perform(job, 'toggle')}>
                      <Power size={16} aria-hidden className={job.enabled ? 'text-emerald-700 dark:text-emerald-400' : ''} />
                    </button>
                    <button type="button" className={actionClass} title={t('cron.delete')} aria-label={t('cron.delete')} disabled={disabled} onClick={() => void perform(job, 'delete')}>
                      <Trash2 size={16} aria-hidden className="text-red-700 dark:text-red-400" />
                    </button>
                  </div>
                </div>
                {expanded && <RunHistory key={job.project} job={job} onRefresh={fetchData} />}
              </li>
            );
          })}
        </ul>
      )}

      {/* Add / Edit modal */}
      <Modal
        open={showForm}
        onClose={() => setShowForm(false)}
        title={isEdit ? t('cron.editJob') : t('cron.add')}
        className="max-w-xl max-h-[calc(100dvh-2rem)] overflow-y-auto"
      >
        <div className="space-y-4">
          <Select
            label={t('cron.project')}
            value={form.project}
            onChange={v => setForm({ ...form, project: v })}
            options={projectOptions}
            placeholder={t('cron.selectProject')}
          />

          <div>
            <label className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1.5">
              {t('cron.schedule')}
            </label>
            <CronPicker value={form.cron_expr} onChange={v => setForm({ ...form, cron_expr: v })} />
          </div>

          <Input
            label={t('cron.description')}
            value={form.description}
            onChange={e => setForm({ ...form, description: e.target.value })}
            placeholder={t('cron.descPlaceholder')}
          />

          {/* Task type: prompt or exec, mutually exclusive */}
          <div>
            <label className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1.5">
              {t('cron.taskType')}
            </label>
            <div className="flex gap-2">
              <button
                type="button"
                onClick={() => setForm({ ...form, _type: 'prompt' as const })}
                className={cn(
                  'flex-1 flex items-center justify-center gap-1.5 py-2 rounded-lg text-sm font-medium transition-all',
                  form._type === 'prompt'
                    ? 'bg-accent/15 text-accent ring-1 ring-accent/30'
                    : 'bg-gray-50 dark:bg-white/[0.04] text-gray-500 dark:text-gray-400 hover:bg-gray-100 dark:hover:bg-white/[0.08]',
                )}
              >
                <MessageSquare size={14} /> {t('cron.prompt')}
              </button>
              <button
                type="button"
                onClick={() => setForm({ ...form, _type: 'exec' as const, model: '', reasoning_effort: '', backend: '' })}
                className={cn(
                  'flex-1 flex items-center justify-center gap-1.5 py-2 rounded-lg text-sm font-medium transition-all',
                  form._type === 'exec'
                    ? 'bg-amber-500/15 text-amber-600 dark:text-amber-400 ring-1 ring-amber-500/30'
                    : 'bg-gray-50 dark:bg-white/[0.04] text-gray-500 dark:text-gray-400 hover:bg-gray-100 dark:hover:bg-white/[0.08]',
                )}
              >
                <Terminal size={14} /> {t('cron.exec')}
              </button>
            </div>
          </div>

          {form._type === 'prompt' ? (
            <Textarea
              label={t('cron.prompt')}
              value={form.prompt}
              onChange={e => setForm({ ...form, prompt: e.target.value })}
              rows={3}
              placeholder={t('cron.promptPlaceholder')}
            />
          ) : (
            <Input
              label={t('cron.exec')}
              value={form.exec}
              onChange={e => setForm({ ...form, exec: e.target.value })}
              placeholder="npm run report"
            />
          )}

          {form._type === 'prompt' && (
            <div>
              <Input
                label={t('cron.model')}
                value={form.model}
                onChange={e => setForm({ ...form, model: e.target.value })}
                placeholder={t('cron.modelInherit')}
              />
              <p className="mt-1.5 text-xs text-gray-500 dark:text-gray-400">{t('cron.modelHint')}</p>
              {modelAvailability === 'unavailable' && <p className="mt-1.5 text-xs text-amber-600 dark:text-amber-400">{t('cron.modelUnsupported')}</p>}
            </div>
          )}

          {form._type === 'prompt' && (
            <div>
              <Select
                label={t('cron.backend')}
                value={form.backend}
                onChange={backend => setForm({ ...form, backend, session_mode: backend ? 'new_per_run' : form.session_mode })}
                options={backendOptions}
                placeholder={t('cron.backendInherit')}
              />
              <p className="mt-1.5 text-xs text-gray-500 dark:text-gray-400">{t('cron.backendHint')}</p>
              {backendAvailability === 'unavailable' && <p className="mt-1.5 text-xs text-amber-600 dark:text-amber-400">{t('cron.backendUnsupported')}</p>}
            </div>
          )}

          {form._type === 'prompt' && (
            <div>
              {reasoningCapability.values.length > 0 ? (
                <Select
                  label={t('cron.reasoningEffort')}
                  value={form.reasoning_effort}
                  onChange={value => setForm({ ...form, reasoning_effort: value })}
                  options={reasoningOptions}
                  placeholder={t('cron.reasoningEffortInherit')}
                />
              ) : (
                <Input
                  label={t('cron.reasoningEffort')}
                  value={form.reasoning_effort}
                  onChange={e => setForm({ ...form, reasoning_effort: e.target.value })}
                  placeholder={t('cron.reasoningEffortInherit')}
                />
              )}
              <p className="mt-1.5 text-xs text-gray-500 dark:text-gray-400">{t('cron.reasoningEffortHint')}</p>
              {reasoningCapability.state === 'unavailable' && <p className="mt-1.5 text-xs text-amber-600 dark:text-amber-400">{t('cron.reasoningEffortUnsupported')}</p>}
            </div>
          )}

          <Select
            label={t('cron.sessionKey')}
            value={form.session_key}
            onChange={v => setForm({ ...form, session_key: v })}
            options={sessionTargets.map(target => ({
              value: target.key,
              label: target.supported ? target.key : `${target.key} — ${t('cron.sessionNotSchedulable')}`,
              disabled: !target.supported,
            }))}
            placeholder={t('cron.selectSessionKey')}
          />
          {sessionTargets.some(target => !target.supported) && (
            <p className="text-xs text-amber-600 dark:text-amber-400">
              {t('cron.sessionNotSchedulableHint')}
            </p>
          )}

          <Select
            label={t('cron.mode')}
            value={form.mode}
            onChange={v => setForm({ ...form, mode: v })}
            options={MODE_OPTIONS.map(m => ({ value: m, label: m }))}
            placeholder={t('cron.modeDefault')}
          />

          <div className="flex items-center gap-6 pt-1">
            <Toggle checked={form.enabled} onChange={v => setForm({ ...form, enabled: v })} label={t('cron.enabled')} />
            <Toggle checked={form.silent} onChange={v => setForm({ ...form, silent: v })} label={t('cron.silent')} />
          </div>

          {saveError && <p role="alert" className="text-sm text-red-700 dark:text-red-400">{t(saveError)}</p>}
          <div className="flex justify-end gap-2 pt-3 border-t border-gray-100 dark:border-white/[0.06]">
            <Button variant="secondary" onClick={() => setShowForm(false)}>{t('common.cancel')}</Button>
            <Button onClick={handleSave} loading={saving} disabled={modelUnsupported || reasoningUnsupported || backendUnsupported}>
              {isEdit ? t('common.save') : t('cron.add')}
            </Button>
          </div>
        </div>
      </Modal>
    </div>
  );
}
