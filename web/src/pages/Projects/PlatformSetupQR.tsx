import { useState, useEffect, useRef, useCallback } from 'react';
import { useTranslation } from 'react-i18next';
import { QRCodeSVG } from 'qrcode.react';
import {
  Loader2,
  CheckCircle2,
  XCircle,
  RefreshCw,
  Smartphone,
  RotateCcw,
  AlertTriangle,
  ExternalLink,
  ShieldAlert,
  Clock,
  FolderOpen,
  SearchCheck,
} from 'lucide-react';
import { Badge, Button } from '@/components/ui';
import {
  setupFeishuBegin,
  setupFeishuPoll,
  setupFeishuSave,
  setupFeishuVerifyTools,
  type FeishuSetupSaveMode,
  type FeishuSetupSaveResponse,
  type FeishuAllowFromScope,
} from '@/api/setup';
import { getHealth, restartSystem } from '@/api/status';
import { cn } from '@/lib/utils';
import {
  applyLarkCLIToolsOutcome,
  evaluateWebOnboardingReadiness,
  isSafeBotOpenUrl,
  saveFeishuWithTimeout,
  verifyLarkCLIToolsOnce,
  verifyTargetBotOnline,
  type TargetBotStatus,
} from './onboardingState';

type Phase =
  | 'idle'
  | 'loading'
  | 'scanning'
  | 'saving'
  | 'save_uncertain'
  | 'saved'
  | 'verifying'
  | 'verify_failed'
  | 'tools_pending'
  | 'ready'
  | 'expired'
  | 'denied'
  | 'error';

export interface PlatformSetupCompletion {
  ready: boolean;
  saved?: FeishuSetupSaveResponse;
}

interface Props {
  projectName: string;
  mode: FeishuSetupSaveMode;
  workDir?: string;
  agentType?: string;
  agentMode?: string;
  initialSaved?: FeishuSetupSaveResponse | null;
  onSaved?: (saved: FeishuSetupSaveResponse) => void;
  onSavingChange?: (saving: boolean) => void;
  onComplete: (result?: PlatformSetupCompletion) => void;
  onCancel: () => void;
}

interface VerifyFailureState {
  kind: 'unavailable' | 'timeout';
  lastStatus: TargetBotStatus;
  reason: string;
}

function domainLabel(platform?: string): string {
  return String(platform || '').toLowerCase() === 'lark' ? 'Lark' : 'Feishu';
}

function scopeTextKey(scope?: FeishuAllowFromScope): string {
  switch (scope) {
    case 'owner_only':
      return 'setup.allowScopeOwnerOnly';
    case 'group_and_app_availability':
      return 'setup.allowScopeGroupAndApp';
    case 'closed':
      return 'setup.allowScopeClosed';
    default:
      return 'setup.allowScopeConfigured';
  }
}

export default function PlatformSetupQR({
  projectName,
  mode,
  workDir,
  agentType,
  agentMode,
  initialSaved,
  onSaved,
  onSavingChange,
  onComplete,
  onCancel,
}: Props) {
  const { t } = useTranslation();
  const [phase, setPhase] = useState<Phase>(initialSaved ? 'saved' : 'idle');
  const [qrUrl, setQrUrl] = useState('');
  const [detectedPlatform, setDetectedPlatform] = useState<string>(initialSaved?.platform_type || '');
  const [error, setError] = useState('');
  const [savedResult, setSavedResult] = useState<FeishuSetupSaveResponse | null>(initialSaved ?? null);
  const [restartPending, setRestartPending] = useState(false);
  const [restartError, setRestartError] = useState('');
  const [verifyStatus, setVerifyStatus] = useState<TargetBotStatus>('service_unreachable');
  const [verifyReason, setVerifyReason] = useState('');
  const [verifyFailure, setVerifyFailure] = useState<VerifyFailureState | null>(null);
  const [toolsCheckState, setToolsCheckState] = useState<'not_ready' | 'binding_mismatch' | 'unknown'>('not_ready');
  const [toolsRecheckPending, setToolsRecheckPending] = useState(false);

  const cancelledRef = useRef(false);
  const pollingRef = useRef(false);
  const flowGenRef = useRef(0);
  const verifyAbortRef = useRef<AbortController | null>(null);
  const restartAbortRef = useRef<AbortController | null>(null);
  const saveAbortRef = useRef<AbortController | null>(null);
  const feishuRef = useRef({ deviceCode: '', baseUrl: '', interval: 5 });

  // Reset cancelledRef on mount/remount (including React StrictMode double-mount).
  useEffect(() => {
    cancelledRef.current = false;
    return () => {
      cancelledRef.current = true;
      flowGenRef.current += 1;
      verifyAbortRef.current?.abort();
      restartAbortRef.current?.abort();
      saveAbortRef.current?.abort();
    };
  }, []);

  useEffect(() => {
    onSavingChange?.(phase === 'saving');
    return () => {
      onSavingChange?.(false);
    };
  }, [phase, onSavingChange]);

  const stopPendingOps = useCallback(() => {
    verifyAbortRef.current?.abort();
    verifyAbortRef.current = null;
    restartAbortRef.current?.abort();
    restartAbortRef.current = null;
    saveAbortRef.current?.abort();
    saveAbortRef.current = null;
  }, []);

  const pollFeishu = useCallback(async (gen: number) => {
    if (pollingRef.current) return;
    pollingRef.current = true;

    const poll = async () => {
      while (!cancelledRef.current && flowGenRef.current === gen) {
        try {
          const res = await setupFeishuPoll(
            feishuRef.current.deviceCode,
            feishuRef.current.baseUrl || undefined,
          );
          if (cancelledRef.current || flowGenRef.current !== gen) break;
          if (res.base_url) feishuRef.current.baseUrl = res.base_url;
          if (res.platform) setDetectedPlatform(res.platform);
          if (res.slow_down) feishuRef.current.interval += 5;

          switch (res.status) {
            case 'completed': {
              setPhase('saving');
              const saveAc = new AbortController();
              saveAbortRef.current = saveAc;
              const saveOutcome = await saveFeishuWithTimeout({
                saveFn: ({ signal } = {}) =>
                  setupFeishuSave({
                    project: projectName,
                    app_id: res.app_id!,
                    app_secret: res.app_secret!,
                    platform_type: res.platform || 'feishu',
                    owner_open_id: res.owner_open_id,
                    work_dir: workDir,
                    agent_type: agentType,
                    mode,
                  }, { signal }),
                signal: saveAc.signal,
              });
              saveAbortRef.current = null;
              if (cancelledRef.current || flowGenRef.current !== gen || saveOutcome.outcome === 'cancelled') {
                pollingRef.current = false;
                return;
              }
              if (saveOutcome.outcome === 'saved') {
                setSavedResult(saveOutcome.data);
                onSaved?.(saveOutcome.data);
                setRestartError('');
                setVerifyFailure(null);
                setPhase('saved');
                pollingRef.current = false;
                return;
              }
              if (saveOutcome.outcome === 'uncertain') {
                setError(saveOutcome.error || '');
                setPhase('save_uncertain');
                pollingRef.current = false;
                return;
              }
              setError(saveOutcome.error || 'Unknown error');
              setPhase('error');
              pollingRef.current = false;
              return;
            }
            case 'denied':
              setPhase('denied');
              pollingRef.current = false;
              return;
            case 'expired':
              setPhase('expired');
              pollingRef.current = false;
              return;
            case 'error':
              setError(res.error || 'Unknown error');
              setPhase('error');
              pollingRef.current = false;
              return;
          }
        } catch (e: any) {
          if (cancelledRef.current || flowGenRef.current !== gen) break;
          setError(e?.message || String(e));
          setPhase('error');
          pollingRef.current = false;
          return;
        }
        await sleep(feishuRef.current.interval * 1000);
      }
      pollingRef.current = false;
    };
    poll();
  }, [projectName, mode, workDir, agentType, onSaved]);

  const startFeishuFlow = useCallback(async () => {
    stopPendingOps();
    const gen = ++flowGenRef.current;
    setPhase('loading');
    setError('');
    setRestartError('');
    setVerifyFailure(null);
    setDetectedPlatform('');
    cancelledRef.current = false;
    pollingRef.current = false;
    try {
      const res = await setupFeishuBegin();
      if (cancelledRef.current || flowGenRef.current !== gen) return;
      feishuRef.current = {
        deviceCode: res.device_code,
        baseUrl: '',
        interval: res.interval || 5,
      };
      setQrUrl(res.qr_url);
      setPhase('scanning');
      pollFeishu(gen);
    } catch (e: any) {
      if (cancelledRef.current || flowGenRef.current !== gen) return;
      setError(e?.message || String(e));
      setPhase('error');
    }
  }, [pollFeishu, stopPendingOps]);

  const runVerification = useCallback(
    async (
      saved: FeishuSetupSaveResponse,
      opts: { initialStatus: TargetBotStatus; timeoutMs: number; forceToolsRecheck?: boolean },
    ) => {
      stopPendingOps();
      const gen = ++flowGenRef.current;
      const ac = new AbortController();
      verifyAbortRef.current = ac;
      setVerifyFailure(null);
      setRestartError('');
      setVerifyStatus(opts.initialStatus);
      setVerifyReason('');
      setPhase('verifying');

      const result = await verifyTargetBotOnline({
        fetchHealth: ({ signal } = {}) => getHealth({ signal }),
        target: {
          project: saved.project,
          platformType: saved.platform_type,
          bindingFingerprint: saved.binding_fingerprint,
        },
        pollIntervalMs: 1200,
        timeoutMs: opts.timeoutMs,
        requestTimeoutMs: 5000,
        signal: ac.signal,
        onProgress: (p) => {
          if (!ac.signal.aborted && flowGenRef.current === gen && !cancelledRef.current) {
            setVerifyStatus(p.status);
            setVerifyReason(p.reason || '');
          }
        },
      });

      if (ac.signal.aborted || cancelledRef.current || flowGenRef.current !== gen) return;

      if (result.outcome === 'ready') {
        if (saved.allow_from_closed) {
          setPhase('saved');
          return;
        }
        const readiness = evaluateWebOnboardingReadiness(saved);
        if (readiness.complete && !opts.forceToolsRecheck) {
          setPhase('ready');
          return;
        }
        // Required official lark-cli was not confirmed ready at save time (or
        // the user requested an explicit re-check): perform a strictly read-only
        // check against the exact saved project/platform/binding fingerprint.
        const toolsOutcome = await verifyLarkCLIToolsOnce({
          verifyFn: ({ signal } = {}) =>
            setupFeishuVerifyTools(
              {
                project: saved.project,
                platform_type: saved.platform_type,
                binding_fingerprint: saved.binding_fingerprint,
              },
              { signal },
            ),
          target: {
            project: saved.project,
            platformType: saved.platform_type,
            bindingFingerprint: saved.binding_fingerprint,
          },
          signal: ac.signal,
        });
        if (ac.signal.aborted || cancelledRef.current || flowGenRef.current !== gen) return;
        if (toolsOutcome.outcome === 'cancelled') return;

        const updatedSaved = applyLarkCLIToolsOutcome(saved, toolsOutcome);
        setSavedResult(updatedSaved);
        onSaved?.(updatedSaved);

        if (toolsOutcome.outcome === 'ready' && evaluateWebOnboardingReadiness(updatedSaved).complete) {
          setPhase('ready');
          return;
        }
        setToolsCheckState(
          toolsOutcome.outcome === 'binding_mismatch'
            ? 'binding_mismatch'
            : toolsOutcome.outcome === 'unknown'
              ? 'unknown'
              : 'not_ready',
        );
        setPhase('tools_pending');
        return;
      }
      if (result.outcome === 'unavailable') {
        setVerifyFailure({
          kind: 'unavailable',
          lastStatus: 'unavailable',
          reason: result.reason,
        });
        setPhase('verify_failed');
        return;
      }
      if (result.outcome === 'timeout') {
        setVerifyFailure({
          kind: 'timeout',
          lastStatus: result.lastStatus,
          reason: result.lastReason,
        });
        setPhase('verify_failed');
      }
    },
    [onSaved, stopPendingOps],
  );

  const handleRestartAndVerify = useCallback(async () => {
    if (!savedResult || restartPending) return;
    stopPendingOps();
    const gen = ++flowGenRef.current;
    const ac = new AbortController();
    restartAbortRef.current = ac;
    const timer = setTimeout(() => ac.abort(), 15000);
    setRestartPending(true);
    setRestartError('');
    try {
      await restartSystem(undefined, { signal: ac.signal });
    } catch (e: any) {
      clearTimeout(timer);
      if (cancelledRef.current || flowGenRef.current !== gen) return;
      const msg = ac.signal.aborted
        ? t('setup.restartTimeoutError', 'Restart request timed out.')
        : e?.message || String(e);
      setRestartError(msg);
      setRestartPending(false);
      setPhase('saved');
      return;
    }
    clearTimeout(timer);
    if (cancelledRef.current || flowGenRef.current !== gen) return;
    setRestartPending(false);
    await runVerification(savedResult, {
      initialStatus: 'service_unreachable',
      timeoutMs: 30000,
    });
  }, [savedResult, restartPending, runVerification, stopPendingOps, t]);

  const handleCheckStatus = useCallback(async () => {
    if (!savedResult) return;
    await runVerification(savedResult, {
      initialStatus: 'not_loaded',
      timeoutMs: 8000,
    });
  }, [savedResult, runVerification]);

  const handleRecheckTools = useCallback(async () => {
    if (!savedResult || toolsRecheckPending) return;
    setToolsRecheckPending(true);
    try {
      await runVerification(savedResult, {
        initialStatus: 'not_loaded',
        timeoutMs: 8000,
        forceToolsRecheck: true,
      });
    } finally {
      if (!cancelledRef.current) {
        setToolsRecheckPending(false);
      }
    }
  }, [savedResult, toolsRecheckPending, runVerification]);

  const handleRetryScan = () => {
    cancelledRef.current = false;
    pollingRef.current = false;
    startFeishuFlow();
  };

  const effectiveWorkDir = savedResult?.work_dir || workDir || '';
  const effectiveAgentMode =
    savedResult?.agent_mode || agentMode || (mode === 'create' ? 'yolo' : '');
  const effectiveDomain = domainLabel(savedResult?.platform_type || detectedPlatform || 'feishu');
  const displayBotName = savedResult?.bot_name || `${projectName} (${effectiveDomain})`;
  const safeDmUrl =
    savedResult && !savedResult.allow_from_closed && isSafeBotOpenUrl(savedResult.bot_open_url, savedResult.platform_type)
      ? savedResult.bot_open_url!
      : '';

  // Compute real progress step index for accessible stepper.
  const steps =
    mode === 'create'
      ? [
          { key: 'project', label: t('setup.stepProject', 'Project & scope') },
          { key: 'scan', label: t('setup.stepScan', 'Scan QR') },
          { key: 'save', label: t('setup.stepSaveRestart', 'Save & restart') },
          { key: 'ready', label: t('setup.stepReady', 'Verified & DM') },
        ]
      : [
          { key: 'scan', label: t('setup.stepScan', 'Scan QR') },
          { key: 'save', label: t('setup.stepSaveRestart', 'Save & restart') },
          { key: 'ready', label: t('setup.stepReady', 'Verified & DM') },
        ];

  const offset = mode === 'create' ? 1 : 0;
  let activeStep = offset; // scan
  if (
    phase === 'saving' ||
    phase === 'save_uncertain' ||
    phase === 'saved' ||
    phase === 'verifying' ||
    phase === 'verify_failed' ||
    phase === 'tools_pending'
  ) {
    activeStep = offset + 1;
  } else if (phase === 'ready') {
    activeStep = offset + 2;
  }

  const verifyStatusMessage = (status: TargetBotStatus): string => {
    switch (status) {
      case 'service_unreachable':
        return t(
          'setup.verifyingServiceUnreachable',
          'Waiting for the local service to come back online after restart...',
        );
      case 'not_loaded':
        return t(
          'setup.verifyingNotLoaded',
          'Service is online; waiting for project "{{project}}" to load...',
          { project: savedResult?.project || projectName },
        );
      case 'mismatched_bot':
        return t(
          'setup.verifyingMismatchedBot',
          'Another bot is online on "{{project}}"; waiting for your newly saved bot...',
          { project: savedResult?.project || projectName },
        );
      case 'mismatched_domain':
        return t(
          'setup.verifyingMismatchedDomain',
          'Another domain is online; waiting for your {{domain}} bot...',
          { domain: effectiveDomain },
        );
      case 'starting':
        return t(
          'setup.verifyingStarting',
          'Project "{{project}}" loaded; connecting {{domain}} bot...',
          { project: savedResult?.project || projectName, domain: effectiveDomain },
        );
      case 'standby':
        return t(
          'setup.verifyingStandby',
          'Bot transport is in standby; waiting for an active connection...',
        );
      default:
        return t('setup.restarting', 'Restarting service...');
    }
  };

  return (
    <div className="flex flex-col gap-4 py-1">
      {/* Real progress stepper */}
      <nav aria-label={t('setup.progressLabel', 'Connection progress')}>
        <ol className="grid gap-1.5" style={{ gridTemplateColumns: `repeat(${steps.length}, minmax(0, 1fr))` }}>
          {steps.map((step, idx) => {
            const done = idx < activeStep || phase === 'ready';
            const current = idx === activeStep && phase !== 'ready';
            return (
              <li
                key={step.key}
                aria-current={current ? 'step' : undefined}
                className="flex flex-col gap-1 min-w-0"
              >
                <div
                  className={cn(
                    'h-1.5 rounded-full transition-colors',
                    done
                      ? 'bg-emerald-500'
                      : current
                        ? 'bg-accent'
                        : 'bg-gray-200 dark:bg-white/10',
                  )}
                />
                <span
                  className={cn(
                    'text-[11px] leading-tight truncate',
                    done
                      ? 'text-emerald-700 dark:text-emerald-400 font-medium'
                      : current
                        ? 'text-gray-900 dark:text-white font-semibold'
                        : 'text-gray-400 dark:text-gray-500',
                  )}
                >
                  {idx + 1}. {step.label}
                </span>
              </li>
            );
          })}
        </ol>
      </nav>

      {/* Target & scope summary */}
      <div className="rounded-xl border border-gray-200/80 dark:border-white/10 bg-gray-50/80 dark:bg-white/[0.03] p-3 text-xs space-y-1.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="font-semibold text-gray-800 dark:text-gray-200">
            {t('setup.scopeSummaryTitle', 'Target & scope')}
          </span>
          <div className="flex flex-wrap items-center gap-1.5">
            <Badge variant="info">{projectName}</Badge>
            {(savedResult?.platform_type || detectedPlatform) && (
              <Badge variant="default">{effectiveDomain}</Badge>
            )}
          </div>
        </div>
        {effectiveWorkDir && (
          <div className="flex items-start gap-1.5 text-gray-600 dark:text-gray-400 break-all">
            <FolderOpen size={13} className="shrink-0 mt-0.5 text-gray-400" aria-hidden />
            <span>{effectiveWorkDir}</span>
          </div>
        )}
        {effectiveAgentMode && (
          <div className="text-gray-600 dark:text-gray-400">
            <span className="font-medium text-gray-700 dark:text-gray-300">
              {t('projects.agentMode', 'Permission mode')}:{' '}
            </span>
            {effectiveAgentMode === 'yolo' ? 'Codex Full Access (yolo)' : effectiveAgentMode}
          </div>
        )}
        {savedResult ? (
          <div className="text-gray-600 dark:text-gray-400">
            {t(scopeTextKey(savedResult.allow_from_scope))}
          </div>
        ) : (
          <p className="text-gray-500 dark:text-gray-400">
            {t(
              'setup.accessScopeNotice',
              'Access defaults to the scanner open_id returned by QR onboarding (or trusted group @mentions if the app is visible only to you); access stays closed if no distinct user open_id is returned.',
            )}
          </p>
        )}
      </div>

      {/* Full Access risk callout before scan on new Codex projects */}
      {phase === 'idle' && mode === 'create' && (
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
      )}

      {/* IDLE */}
      {phase === 'idle' && (
        <div className="flex flex-col items-center gap-3 py-2">
          <Smartphone size={40} className="text-gray-400" aria-hidden />
          <p className="text-sm text-gray-600 dark:text-gray-300 text-center">
            {t(
              'setup.dualDomainNotice',
              'Works with both Feishu and Lark — scanning automatically detects your tenant domain.',
            )}
          </p>
          <div className="flex flex-wrap justify-center gap-2 w-full sm:w-auto">
            <Button onClick={startFeishuFlow} className="w-full sm:w-auto">
              {t('setup.startQR', 'Start QR Setup')}
            </Button>
          </div>
        </div>
      )}

      {/* LOADING QR */}
      {phase === 'loading' && (
        <div role="status" aria-live="polite" className="flex flex-col items-center gap-3 py-6">
          <Loader2 size={32} className="animate-spin text-accent" aria-hidden />
          <p className="text-sm text-gray-500 dark:text-gray-400">
            {t('setup.generating', 'Generating QR code...')}
          </p>
        </div>
      )}

      {/* SCANNING / SAVING */}
      {(phase === 'scanning' || phase === 'saving') && (
        <div className="flex flex-col items-center gap-3 py-2">
          <div className="p-3.5 bg-white rounded-xl shadow-sm border border-gray-200">
            <QRCodeSVG value={qrUrl} size={196} level="M" />
          </div>
          <p className="text-sm text-gray-700 dark:text-gray-300 text-center max-w-sm">
            {phase === 'saving'
              ? t('setup.savingConfig', 'Saving configuration...')
              : t('setup.scanFeishu', 'Open the Feishu / Lark app and scan the QR code')}
          </p>
          <div role="status" aria-live="polite" className="flex items-center gap-2 text-xs text-gray-500 dark:text-gray-400">
            <Loader2 size={12} className="animate-spin text-accent" aria-hidden />
            <span>
              {phase === 'saving'
                ? t('setup.savingConfig', 'Saving configuration...')
                : t('setup.waitingScan', 'Waiting for scan...')}
            </span>
          </div>
          {phase === 'scanning' && qrUrl && (
            <a
              href={qrUrl}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex items-center gap-1 text-xs text-accent hover:underline"
            >
              {t('setup.openAuthLink', 'On mobile? Open authorization link directly')}
              <ExternalLink size={12} aria-hidden />
            </a>
          )}
        </div>
      )}

      {/* SAVE OUTCOME UNKNOWN — DO NOT SUGGEST RESCANNING */}
      {phase === 'save_uncertain' && (
        <div role="alert" className="flex flex-col items-center gap-3 py-3 text-center">
          <AlertTriangle size={42} className="text-amber-500" aria-hidden />
          <div className="space-y-1.5 max-w-sm">
            <p className="text-sm font-semibold text-amber-800 dark:text-amber-300">
              {t('setup.saveUncertainTitle', 'Save result unconfirmed — do not scan again')}
            </p>
            <p className="text-xs text-gray-600 dark:text-gray-400 leading-relaxed">
              {t(
                'setup.saveUncertainBody',
                'The save request timed out or the connection was lost, so the bot may already be saved in config.toml. Check project "{{project}}" configuration and bot bindings first — do not scan a new QR code to avoid creating a duplicate bot.',
                { project: projectName },
              )}
            </p>
            {error && (
              <p className="text-[11px] text-gray-500 dark:text-gray-400 break-words">
                {error}
              </p>
            )}
          </div>
          <Button
            variant="secondary"
            onClick={() => {
              cancelledRef.current = true;
              flowGenRef.current += 1;
              stopPendingOps();
              onComplete({ ready: false });
            }}
          >
            {t('common.close', 'Close')}
          </Button>
        </div>
      )}

      {/* SAVED (CONFIG PERSISTED, NOT ONLINE YET) */}
      {phase === 'saved' && savedResult && (
        <div className="flex flex-col items-center gap-3 py-2 text-center">
          {savedResult.allow_from_closed ? (
            <>
              <ShieldAlert size={40} className="text-amber-500" aria-hidden />
              <div className="space-y-1">
                <p className="text-sm font-semibold text-amber-800 dark:text-amber-300">
                  {t('setup.savedFailClosedTitle', 'Bot saved with access closed')}
                </p>
                <p className="text-xs text-gray-600 dark:text-gray-400 max-w-sm">
                  {t(
                    'setup.savedFailClosedHint',
                    'Scanner identity could not be verified. The bot is saved fail-closed and will reject messages until allow_from is bound.',
                  )}
                </p>
              </div>
            </>
          ) : (
            <>
              <Clock size={40} className="text-amber-500" aria-hidden />
              <div className="space-y-1">
                <p className="text-sm font-semibold text-gray-900 dark:text-white">
                  {t('setup.savedNotOnlineTitle', 'Configuration saved — bot is not online yet')}
                </p>
                <p className="text-xs text-gray-600 dark:text-gray-400 max-w-sm">
                  {t(
                    'setup.savedNotOnlineHint',
                    'Saving credentials does not connect the bot yet. Restart the service and wait for live verification before opening private chat.',
                  )}
                </p>
              </div>
            </>
          )}

          {savedResult.bot_name && (
            <Badge variant="default">
              {savedResult.bot_name} · {effectiveDomain}
            </Badge>
          )}

          {savedResult.lark_cli_ready === false && (
            <div
              role="alert"
              className="w-full text-left rounded-xl border border-amber-200 dark:border-amber-500/30 bg-amber-50/90 dark:bg-amber-950/30 p-3 text-xs space-y-1"
            >
              <p className="font-semibold text-amber-800 dark:text-amber-300">
                {t('setup.larkCliNotReadyTitle', 'Required official lark-cli is not ready yet')}
              </p>
              {savedResult.lark_cli_reason && (
                <p className="text-amber-700 dark:text-amber-200/90 break-words">
                  {savedResult.lark_cli_reason}
                </p>
              )}
              {savedResult.lark_cli_remediation && (
                <p className="text-gray-700 dark:text-gray-300 break-words">
                  {savedResult.lark_cli_remediation}
                </p>
              )}
            </div>
          )}

          {restartError && (
            <div
              role="alert"
              className="w-full text-left rounded-xl border border-red-200 dark:border-red-500/30 bg-red-50/90 dark:bg-red-950/30 p-3 text-xs space-y-1"
            >
              <p className="font-semibold text-red-700 dark:text-red-300">
                {t('setup.restartErrorTitle', 'Could not trigger service restart')}
              </p>
              <p className="text-red-600 dark:text-red-400 break-words">{restartError}</p>
              <p className="text-gray-700 dark:text-gray-300">
                {t(
                  'setup.restartErrorNextStep',
                  'Your bot is already saved (no need to scan again). Wait if a restart is already running, or run "cc-connect-next daemon restart", then click Check status.',
                )}
              </p>
            </div>
          )}

          <div className="flex flex-col sm:flex-row flex-wrap justify-center gap-2 w-full pt-1">
            {!savedResult.allow_from_closed && (
              <>
                <Button
                  loading={restartPending}
                  onClick={handleRestartAndVerify}
                  className="w-full sm:w-auto"
                >
                  <RotateCcw size={14} aria-hidden />
                  {t('setup.restartAndVerify', 'Restart & verify online')}
                </Button>
                <Button
                  variant="secondary"
                  disabled={restartPending}
                  onClick={handleCheckStatus}
                  className="w-full sm:w-auto"
                >
                  <SearchCheck size={14} aria-hidden />
                  {t('setup.checkStatus', 'Check status')}
                </Button>
              </>
            )}
            <Button
              variant={savedResult.allow_from_closed ? 'primary' : 'ghost'}
              disabled={restartPending}
              onClick={() => onComplete({ ready: false, saved: savedResult })}
              className="w-full sm:w-auto"
            >
              {savedResult.allow_from_closed
                ? t('common.close', 'Close')
                : t('setup.restartLater', 'Restart later')}
            </Button>
          </div>
        </div>
      )}

      {/* VERIFYING LIVE HEALTH */}
      {phase === 'verifying' && savedResult && (
        <div role="status" aria-live="polite" className="flex flex-col items-center gap-3 py-5 text-center">
          <Loader2 size={34} className="animate-spin text-accent" aria-hidden />
          <p className="text-sm font-medium text-gray-900 dark:text-white">
            {verifyStatusMessage(verifyStatus)}
          </p>
          {verifyReason && verifyStatus !== 'service_unreachable' && (
            <p className="text-xs text-gray-500 dark:text-gray-400 max-w-sm break-words">
              {verifyReason}
            </p>
          )}
          <Button
            variant="ghost"
            size="sm"
            onClick={() => {
              flowGenRef.current += 1;
              stopPendingOps();
              setPhase('saved');
            }}
          >
            {t('common.cancel', 'Cancel')}
          </Button>
        </div>
      )}

      {/* VERIFICATION FAILED / TIMEOUT — SAFE RECOVERY WITHOUT RE-SCAN */}
      {phase === 'verify_failed' && savedResult && verifyFailure && (
        <div className="flex flex-col items-center gap-3 py-2 text-center">
          {verifyFailure.kind === 'unavailable' ? (
            <XCircle size={40} className="text-red-500" aria-hidden />
          ) : (
            <AlertTriangle size={40} className="text-amber-500" aria-hidden />
          )}

          <div role="alert" className="space-y-1.5 max-w-sm">
            <p
              className={cn(
                'text-sm font-semibold',
                verifyFailure.kind === 'unavailable'
                  ? 'text-red-700 dark:text-red-300'
                  : 'text-amber-800 dark:text-amber-300',
              )}
            >
              {verifyFailure.kind === 'unavailable'
                ? t('setup.verifyUnavailableTitle', 'Target bot failed to connect')
                : t('setup.verifyTimeoutTitle', 'Could not confirm target bot online yet')}
            </p>
            <p className="text-xs text-gray-600 dark:text-gray-400">
              {verifyFailure.kind === 'unavailable'
                ? verifyFailure.reason || verifyStatusMessage('unavailable')
                : verifyFailure.lastStatus === 'service_unreachable'
                  ? t(
                      'setup.verifyTimeoutUnreachableHint',
                      'The local service is still unreachable. Start or restart cc-connect-next, then check status again — your bot is already saved and does not need to be scanned again.',
                    )
                  : t(
                      'setup.verifyTimeoutPendingHint',
                      'Your bot is saved, but live readiness is not confirmed yet ({{state}}). You can check again or restart without scanning again.',
                      { state: verifyStatusMessage(verifyFailure.lastStatus) },
                    )}
            </p>
          </div>

          <div className="flex flex-col sm:flex-row flex-wrap justify-center gap-2 w-full pt-1">
            <Button onClick={handleCheckStatus} className="w-full sm:w-auto">
              <SearchCheck size={14} aria-hidden />
              {t('setup.checkAgainNoRescan', 'Check status again')}
            </Button>
            <Button
              variant="secondary"
              loading={restartPending}
              onClick={handleRestartAndVerify}
              className="w-full sm:w-auto"
            >
              <RotateCcw size={14} aria-hidden />
              {t('setup.restartAgain', 'Restart again')}
            </Button>
            <Button
              variant="ghost"
              onClick={() => onComplete({ ready: false, saved: savedResult })}
              className="w-full sm:w-auto"
            >
              {t('setup.restartLater', 'Restart later')}
            </Button>
          </div>
        </div>
      )}

      {/* BOT ONLINE, BUT REQUIRED LARK-CLI NOT READY — DO NOT UNLOCK COMPLETE */}
      {phase === 'tools_pending' && savedResult && (
        <div className="flex flex-col items-center gap-3 py-2 text-center">
          <AlertTriangle size={44} className="text-amber-500" aria-hidden />
          <div className="space-y-1">
            <p className="text-base font-semibold text-amber-800 dark:text-amber-300">
              {t('setup.readyPendingLarkCliTitle', 'Bot is online, but official lark-cli still needs setup')}
            </p>
            <p className="text-xs text-gray-600 dark:text-gray-400 max-w-sm">
              {toolsCheckState === 'binding_mismatch'
                ? t(
                    'setup.larkCliBindingMismatchHint',
                    'The saved bot binding changed or no longer matches this project. Refresh the project or inspect bindings locally before continuing.',
                  )
                : toolsCheckState === 'unknown'
                  ? t(
                      'setup.larkCliUnknownReason',
                      'Could not confirm official lark-cli readiness yet. Check your local service and try re-checking without scanning again.',
                    )
                  : t(
                      'setup.readySubtitle',
                      'Project "{{project}}" is connected on {{domain}} as {{bot}}.',
                      {
                        project: savedResult.project,
                        domain: effectiveDomain,
                        bot: displayBotName,
                      },
                    )}
            </p>
          </div>

          <div
            role="alert"
            className="w-full text-left rounded-xl border border-amber-200 dark:border-amber-500/30 bg-amber-50/90 dark:bg-amber-950/30 p-3 text-xs space-y-1"
          >
            <p className="font-semibold text-amber-800 dark:text-amber-300">
              {t('setup.larkCliNotReadyTitle', 'Required official lark-cli is not ready yet')}
            </p>
            {savedResult.lark_cli_reason && (
              <p className="text-amber-700 dark:text-amber-200/90 break-words">
                {savedResult.lark_cli_reason}
              </p>
            )}
            {savedResult.lark_cli_remediation && (
              <p className="text-gray-700 dark:text-gray-300 break-words">
                {savedResult.lark_cli_remediation}
              </p>
            )}
          </div>

          <div className="flex flex-col sm:flex-row flex-wrap justify-center gap-2 w-full pt-1">
            <Button
              loading={toolsRecheckPending}
              onClick={handleRecheckTools}
              className="w-full sm:w-auto"
            >
              <SearchCheck size={14} aria-hidden />
              {t('setup.recheckLarkCli', 'Re-check Lark CLI')}
            </Button>
            <Button
              variant="ghost"
              onClick={() => onComplete({ ready: false, saved: savedResult })}
              className="w-full sm:w-auto"
            >
              {t('setup.restartLater', 'Restart later')}
            </Button>
          </div>
        </div>
      )}

      {/* VERIFIED READY — UNLOCK DM ENTRY (ONLY WHEN BOTH BOT & LARK-CLI ARE VERIFIED) */}
      {phase === 'ready' && savedResult && evaluateWebOnboardingReadiness(savedResult).complete && (
        <div className="flex flex-col items-center gap-3 py-2 text-center">
          <CheckCircle2 size={44} className="text-emerald-500" aria-hidden />
          <div className="space-y-1">
            <p className="text-base font-semibold text-emerald-700 dark:text-emerald-400">
              {t('setup.readyTitle', 'Bot is online and verified!')}
            </p>
            <p className="text-xs text-gray-600 dark:text-gray-400 max-w-sm">
              {t(
                'setup.readySubtitle',
                'Project "{{project}}" is connected on {{domain}} as {{bot}}.',
                {
                  project: savedResult.project,
                  domain: effectiveDomain,
                  bot: displayBotName,
                },
              )}
            </p>
          </div>

          <div className="w-full rounded-xl border border-emerald-200/80 dark:border-emerald-500/20 bg-emerald-50/70 dark:bg-emerald-950/20 p-3 text-xs text-left space-y-1">
            <p className="font-medium text-emerald-900 dark:text-emerald-300">
              {t(
                'setup.firstTaskPrompt',
                'Open the bot private chat below and send your first real task yourself.',
              )}
            </p>
            <p className="text-emerald-800/80 dark:text-emerald-200/75">
              {t(
                'setup.noAutoSendNote',
                'Codex on Lark does not send a test task on your behalf — receiving a real reply confirms the end-to-end loop.',
              )}
            </p>
          </div>

          <div className="flex flex-col sm:flex-row flex-wrap justify-center gap-2 w-full pt-1">
            {safeDmUrl && (
              <a
                href={safeDmUrl}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex items-center justify-center gap-2 px-4 py-2 text-sm rounded-lg font-medium transition-all duration-200 bg-accent text-white dark:text-black hover:bg-accent-dim w-full sm:w-auto"
              >
                <ExternalLink size={14} aria-hidden />
                {t('setup.openBotDM', 'Open {{bot}} private chat', { bot: displayBotName })}
              </a>
            )}
            <Button
              variant={safeDmUrl ? 'secondary' : 'primary'}
              onClick={() => onComplete({ ready: true, saved: savedResult })}
              className="w-full sm:w-auto"
            >
              {t('setup.done', 'Done')}
            </Button>
          </div>
        </div>
      )}

      {/* PRE-SAVE FAILURE STATES */}
      {phase === 'expired' && (
        <div role="alert" className="flex flex-col items-center gap-3 py-4 text-center">
          <XCircle size={42} className="text-amber-500" aria-hidden />
          <p className="text-sm font-medium text-amber-700 dark:text-amber-400">
            {t('setup.expired', 'QR code expired.')}
          </p>
          <Button onClick={handleRetryScan}>
            <RefreshCw size={14} aria-hidden /> {t('setup.retry', 'Retry')}
          </Button>
        </div>
      )}

      {phase === 'denied' && (
        <div role="alert" className="flex flex-col items-center gap-3 py-4 text-center">
          <XCircle size={42} className="text-red-500" aria-hidden />
          <p className="text-sm font-medium text-red-600 dark:text-red-400">
            {t('setup.denied', 'Authorization was denied.')}
          </p>
          <Button onClick={handleRetryScan}>
            <RefreshCw size={14} aria-hidden /> {t('setup.retry', 'Retry')}
          </Button>
        </div>
      )}

      {phase === 'error' && (
        <div role="alert" className="flex flex-col items-center gap-3 py-4 text-center">
          <XCircle size={42} className="text-red-500" aria-hidden />
          <p className="text-sm text-red-600 dark:text-red-400 max-w-sm break-words">{error}</p>
          <Button onClick={handleRetryScan}>
            <RefreshCw size={14} aria-hidden /> {t('setup.retry', 'Retry')}
          </Button>
        </div>
      )}

      {phase !== 'saving' &&
        phase !== 'save_uncertain' &&
        phase !== 'saved' &&
        phase !== 'verifying' &&
        phase !== 'verify_failed' &&
        phase !== 'ready' && (
          <div className="flex justify-center">
            <Button
              variant="ghost"
              size="sm"
              onClick={() => {
                cancelledRef.current = true;
                flowGenRef.current += 1;
                stopPendingOps();
                onCancel();
              }}
            >
              {t('common.cancel')}
            </Button>
          </div>
        )}
    </div>
  );
}

function sleep(ms: number) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}
