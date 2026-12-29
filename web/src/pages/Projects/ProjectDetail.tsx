import { useEffect, useState, useCallback, useRef } from 'react';
import { useTranslation } from 'react-i18next';
import { useParams, Link, useNavigate } from 'react-router-dom';
import {
  ArrowLeft, Plug, Heart, Settings, Layers, Zap, Pause, Play,
  Trash2, Plus, Clock, ExternalLink, Link2, SearchCheck, ShieldAlert,
} from 'lucide-react';
import { Card, Badge, Button, Input, Modal, EmptyState } from '@/components/ui';
import { getProject, updateProject, deleteProject, type ProjectDetail as ProjectDetailType } from '@/api/projects';
import type { FeishuSetupSaveResponse } from '@/api/setup';
import { listProviders, addProvider, removeProvider, activateProvider, type Provider, listGlobalProviders, type GlobalProvider, saveProviderRefs } from '@/api/providers';
import { getHeartbeat, pauseHeartbeat, resumeHeartbeat, triggerHeartbeat, setHeartbeatInterval, type HeartbeatStatus } from '@/api/heartbeat';
import { ApiError } from '@/api/client';
import { listBots, type Bot } from '@/api/bots';
import { botName, botQuery, botState } from '../Bots/model';
import { formatTime, cn } from '@/lib/utils';
import PlatformSetupQR, { type PlatformSetupCompletion } from './PlatformSetupQR';
import { projectPatch } from './projectSettings';

type Tab = 'overview' | 'providers' | 'heartbeat' | 'settings';

export default function ProjectDetail() {
  const { t } = useTranslation();
  const { name } = useParams<{ name: string }>();
  const [tab, setTab] = useState<Tab>('overview');
  const [project, setProject] = useState<ProjectDetailType | null>(null);
  const [providers, setProviders] = useState<Provider[]>([]);
  const [heartbeat, setHeartbeatState] = useState<HeartbeatStatus | null>(null);
  const [loading, setLoading] = useState(true);

  // Settings form
  const [directory, setDirectory] = useState<Bot[]>();
  const [notice, setNotice] = useState('');
  const [failed, setFailed] = useState(false);
  const latest = useRef(0);
  const [workDir, setWorkDir] = useState('');
  const [replyFooter, setReplyFooter] = useState(true);
  const [injectSender, setInjectSender] = useState(false);
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState('');

  // Global providers & refs
  const [globalProviders, setGlobalProviders] = useState<GlobalProvider[]>([]);
  const [providerRefs, setProviderRefs] = useState<string[]>([]);

  // Add provider modal
  const [showAddProvider, setShowAddProvider] = useState(false);
  const [addMode, setAddMode] = useState<'pick' | 'custom'>('pick');
  const [newProvider, setNewProvider] = useState({ name: '', api_key: '', base_url: '', model: '' });

  // Interval modal
  const [showInterval, setShowInterval] = useState(false);
  const [newInterval, setNewInterval] = useState('30');

  // Add platform
  const [showAddPlatform, setShowAddPlatform] = useState(false);
  const [pendingPlatformSaved, setPendingPlatformSaved] = useState<FeishuSetupSaveResponse | null>(null);
  const [resumePlatformSaved, setResumePlatformSaved] = useState<FeishuSetupSaveResponse | null>(null);
  const [savingPlatformSetup, setSavingPlatformSetup] = useState(false);

  // Delete project
  const navigate = useNavigate();
  const [showDeleteConfirm, setShowDeleteConfirm] = useState(false);
  const [deleting, setDeleting] = useState(false);

  const handleDeleteProject = async () => {
    if (!name) return;
    setDeleting(true);
    try {
      const res = await deleteProject(name);
      setShowDeleteConfirm(false);
      navigate(res.restart_required ? `/maintenance?reason=removed&project=${encodeURIComponent(name)}` : '/projects');
    } catch {
      setShowDeleteConfirm(false);
      setSaveError('saveFailed');
    } finally {
      setDeleting(false);
    }
  };

  const fetchAll = useCallback(async () => {
    if (!name) return;
    const request = ++latest.current;
    try {
      setLoading(true);
      const [proj, provs, hb, gp, bots] = await Promise.allSettled([
        getProject(name),
        listProviders(name),
        getHeartbeat(name),
        listGlobalProviders(),
        listBots(),
      ]);
      if (latest.current !== request) return;
      setDirectory(bots.status === 'fulfilled' && Array.isArray(bots.value?.bots) ? bots.value.bots.filter(b => b.project === name) : undefined);
      const loaded = proj.status === 'fulfilled' && proj.value?.name === name;
      setFailed(!loaded);
      if (loaded) {
        setProject(proj.value);
        setWorkDir(proj.value.work_dir || '');
        setReplyFooter(proj.value.reply_footer !== false);
        setInjectSender(proj.value.inject_sender === true);
        setProviderRefs(proj.value.provider_refs || []);
        setSaveError('');
      } else {
        setProject(null);
      }
      if (provs.status === 'fulfilled') {
        setProviders(provs.value.providers || []);
      }
      if (hb.status === 'fulfilled') {
        const hbVal = hb.value;
        setHeartbeatState(hbVal?.enabled ? hbVal : null);
      }
      if (gp.status === 'fulfilled') {
        setGlobalProviders(gp.value.providers || []);
      }
      return loaded ? proj.value : undefined;
    } finally {
      if (latest.current === request) setLoading(false);
    }
  }, [name]);

  const patch = projectPatch(project, { workDir, replyFooter, injectSender });
  useEffect(() => { void fetchAll(); }, [fetchAll]);
  useEffect(() => {
    if (saving || patch) return;
    const handler = () => { setNotice(''); void fetchAll(); };
    window.addEventListener('cc:refresh', handler);
    return () => window.removeEventListener('cc:refresh', handler);
  }, [fetchAll, saving, patch]);

  const handleSaveSettings = async () => {
    if (!name || !patch || saving || loading) return;
    setSaving(true);
    setSaveError('');
    setNotice('');
    try {
      const result = await updateProject(name, patch);
      const verified = await fetchAll();
      if (!verified?.revision || projectPatch(verified, { workDir, replyFooter, injectSender })) {
        setSaveError('saveFailed');
        return;
      }
      setNotice(result?.restart_required ? 'workDirPending' : 'saved');
    } catch (e) {
      setSaveError(e instanceof ApiError && e.status === 409 ? 'conflict' : 'saveFailed');
    } finally {
      setSaving(false);
    }
  };

  const handleAddProvider = async () => {
    if (!name || !newProvider.name) return;
    await addProvider(name, newProvider);
    setShowAddProvider(false);
    setNewProvider({ name: '', api_key: '', base_url: '', model: '' });
    fetchAll();
  };

  const handleSetInterval = async () => {
    if (!name) return;
    await setHeartbeatInterval(name, parseInt(newInterval));
    setShowInterval(false);
    fetchAll();
  };

  const tabs: { key: Tab; icon: React.ElementType }[] = [
    { key: 'overview', icon: Layers },
    { key: 'providers', icon: Zap },
    { key: 'heartbeat', icon: Heart },
    { key: 'settings', icon: Settings },
  ];

  if (loading && !project) {
    return <div className="flex items-center justify-center h-64 text-gray-400 animate-pulse">{t('common.loading')}</div>;
  }

  if (failed) return <div className="space-y-4" role="alert">
    <p>{t('admin.center.projectFail')}</p>
    <Button onClick={() => void fetchAll()}>{t('common.refresh')}</Button>
    <Link className="ml-3 text-accent" to="/projects">{t('nav.projects')}</Link>
  </div>;
  const accessURL = `/access?project=${encodeURIComponent(name || '')}`;
  return (
    <div className="space-y-6">
      {/* Back + title */}
      <div className="flex items-center gap-3">
        <Link to="/projects" className="p-2 rounded-lg hover:bg-gray-100 dark:hover:bg-gray-800 transition-colors">
          <ArrowLeft size={18} className="text-gray-400" />
        </Link>
        <h2 className="text-xl font-bold text-gray-900 dark:text-white">{name}</h2>
        {project && <Badge variant="info">{project.agent_type}</Badge>}
      </div>

      {/* Tabs */}
      <div className="flex flex-wrap gap-2">
        {tabs.map(({ key, icon: Icon }) => (
          <button
            key={key}
            onClick={() => setTab(key)}
            className={cn(
              'flex min-h-10 items-center gap-2 px-3 py-2 rounded-lg text-sm font-medium transition-colors',
              tab === key
                ? 'bg-gray-900 dark:bg-gray-700 text-white shadow-md'
                : 'bg-gray-100 dark:bg-gray-800 text-gray-500 dark:text-gray-400 hover:bg-gray-200 dark:hover:bg-gray-700'
            )}
          >
            <Icon size={16} />
            {t(`projects.tabs.${key}`)}
          </button>
        ))}
      </div>

      {/* Tab content */}
      {tab === 'overview' && project && (
        <div className="space-y-4">
          <Card>
            <div className="flex items-center justify-between mb-3">
              <h3 className="text-sm font-semibold text-gray-900 dark:text-white">{t('admin.center.bots')}</h3>
              <Button size="sm" onClick={() => { setResumePlatformSaved(null); setShowAddPlatform(true); }}>
                <Plus size={14} /> {t('setup.addPlatform', 'Add platform')}
              </Button>
            </div>
            <div className="divide-y divide-slate-100 dark:divide-white/10">
              {directory === undefined && <p role="alert">{t('admin.center.unknown')}</p>}
              {directory?.length === 0 && <p>{t('admin.center.noBots')}</p>}
              {directory?.map((bot, i) => {
                const state = botState(bot);
                const query = botQuery(bot);
                return <div key={`${query}-${i}`} className="flex flex-wrap items-center justify-between gap-3 py-3 text-sm">
                  <div className="min-w-0">
                    <Link className="font-semibold hover:underline" to={`/bots?${query}`}>{botName(bot)}</Link>
                    <div className="mt-1 text-xs text-gray-600 dark:text-gray-300">{bot.platform} · {bot.app_id || '—'}</div>
                  </div>
                  <div className="flex flex-wrap items-center gap-3">
                    <Badge variant={state === 'ready' ? 'success' : state === 'unavailable' ? 'danger' : 'default'}>{t(`admin.center.issue.${state}`)}</Badge>
                    {(!bot.configured || bot.settings_pending) && <Link className="text-amber-800 dark:text-amber-300" to="/maintenance">{t(bot.configured ? 'admin.center.issue.pending' : 'admin.center.issue.removed')}</Link>}
                    <Link className="text-accent hover:underline" to={`/diagnostics?${query}`}>{t('admin.center.diagnostics')}</Link>
                    {bot.configured && <Link className="text-accent hover:underline" to={`/access?${query}`}>{t('admin.center.access')}</Link>}
                  </div>
                </div>;
              })}
            </div>
            {pendingPlatformSaved && (
              <div
                role={pendingPlatformSaved.allow_from_closed ? 'alert' : 'status'}
                className="mt-3 flex flex-wrap items-center justify-between gap-2 rounded-lg border border-amber-300/80 dark:border-amber-500/30 bg-amber-50/90 dark:bg-amber-950/30 px-3 py-2 text-xs text-amber-900 dark:text-amber-200"
              >
                <div className="flex items-center gap-2">
                  {pendingPlatformSaved.allow_from_closed ? (
                    <ShieldAlert size={14} className="shrink-0" aria-hidden />
                  ) : (
                    <Clock size={14} className="shrink-0" aria-hidden />
                  )}
                  <span>
                    {pendingPlatformSaved.allow_from_closed
                      ? t(
                          'setup.pendingFailClosedBanner',
                          'Project "{{project}}" was saved with access closed (unverified scanner identity). Bind allow_from in config.toml before using this bot.',
                          { project: name },
                        )
                      : pendingPlatformSaved.lark_cli_ready === false
                        ? t(
                            'setup.pendingLarkCliBanner',
                            'Project "{{project}}" is saved, but required official lark-cli is not verified yet. Complete lark-cli setup and resume verification (no need to scan again).',
                            { project: name },
                          )
                        : t(
                            'setup.pendingRestartBanner',
                            'Project "{{project}}" is saved in config.toml and waiting for a service restart to go online (no need to scan again).',
                            { project: name },
                          )}
                  </span>
                </div>
                <div className="flex items-center gap-1.5">
                  {!pendingPlatformSaved.allow_from_closed && (
                    <Button
                      size="sm"
                      variant="secondary"
                      onClick={() => {
                        setResumePlatformSaved(pendingPlatformSaved);
                        setShowAddPlatform(true);
                      }}
                    >
                      <SearchCheck size={13} aria-hidden />
                      {t('setup.resumeVerification', 'Check status / Resume')}
                    </Button>
                  )}
                  <Button size="sm" variant="ghost" onClick={() => setPendingPlatformSaved(null)}>
                    {t('common.close')}
                  </Button>
                </div>
              </div>
            )}
          </Card>
          <Card>
            <h3 className="text-sm font-semibold text-gray-900 dark:text-white mb-3">{t('sessions.title')}</h3>
            <p className="text-sm text-gray-500 dark:text-gray-400">
              {project.sessions_count} {t('nav.sessions').toLowerCase()}
            </p>
            <Link className="mt-2 inline-flex text-sm font-medium text-accent" to={`/chat/${encodeURIComponent(project.name)}`}>{t('admin.center.chat')}</Link>
          </Card>
        </div>
      )}

      {tab === 'providers' && (() => {
        const globalNames = new Set(globalProviders.map(g => g.name));
        const isGlobal = (pName: string) => globalNames.has(pName) && providerRefs.includes(pName);
        const currentAgentType = project?.agent_type || 'codex';
        const unlinkedGlobals = globalProviders.filter(g =>
          !providerRefs.includes(g.name) &&
          (!g.agent_types?.length || g.agent_types.includes(currentAgentType))
        );
        return (
        <div className="space-y-4">
          {/* Header */}
          <div className="flex justify-between items-center">
            <h3 className="text-sm font-semibold text-gray-900 dark:text-white">{t('providers.title')}</h3>
            <Button size="sm" onClick={() => { setAddMode('pick'); setShowAddProvider(true); }}><Plus size={14} /> {t('providers.add')}</Button>
          </div>

          {/* Unified provider list */}
          {providers.length === 0 ? (
            <Card>
              <div className="py-6 text-center">
                <Plug size={32} className="mx-auto text-gray-300 dark:text-gray-600 mb-2" />
                <p className="text-sm text-gray-500 dark:text-gray-400">{t('providers.emptyProject', 'No providers configured for this project.')}</p>
                <p className="text-xs text-gray-400 dark:text-gray-500 mt-1">{t('providers.emptyProjectHint', 'Link a global provider or add a custom one.')}</p>
              </div>
            </Card>
          ) : (
            <div className="space-y-2">
              {providers.map((p) => (
                <div
                  key={p.name}
                  className={cn(
                    'flex items-center justify-between px-4 py-3 rounded-xl border transition-all',
                    p.active
                      ? 'border-emerald-200 dark:border-emerald-500/20 bg-emerald-50/50 dark:bg-emerald-900/10'
                      : 'border-gray-200 dark:border-gray-700/60 bg-white dark:bg-gray-800/40',
                  )}
                >
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-2">
                      <span className="text-sm font-medium text-gray-900 dark:text-white">{p.name}</span>
                      {p.active && <Badge variant="success">{t('providers.active')}</Badge>}
                      {isGlobal(p.name) && (
                        <Link to="/providers" className="inline-flex items-center gap-0.5 text-[10px] text-gray-400 hover:text-accent transition-colors">
                          <Link2 size={10} /> {t('providers.global', 'global')}
                        </Link>
                      )}
                    </div>
                    <p className="text-xs text-gray-500 dark:text-gray-400 mt-0.5 truncate">
                      {p.model}{p.base_url ? ` · ${p.base_url}` : ''}
                    </p>
                  </div>
                  <div className="flex items-center gap-1.5 shrink-0 ml-3">
                    {!p.active && (
                      <Button size="sm" variant="ghost" onClick={() => { activateProvider(name!, p.name).then(fetchAll); }}>
                        <Zap size={14} /> {t('providers.activate')}
                      </Button>
                    )}
                    {!p.active && (
                      isGlobal(p.name) ? (
                        <Button
                          size="sm"
                          variant="ghost"
                          className="text-gray-400 hover:text-red-500"
                          onClick={async () => {
                            const next = providerRefs.filter(r => r !== p.name);
                            await saveProviderRefs(name!, next);
                            await fetchAll();
                          }}
                        >
                          <Trash2 size={14} />
                        </Button>
                      ) : (
                        <Button size="sm" variant="ghost" className="text-gray-400 hover:text-red-500" onClick={() => { removeProvider(name!, p.name).then(fetchAll); }}>
                          <Trash2 size={14} />
                        </Button>
                      )
                    )}
                  </div>
                </div>
              ))}
            </div>
          )}

          {/* Add Provider Modal */}
          <Modal open={showAddProvider} onClose={() => setShowAddProvider(false)} title={t('providers.add')}>
            <div className="space-y-4">
              {/* Toggle */}
              <div className="flex rounded-lg bg-gray-100 dark:bg-gray-800 p-0.5">
                <button
                  className={cn('flex-1 px-3 py-1.5 rounded-md text-xs font-medium transition-all', addMode === 'pick' ? 'bg-white dark:bg-gray-700 text-gray-900 dark:text-white shadow-sm' : 'text-gray-500')}
                  onClick={() => setAddMode('pick')}
                >{t('providers.linkGlobal', 'Link global')}</button>
                <button
                  className={cn('flex-1 px-3 py-1.5 rounded-md text-xs font-medium transition-all', addMode === 'custom' ? 'bg-white dark:bg-gray-700 text-gray-900 dark:text-white shadow-sm' : 'text-gray-500')}
                  onClick={() => setAddMode('custom')}
                >{t('providers.addCustom', 'Add custom')}</button>
              </div>

              {addMode === 'pick' ? (
                unlinkedGlobals.length === 0 ? (
                  <div className="py-4 text-center">
                    <p className="text-sm text-gray-500 dark:text-gray-400">{t('providers.allLinked', 'All global providers are already linked.')}</p>
                    <Link to="/providers" className="inline-flex items-center gap-1 mt-2 text-xs text-accent hover:underline">
                      {t('providers.manageGlobal', 'Manage global providers')} <ExternalLink size={11} />
                    </Link>
                  </div>
                ) : (
                  <div className="space-y-1.5 max-h-64 overflow-y-auto">
                    {unlinkedGlobals.map(gp => (
                      <button
                        key={gp.name}
                        className="flex items-center justify-between w-full px-3 py-2.5 rounded-lg border border-gray-200 dark:border-gray-700 hover:border-accent/40 hover:bg-accent/5 transition-all text-left"
                        onClick={async () => {
                          const next = [...providerRefs, gp.name];
                          await saveProviderRefs(name!, next);
                          await fetchAll();
                          setShowAddProvider(false);
                        }}
                      >
                        <div className="min-w-0">
                          <div className="text-sm font-medium text-gray-900 dark:text-white">{gp.name}</div>
                          <div className="text-xs text-gray-500 dark:text-gray-400 truncate">{gp.model}{gp.base_url ? ` · ${gp.base_url}` : ''}</div>
                        </div>
                        <Plus size={16} className="shrink-0 text-gray-400" />
                      </button>
                    ))}
                  </div>
                )
              ) : (
                <div className="space-y-3">
                  <Input label={t('providers.name')} value={newProvider.name} onChange={(e) => setNewProvider({...newProvider, name: e.target.value})} />
                  <Input label="API Key" type="password" value={newProvider.api_key} onChange={(e) => setNewProvider({...newProvider, api_key: e.target.value})} />
                  <Input label={t('providers.baseUrl')} value={newProvider.base_url} onChange={(e) => setNewProvider({...newProvider, base_url: e.target.value})} placeholder="https://api.example.com" />
                  <Input label={t('providers.model')} value={newProvider.model} onChange={(e) => setNewProvider({...newProvider, model: e.target.value})} />
                  <div className="flex justify-end gap-2 pt-1">
                    <Button variant="secondary" onClick={() => setShowAddProvider(false)}>{t('common.cancel')}</Button>
                    <Button onClick={handleAddProvider}>{t('providers.add')}</Button>
                  </div>
                </div>
              )}
            </div>
          </Modal>
        </div>
        );
      })()}

      {tab === 'heartbeat' && (
        <div className="space-y-4">
          {!heartbeat ? (
            <EmptyState message={t('heartbeat.notEnabled', 'Heartbeat is not configured for this project. Add [heartbeat] section in config.toml to enable.')} />
          ) : (
            <>
              <div className="grid grid-cols-2 md:grid-cols-4 gap-4">
                <Card><p className="text-xs text-gray-500">{t('heartbeat.status')}</p><p className="text-lg font-bold text-gray-900 dark:text-white mt-1">{heartbeat.paused ? t('heartbeat.paused') : t('heartbeat.running')}</p></Card>
                <Card><p className="text-xs text-gray-500">{t('heartbeat.interval')}</p><p className="text-lg font-bold text-gray-900 dark:text-white mt-1">{heartbeat.interval_mins}m</p></Card>
                <Card><p className="text-xs text-gray-500">{t('heartbeat.runCount')}</p><p className="text-lg font-bold text-gray-900 dark:text-white mt-1">{heartbeat.run_count}</p></Card>
                <Card><p className="text-xs text-gray-500">{t('heartbeat.errorCount')}</p><p className="text-lg font-bold text-gray-900 dark:text-white mt-1">{heartbeat.error_count}</p></Card>
              </div>
              <Card>
                <div className="space-y-2 text-sm">
                  <p className="text-gray-500">{t('heartbeat.lastRun')}: <span className="text-gray-900 dark:text-white">{formatTime(heartbeat.last_run)}</span></p>
                  <p className="text-gray-500">{t('heartbeat.skippedBusy')}: <span className="text-gray-900 dark:text-white">{heartbeat.skipped_busy}</span></p>
                  {heartbeat.last_error && <p className="text-red-500">{heartbeat.last_error}</p>}
                </div>
              </Card>
              <div className="flex gap-2">
                {heartbeat.paused ? (
                  <Button onClick={() => { resumeHeartbeat(name!).then(fetchAll); }}><Play size={14} /> {t('heartbeat.resume')}</Button>
                ) : (
                  <Button variant="secondary" onClick={() => { pauseHeartbeat(name!).then(fetchAll); }}><Pause size={14} /> {t('heartbeat.pause')}</Button>
                )}
                <Button variant="secondary" onClick={() => { triggerHeartbeat(name!).then(fetchAll); }}><Heart size={14} /> {t('heartbeat.trigger')}</Button>
                <Button variant="secondary" onClick={() => setShowInterval(true)}><Clock size={14} /> {t('heartbeat.setInterval')}</Button>
              </div>
            </>
          )}
          <Modal open={showInterval} onClose={() => setShowInterval(false)} title={t('heartbeat.setInterval')}>
            <div className="space-y-3">
              <Input label={`${t('heartbeat.interval')} (min)`} type="number" value={newInterval} onChange={(e) => setNewInterval(e.target.value)} />
              <div className="flex justify-end gap-2 pt-2">
                <Button variant="secondary" onClick={() => setShowInterval(false)}>{t('common.cancel')}</Button>
                <Button onClick={handleSetInterval}>{t('common.save')}</Button>
              </div>
            </div>
          </Modal>
        </div>
      )}

      {tab === 'settings' && project && (
        <div className="space-y-4">
        <fieldset disabled={saving || loading || !project.revision || !!saveError} className="min-w-0 space-y-4 disabled:opacity-75">
        {/* Agent settings */}
        <Card>
          <div className="flex items-center justify-between mb-4">
            <h3 className="text-sm font-semibold text-gray-900 dark:text-white">{t('projects.agentSettings', 'Agent')}</h3>
            <Badge variant="info">{project.agent_type}</Badge>
          </div>
          <div className="space-y-4 max-w-lg">
            <Input label={t('projects.workDir', 'Working directory')} value={workDir} onChange={(e) => setWorkDir(e.target.value)} placeholder="/path/to/project" />
            <Link to={accessURL} className="block text-sm font-medium text-accent hover:underline">{t('admin.center.access')}</Link>
            <p className="text-sm text-gray-600 dark:text-gray-300">{t('admin.center.accessHint')}</p>
          </div>
        </Card>

        {/* General settings */}
        <Card>
          <h3 className="text-sm font-semibold text-gray-900 dark:text-white mb-4">{t('projects.generalSettings', 'General')}</h3>
          <div className="space-y-4 max-w-lg">
            <div className="flex items-center justify-between">
              <div>
                <label className="text-sm font-medium text-gray-700 dark:text-gray-300">{t('projects.replyFooter', 'Reply footer')}</label>
                <p className="text-[11px] text-gray-400 mt-0.5">{t('projects.replyFooterHint', 'Master toggle for the per-turn reply footer')}</p>
              </div>
              <button
                role="switch" aria-checked={replyFooter} aria-label={t('projects.replyFooter')}
                onClick={() => setReplyFooter(!replyFooter)}
                className={cn('w-10 h-6 rounded-full transition-colors', replyFooter ? 'bg-accent' : 'bg-gray-300 dark:bg-gray-700')}
              >
                <div className={cn('w-4 h-4 bg-white rounded-full transition-transform mx-1', replyFooter ? 'translate-x-4' : 'translate-x-0')} />
              </button>
            </div>
            <div className="flex items-center justify-between">
              <div>
                <label className="text-sm font-medium text-gray-700 dark:text-gray-300">{t('projects.injectSender', 'Inject sender')}</label>
                <p className="text-[11px] text-gray-400 mt-0.5">{t('projects.injectSenderHint', 'Prepend sender identity to messages sent to agent')}</p>
              </div>
              <button
                role="switch" aria-checked={injectSender} aria-label={t('projects.injectSender')}
                onClick={() => setInjectSender(!injectSender)}
                className={cn('w-10 h-6 rounded-full transition-colors', injectSender ? 'bg-accent' : 'bg-gray-300 dark:bg-gray-700')}
              >
                <div className={cn('w-4 h-4 bg-white rounded-full transition-transform mx-1', injectSender ? 'translate-x-4' : 'translate-x-0')} />
              </button>
            </div>
          </div>
        </Card>
        </fieldset>
        <div className="max-w-lg space-y-3">
          {!project.revision && <p role="alert" className="text-sm text-red-700 dark:text-red-300">{t('admin.center.projectFail')}</p>}
          {saveError && <p role="alert" className="text-sm text-red-700 dark:text-red-300">{t(`admin.center.${saveError}`)}</p>}
          {notice && !patch && <div role="status" className="space-y-2 text-sm">
            <p>{t(`admin.center.${notice}`)}</p>
            {notice === 'workDirPending' && <Link className="text-accent underline" to="/maintenance?reason=restart">{t('admin.center.maintenance')}</Link>}
          </div>}
          <Button disabled={!patch || loading || (!workDir.trim() && !!project.work_dir) || !!saveError} loading={saving} onClick={handleSaveSettings}>{t('common.save')}</Button>
          {saveError && <Button variant="secondary" className="ml-3" onClick={() => void fetchAll()}>{t('common.refresh')}</Button>}
        </div>
        <Card>
          <h3 className="text-sm font-semibold text-red-600 dark:text-red-400 mb-3">{t('projects.dangerZone', 'Danger Zone')}</h3>
          <div className="flex items-center justify-between">
            <div>
              <p className="text-sm text-gray-700 dark:text-gray-300">{t('projects.deleteTitle')}</p>
              <p className="text-xs text-gray-500 dark:text-gray-400 mt-0.5">{t('projects.deleteHint', 'Remove this project from config. Requires restart.')}</p>
            </div>
            <Button variant="danger" size="sm" onClick={() => setShowDeleteConfirm(true)}>
              <Trash2 size={14} /> {t('common.delete')}
            </Button>
          </div>
        </Card>
        </div>
      )}

      {/* Delete confirmation */}
      <Modal open={showDeleteConfirm} onClose={() => setShowDeleteConfirm(false)} title={t('projects.deleteTitle')}>
        <div className="space-y-4 py-2">
          <p className="text-sm text-gray-600 dark:text-gray-400">
            {t('projects.deleteConfirm', { name })}
          </p>
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setShowDeleteConfirm(false)}>{t('common.cancel')}</Button>
            <Button variant="danger" onClick={handleDeleteProject} disabled={deleting}>
              {deleting ? t('common.deleting', 'Deleting...') : t('common.delete')}
            </Button>
          </div>
        </div>
      </Modal>

      {/* Add Platform Modal */}
      <Modal
        open={showAddPlatform}
        onClose={() => {
          if (savingPlatformSetup) return;
          setShowAddPlatform(false);
          setResumePlatformSaved(null);
        }}
        disableClose={savingPlatformSetup}
        title={t('setup.addPlatform', 'Add platform')}
      >
        <PlatformSetupQR
          key={resumePlatformSaved ? `resume-add-${resumePlatformSaved.binding_fingerprint}` : `add-${name}`}
          projectName={name!}
          mode="add"
          workDir={project?.work_dir}
          agentType={project?.agent_type}
          agentMode={project?.agent_mode}
          initialSaved={resumePlatformSaved}
          onSaved={(saved) => setPendingPlatformSaved(saved)}
          onSavingChange={setSavingPlatformSetup}
          onComplete={(res?: PlatformSetupCompletion) => {
            setSavingPlatformSetup(false);
            setShowAddPlatform(false);
            setResumePlatformSaved(null);
            if (res && !res.ready && res.saved) {
              setPendingPlatformSaved(res.saved);
            } else if (res?.ready) {
              setPendingPlatformSaved(null);
            }
            fetchAll();
          }}
          onCancel={() => {
            if (savingPlatformSetup) return;
            setShowAddPlatform(false);
            setResumePlatformSaved(null);
          }}
        />
      </Modal>

    </div>
  );
}
