import { useEffect, useState, useCallback } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { Server, Heart, ArrowRight, FolderKanban, Plus, ShieldAlert, Clock, SearchCheck } from 'lucide-react';
import { Card, Badge, Button, Input, Modal, EmptyState } from '@/components/ui';
import { listProjects, type ProjectSummary } from '@/api/projects';
import type { FeishuSetupSaveResponse } from '@/api/setup';
import PlatformSetupQR, { type PlatformSetupCompletion } from './PlatformSetupQR';
import { validateNewProjectDraft } from './onboardingState';

export default function ProjectList() {
  const { t } = useTranslation();
  const [projects, setProjects] = useState<ProjectSummary[]>([]);
  const [loading, setLoading] = useState(true);
  const [failed, setFailed] = useState(false);

  // Add project wizard state
  const [showWizard, setShowWizard] = useState(false);
  const [wizStep, setWizStep] = useState<'name' | 'qr'>('name');
  const [newProjName, setNewProjName] = useState('');
  const [newWorkDir, setNewWorkDir] = useState('');
  const [draftErrorKey, setDraftErrorKey] = useState('');
  const [pendingSaved, setPendingSaved] = useState<FeishuSetupSaveResponse | null>(null);
  const [resumeSaved, setResumeSaved] = useState<FeishuSetupSaveResponse | null>(null);
  const [savingSetup, setSavingSetup] = useState(false);

  const fetch = useCallback(async () => {
    try {
      setLoading(true);
      const data = await listProjects();
      if (!Array.isArray(data?.projects)) throw new Error();
      setProjects(data.projects);
      setFailed(false);
    } catch {
      setFailed(true);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    fetch();
    const handler = () => fetch();
    window.addEventListener('cc:refresh', handler);
    return () => window.removeEventListener('cc:refresh', handler);
  }, [fetch]);

  const openWizard = () => {
    setResumeSaved(null);
    setShowWizard(true);
    setWizStep('name');
    setNewProjName('');
    setNewWorkDir('');
    setDraftErrorKey('');
  };

  const openResumeVerification = () => {
    if (!pendingSaved) return;
    setResumeSaved(pendingSaved);
    setNewProjName(pendingSaved.project);
    setNewWorkDir(pendingSaved.work_dir || '');
    setWizStep('qr');
    setShowWizard(true);
  };

  const handleNextToQR = () => {
    const check = validateNewProjectDraft(
      newProjName,
      newWorkDir,
      projects.map((p) => p.name),
    );
    if (!check.ok) {
      setDraftErrorKey(check.errorKey);
      return;
    }
    setDraftErrorKey('');
    setResumeSaved(null);
    setWizStep('qr');
  };

  const closeWizard = useCallback(() => {
    if (savingSetup) return;
    setShowWizard(false);
    setResumeSaved(null);
  }, [savingSetup]);

  const handleQRComplete = (result?: PlatformSetupCompletion) => {
    setSavingSetup(false);
    setShowWizard(false);
    setResumeSaved(null);
    if (result && !result.ready && result.saved?.project) {
      setPendingSaved(result.saved);
    } else if (result?.ready) {
      setPendingSaved(null);
    }
    fetch();
  };

  if (loading && projects.length === 0) {
    return <div className="flex items-center justify-center h-64 text-gray-500">{t('common.loading')}</div>;
  }

  if (failed) return <div role="alert" className="space-y-3">
    <p>{t('admin.center.projectFail')}</p>
    <Button onClick={() => void fetch()}>{t('common.refresh')}</Button>
  </div>;

  const wizardSteps = [
    t('setup.stepProject', 'Project & scope'),
    t('setup.stepScan', 'Scan QR'),
    t('setup.stepSaveRestart', 'Save & restart'),
    t('setup.stepReady', 'Verified & DM'),
  ];

  return (
    <div className="animate-fade-in space-y-4">
      {/* Header */}
      <div className="flex items-center justify-between gap-2">
        <h2 className="text-lg font-bold text-gray-900 dark:text-white">{t('projects.title')}</h2>
        <Button size="sm" onClick={openWizard}>
          <Plus size={14} aria-hidden /> {t('setup.addProject', 'Add project')}
        </Button>
      </div>

      {/* Non-intrusive reminder when user saved a bot without completing verification */}
      {pendingSaved && (
        <div
          role={pendingSaved.allow_from_closed ? 'alert' : 'status'}
          className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-amber-300/80 dark:border-amber-500/30 bg-amber-50/90 dark:bg-amber-950/30 px-4 py-3 text-xs"
        >
          <div className="flex items-center gap-2 text-amber-900 dark:text-amber-200">
            {pendingSaved.allow_from_closed ? (
              <ShieldAlert size={14} className="shrink-0" aria-hidden />
            ) : (
              <Clock size={14} className="shrink-0" aria-hidden />
            )}
            <span>
              {pendingSaved.allow_from_closed
                ? t(
                    'setup.pendingFailClosedBanner',
                    'Project "{{project}}" was saved with access closed (unverified scanner identity). Bind allow_from in config.toml before using this bot.',
                    { project: pendingSaved.project },
                  )
                : pendingSaved.lark_cli_ready === false
                  ? t(
                      'setup.pendingLarkCliBanner',
                      'Project "{{project}}" is saved, but required official lark-cli is not verified yet. Complete lark-cli setup and resume verification (no need to scan again).',
                      { project: pendingSaved.project },
                    )
                  : t(
                      'setup.pendingRestartBanner',
                      'Project "{{project}}" is saved in config.toml and waiting for a service restart to go online (no need to scan again).',
                      { project: pendingSaved.project },
                    )}
            </span>
          </div>
          <div className="flex items-center gap-1.5">
            {!pendingSaved.allow_from_closed && (
              <Button size="sm" variant="secondary" onClick={openResumeVerification}>
                <SearchCheck size={13} aria-hidden />
                {t('setup.resumeVerification', 'Check status / Resume')}
              </Button>
            )}
            <Button size="sm" variant="ghost" onClick={() => setPendingSaved(null)}>
              {t('common.close', 'Close')}
            </Button>
          </div>
        </div>
      )}

      {projects.length === 0 ? (
        <EmptyState message={t('projects.noProjects')} icon={FolderKanban} />
      ) : (
        <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-4">
          {projects.map((p) => (
            <Link key={p.name} to={`/projects/${encodeURIComponent(p.name)}`}>
              <Card hover className="h-full flex flex-col">
                <div className="flex items-start justify-between mb-3">
                  <div className="flex items-center gap-2">
                    <Server size={18} className="text-gray-400" />
                    <h3 className="font-semibold text-gray-900 dark:text-white">{p.name}</h3>
                  </div>
                  <ArrowRight size={16} className="text-gray-300 dark:text-gray-600" />
                </div>
                <div className="flex flex-wrap gap-1.5 mb-3">
                  <Badge variant="info">{p.agent_type}</Badge>
                  {p.platforms?.slice(0, 3).map((pl, idx) => <Badge key={`${pl}-${idx}`}>{pl}</Badge>)}
                  {(p.platforms?.length ?? 0) > 3 && (
                    <Badge>+{p.platforms!.length - 3}</Badge>
                  )}
                </div>
                <div className="flex items-center justify-between text-xs text-gray-500 dark:text-gray-400 mt-auto pt-3 border-t border-gray-100 dark:border-gray-800">
                  <span>{p.sessions_count} {t('nav.sessions').toLowerCase()}</span>
                  {p.heartbeat_enabled && (
                    <span className="flex items-center gap-1 text-emerald-500"><Heart size={12} /> {t('heartbeat.title')}</span>
                  )}
                </div>
              </Card>
            </Link>
          ))}
        </div>
      )}

      {/* Add Project Wizard Modal */}
      <Modal
        open={showWizard}
        onClose={closeWizard}
        disableClose={savingSetup}
        title={t('setup.addProject', 'Add project')}
      >
        {wizStep === 'name' && (
          <div className="space-y-4 py-1">
            <nav aria-label={t('setup.progressLabel', 'Connection progress')}>
              <ol className="grid grid-cols-4 gap-1.5">
                {wizardSteps.map((label, idx) => (
                  <li key={label} aria-current={idx === 0 ? 'step' : undefined} className="flex flex-col gap-1 min-w-0">
                    <div className={`h-1.5 rounded-full ${idx === 0 ? 'bg-accent' : 'bg-gray-200 dark:bg-white/10'}`} />
                    <span className={`text-[11px] leading-tight truncate ${idx === 0 ? 'text-gray-900 dark:text-white font-semibold' : 'text-gray-400 dark:text-gray-500'}`}>
                      {idx + 1}. {label}
                    </span>
                  </li>
                ))}
              </ol>
            </nav>

            <Input
              label={t('setup.projectName', 'Project name')}
              value={newProjName}
              onChange={(e) => {
                setNewProjName(e.target.value.replace(/[^a-zA-Z0-9_-]/g, ''));
                if (draftErrorKey) setDraftErrorKey('');
              }}
              placeholder="my-project"
              autoFocus
            />
            <Input
              label={t('setup.workDir', 'Working directory')}
              value={newWorkDir}
              onChange={(e) => {
                setNewWorkDir(e.target.value);
                if (draftErrorKey) setDraftErrorKey('');
              }}
              placeholder="/path/to/project"
            />

            <div className="rounded-xl border border-amber-300/80 dark:border-amber-500/30 bg-amber-50/90 dark:bg-amber-950/30 p-3 text-xs space-y-1">
              <div className="flex items-center gap-1.5 font-semibold text-amber-900 dark:text-amber-300">
                <ShieldAlert size={14} className="shrink-0" aria-hidden />
                <span>{t('setup.fullAccessRiskTitle', 'Default execution: Codex Full Access (yolo)')}</span>
              </div>
              <p className="text-amber-800/90 dark:text-amber-200/80 leading-relaxed">
                {t(
                  'setup.fullAccessRiskBody',
                  'Codex runs without per-step confirmation or sandbox restrictions: starting from this working directory, it may read/edit files outside the project directory, run shell commands, and access the network, subject only to OS permissions and privacy settings. You can lower the permission mode later in Project Settings or with /mode.',
                )}
              </p>
            </div>

            {draftErrorKey && (
              <p role="alert" className="text-xs text-red-600 dark:text-red-400">
                {t(draftErrorKey)}
              </p>
            )}

            <div className="flex justify-end gap-2 pt-1">
              <Button variant="secondary" onClick={() => setShowWizard(false)}>{t('common.cancel')}</Button>
              <Button onClick={handleNextToQR}>
                {t('setup.next', 'Next')}
              </Button>
            </div>
          </div>
        )}

        {wizStep === 'qr' && (
          <PlatformSetupQR
            key={resumeSaved ? `resume-${resumeSaved.binding_fingerprint}` : `create-${newProjName}`}
            projectName={newProjName.trim()}
            mode="create"
            workDir={newWorkDir.trim()}
            agentType="codex"
            agentMode="yolo"
            initialSaved={resumeSaved}
            onSaved={(saved) => setPendingSaved(saved)}
            onSavingChange={setSavingSetup}
            onComplete={handleQRComplete}
            onCancel={() => {
              if (resumeSaved) {
                closeWizard();
              } else {
                setWizStep('name');
              }
            }}
          />
        )}
      </Modal>
    </div>
  );
}
