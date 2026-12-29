import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, useSearchParams } from 'react-router-dom';
import { Bot as BotIcon, RefreshCw, ShieldCheck, TriangleAlert } from 'lucide-react';
import { Button } from '@/components/ui';
import { readAccess, saveAccess, type AccessBot, type AccessProject, type AccessSnapshot } from '@/api/access';
import { listBots, type Bot } from '@/api/bots';
import { accessChanges, accessDraft, resolveScope, validIDs, validSnapshot, validUsers, type AccessDraft } from './accessModel';
import { CommandList, IdentityList, Roles, errorText, hint, selectClass, warning } from './AccessFields';
import ReviewChanges from './ReviewChanges';

const panel = 'min-w-0 space-y-4 rounded-xl border border-gray-200 bg-white p-4 dark:border-white/10 dark:bg-white/[0.03] sm:p-6';
const sectionTitle = 'flex items-center gap-2 text-lg font-semibold';
const title = 'text-2xl font-semibold tracking-tight';

function botLabel(project: string, bot: AccessBot, directory: Bot[]) {
  const matches = directory.filter(b => b.configured && b.project === project && b.platform === bot.type && b.binding_fingerprint === bot.binding_fingerprint);
  const verified = matches.length === 1 && !!bot.binding_fingerprint ? matches[0] : null;
  return [verified?.name, bot.type, verified?.app_id || bot.binding_fingerprint.slice(0, 12)].filter(Boolean).join(' · ');
}

export default function AccessPage() {
  const { t } = useTranslation();
  const [query, setQuery] = useSearchParams();
  const [snapshot, setSnapshot] = useState<AccessSnapshot>();
  const [directory, setDirectory] = useState<Bot[]>([]);
  const [failed, setFailed] = useState('');
  const [attempt, setAttempt] = useState(0);
  const [dirty, setDirty] = useState(false);
  const [savedTarget, setSavedTarget] = useState('');
  const reload = () => { setSavedTarget(''); setDirty(false); setSnapshot(undefined); setFailed(''); setAttempt(n => n + 1); };

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    const timer = window.setTimeout(() => { controller.abort(); setFailed('access_unavailable'); }, 15000);
    readAccess(signal).then(value => {
      if (signal.aborted) return;
      if (validSnapshot(value)) setSnapshot(value);
      else setFailed('access_unavailable');
    })
      .catch(error => {
        if (!signal.aborted) setFailed(error instanceof Error && error.message === 'access_layout' ? 'access_layout' : 'access_unavailable');
      })
      .finally(() => window.clearTimeout(timer));
    // Optional display names only. No remote profile lookup and no dependence
    // on the bot directory for the authoritative access target or its ACLs.
    listBots(signal).then(({ bots }) => { if (!signal.aborted && Array.isArray(bots)) setDirectory(bots); })
      .catch(() => { if (!signal.aborted) setDirectory([]); });
    return () => { controller.abort(); window.clearTimeout(timer); };
  }, [attempt]);

  // A shell refresh may follow input before passive effects run. Update the
  // guard during the same commit as the field and selector states.
  useLayoutEffect(() => {
    const refresh = () => { if (!dirty) reload(); };
    const leave = (event: BeforeUnloadEvent) => { if (dirty) event.preventDefault(); };
    window.addEventListener('cc:refresh', refresh);
    window.addEventListener('beforeunload', leave);
    return () => { window.removeEventListener('cc:refresh', refresh); window.removeEventListener('beforeunload', leave); };
  }, [dirty]);

  const projects = snapshot?.projects ?? [];
  const { project, bot, stale } = resolveScope(projects, query);
  const editorKey = JSON.stringify([snapshot?.revision, query.toString()]);
  useLayoutEffect(() => { setDirty(false); }, [editorKey]);
  const selectBot = (key: string) => {
    const selected = project?.bots.find(b => `${b.type}:${b.binding_fingerprint}` === key);
    if (project) setQuery({ project: project.name, ...(selected ? { platform: selected.type, bot: selected.binding_fingerprint } : {}) });
  };
  const a = useTranslation('translation', { keyPrefix: 'admin.access' }).t;
  return (
    <div className="mx-auto max-w-4xl space-y-5 pb-4 text-gray-900 dark:text-gray-100">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h1 className={title}>{t('admin.access.title')}</h1>
        <Button variant="secondary" onClick={reload} disabled={dirty || (!snapshot && !failed)}>
          <RefreshCw size={15} aria-hidden />{failed ? t('setup.retry') : a('refresh')}
        </Button>
      </div>
      {failed ? <p role="alert" className={errorText}>{a(`errors.${failed}`)}</p> : !snapshot ? (
        <div role="status" className="space-y-3 motion-safe:animate-pulse">
          <span className="sr-only">{t('common.loading')}</span>
          <div className="h-10 rounded-lg bg-gray-200 dark:bg-white/10" /><div className="h-36 rounded-xl bg-gray-200 dark:bg-white/10" />
        </div>
      ) : !projects.length ? (
        <div className={panel}><p>{t('projects.noProjects')}</p><Link className="inline-block text-accent-dim underline dark:text-accent" to="/projects">{t('nav.projects')}</Link></div>
      ) : <>
        <p className={hint}>{a('savedOnly')}</p>
        <div className="grid min-w-0 gap-3 sm:grid-cols-2">
          <label className="min-w-0 text-sm font-medium">{a('project')}
            <select className={selectClass} value={project?.name || ''} disabled={dirty} onChange={e => setQuery({ project: e.target.value })}>
              <option value="" disabled>{a('selectProject')}</option>
              {projects.map((p, i) => <option key={i} value={p.name} disabled={!p.name || projects.filter(q => q.name === p.name).length !== 1}>{p.name}</option>)}
            </select>
          </label>
          <label className="min-w-0 text-sm font-medium">{a('bot')}
            <select className={selectClass} value={bot ? `${bot.type}:${bot.binding_fingerprint}` : ''}
              disabled={dirty || !project?.bots.length} onChange={e => selectBot(e.target.value)}>
              <option value="" disabled>{project && !project.bots.length ? a('noBots') : a('selectBot')}</option>
              {project?.bots.map((b, i) => <option key={i} value={`${b.type}:${b.binding_fingerprint}`}
                disabled={!b.binding_fingerprint || project.bots.filter(other => b.type === other.type && b.binding_fingerprint === other.binding_fingerprint).length !== 1}>
                {botLabel(project.name, b, directory)}
              </option>)}
            </select>
          </label>
        </div>
        {stale && <div className="flex flex-wrap items-center gap-3"><p className={errorText} role="alert">{a('errors.access_binding')}</p>
          <Button variant="secondary" onClick={() => setQuery({})}>{a('resetTarget')}</Button></div>}
        {project && !stale && <AccessEditor key={editorKey} project={project} bot={bot} snapshot={snapshot}
          label={bot ? botLabel(project.name, bot, directory) : ''} onDirty={setDirty} reload={reload}
          saved={savedTarget === editorKey} onSave={result => {
            setSavedTarget(JSON.stringify([result.revision, query.toString()]));
            setSnapshot(result);
          }} />}
      </>}
    </div>
  );
}

interface EditorProps {
  project: AccessProject; bot?: AccessBot; label: string; snapshot: AccessSnapshot; saved: boolean;
  onDirty: (dirty: boolean) => void; onSave: (s: AccessSnapshot) => void; reload: () => void;
}

function AccessEditor({ project, bot, label, snapshot, saved, onDirty, onSave, reload }: EditorProps) {
  const { t } = useTranslation('translation', { keyPrefix: 'admin.access' });
  const [draft, setDraft] = useState(() => accessDraft(project, bot));
  const [review, setReview] = useState(false);
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState('');
  const [reset, setReset] = useState(0);
  const live = useRef(true);
  useEffect(() => { live.current = true; return () => { live.current = false; }; }, []);
  const changes = accessChanges(snapshot.revision, project, bot, draft);
  const { fields, initial, risks, patch } = changes;
  // Text that hasn't been added yet must not disappear on refresh, target
  // switch or a save of another field.
  const [pending, setPending] = useState<Record<string, string>>({});
  const inputFor = (id: string): [string, (value: string) => void] => [
    pending[id] ?? '', value => setPending(current => ({ ...current, [id]: value })),
  ];
  const unfinished = Object.values(pending).some(value => value.trim());
  const dirty = unfinished || fields.length > 0;
  const lastAdmin = fields.includes('admin_from') && initial.admin_from.length > 0 && !draft.admin_from.length;
  const invalid = unfinished || lastAdmin || fields.some(key => {
    if (key === 'users') return !validUsers(draft.users);
    if (key === 'allow_from' || key === 'allow_chat' || key === 'admin_from') return !validIDs(draft[key], key === 'allow_chat');
    return false;
  });
  useLayoutEffect(() => { onDirty(dirty); }, [dirty, onDirty]);
  const change = (values: Partial<AccessDraft>) => { setDraft(prev => ({ ...prev, ...values })); setFailure(''); };
  const save = async () => {
    if (saving || invalid || !dirty) return;
    setSaving(true);
    const controller = new AbortController();
    const timeout = window.setTimeout(() => controller.abort(), 15000);
    try {
      const result = await saveAccess({ ...patch, confirm_risks: risks }, controller.signal);
      if (!validSnapshot(result, patch)) throw new Error('save');
      if (live.current) onSave(result);
    } catch (e) {
      if (live.current) {
        setFailure(e instanceof Error && /^access_(conflict|binding|layout|invalid|roles|last_admin|confirmation)$/.test(e.message) ? e.message : 'save');
        setSaving(false);
      }
    } finally {
      window.clearTimeout(timeout);
    }
  };
  return (
    <>
      {project.restart_required ? <p role="status" className={warning}>{t('pendingRestart')}</p>
        : project.reload_required && !saved && <p role="status" className={hint}>{t('savedReload')}</p>}
      {bot ? <fieldset key={`bot-${reset}`} disabled={!bot.editable} className={panel}>
        <div className="space-y-1">
          <h2 className={sectionTitle}><BotIcon size={20} aria-hidden />{t('botScope')}</h2>
          <p className="break-all text-sm font-medium">{label}</p>
          <p className={hint}>{t('botHint')} {bot.group_only && t('groupOnly')}</p>
          {!bot.editable && <p className={warning}>{t('locked')}</p>}
        </div>
        <div className="grid min-w-0 gap-6 md:grid-cols-2">
          <IdentityList kind="allow_from" value={draft.allow_from} onChange={allow_from => change({ allow_from })} />
          <IdentityList kind="allow_chat" value={draft.allow_chat} onChange={allow_chat => change({ allow_chat })} />
        </div>
      </fieldset> : <p className={hint}>{project.bots.length ? t('selectBot') : t('noBots')}</p>}
      <fieldset key={`project-${reset}`} disabled={!project.editable} className={panel}>
        <div className="space-y-1">
          <h2 className={sectionTitle}><ShieldCheck size={20} aria-hidden />{t('projectScope')}</h2>
          <p className={`${hint} break-words`}>{t('projectHint', { project: project.name })}</p>
          {!project.editable && <p className={warning}>{t('locked')}</p>}
        </div>
        <p className={hint}>{t('adminHint')}</p>
        <IdentityList kind="admin_from" value={draft.admin_from} onChange={admin_from => change({ admin_from })} />
        {lastAdmin && <p role="alert" className={errorText}>{t('errors.access_last_admin')}</p>}
        <CommandList commands={snapshot.commands} input={inputFor('project')} value={draft.disabled_commands} onChange={disabled_commands => change({ disabled_commands })} />
        <fieldset className="min-w-0 space-y-2">
          <legend className="font-medium">{t('mode')}</legend>
          {!project.modes?.includes(draft.mode) && <p className={warning}>{draft.mode || t('locked')}</p>}
          {project.modes?.map(mode => (
            <label key={mode} className="flex min-h-10 cursor-pointer items-start gap-3 rounded-lg py-1 text-sm hover:bg-gray-100 dark:hover:bg-white/5">
              <input type="radio" className="mt-1 h-4 w-4 shrink-0 accent-accent-dim dark:accent-accent" name="access-mode" checked={draft.mode === mode}
                onChange={() => change({ mode })} />
              <span><span className="block font-medium">{t(`modes.${mode}`)}</span>
                <span className={mode === 'yolo' ? warning : hint}>{t(`modeInfo.${mode === 'auto-edit' ? 'full-auto' : mode}`)}</span></span>
            </label>
          ))}
        </fieldset>
        <Roles commands={snapshot.commands} inputFor={inputFor} value={draft.users} onChange={users => change({ users })} />
      </fieldset>
      <div className="sticky bottom-0 flex flex-wrap items-center justify-between gap-3 border-t border-gray-200 bg-slate-50 py-3 dark:border-white/10 dark:bg-[#101114]">
        {dirty ? <p className={`${invalid ? errorText : warning} flex items-center gap-2`}><TriangleAlert size={16} aria-hidden />{t(unfinished ? 'unfinished' : invalid ? 'invalid' : 'unsaved')}</p>
          : <p role="status" className={hint}>{saved && t(snapshot.restart_required ? 'savedRestart' : 'savedReload')}</p>}
        <div className="flex flex-wrap gap-2">
          {dirty && <Button variant="secondary" onClick={() => { setDraft(initial); setPending({}); setReset(n => n + 1); setFailure(''); }}>{t('discard')}</Button>}
          <Button disabled={!dirty || invalid} onClick={() => setReview(true)}>{t('review')}</Button>
        </div>
      </div>
      {review && <ReviewChanges changes={changes} draft={draft} label={label} pendingRestart={project.restart_required} saving={saving} failure={failure}
        cancel={() => { setReview(false); setFailure(''); }} save={save} reload={reload} />}
    </>
  );
}
