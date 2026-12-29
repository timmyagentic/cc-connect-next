import { useCallback, useEffect, useRef, useState } from 'react';
import { ApiError } from '@/api/client';
import { listBots } from '@/api/bots';
import { getHealth, reloadConfig, restartSystem } from '@/api/status';
import { cancelUpdate, checkUpdate, confirmUpdate, getMaintenance, saveNotice, type MaintenanceState, type UpdatePlan } from '@/api/maintenance';
import { canSaveNotice, cancelId, planFor, serviceBusy, verifyService, type Baseline, type Proof } from './maintenanceModel';

type Action = 'load' | 'check' | 'confirm' | 'cancel' | 'reload' | 'restart' | 'notice' | 'verify';
type Feedback = 'unverified' | 'verified' | 'changed' | 'loadError' | 'actionError' | 'serviceBusy'
  | 'reloaded' | 'noReload' | 'accessRestart' | 'noticeSaved' | 'unknownResult' | 'requested';

const bounded = (signal: AbortSignal, ms = 10000) => AbortSignal.any([signal, AbortSignal.timeout(ms)]);
const readHealth = (signal: AbortSignal) => getHealth({ signal });

export function useMaintenance() {
  const [state, setState] = useState<MaintenanceState>();
  const [action, setAction] = useState<Action>();
  const [feedback, setFeedback] = useState<Feedback>();
  const [detail, setDetail] = useState('');
  const [pending, setPending] = useState<Baseline>();
  const [proof, setProof] = useState<Proof>();
  const current = useRef<AbortController | null>(null);

  const run = useCallback(async (kind: Action, work: (signal: AbortSignal) => Promise<void>) => {
    const previous = current.current;
    if (previous && kind !== 'cancel') return;
    const request = new AbortController();
    current.current = request;
    setAction(kind);
    setFeedback(undefined);
    setDetail('');
    setProof(undefined);
    try {
      await work(request.signal);
    } catch (error) {
      if (request.signal.aborted || current.current !== request) return;
      if (kind === 'load') setFeedback('loadError');
      else if (kind === 'reload' && error instanceof ApiError && error.message === 'access_restart_required') setFeedback('accessRestart');
      else if (error instanceof ApiError && error.status === 409) setFeedback('changed');
      else setFeedback('actionError');
    } finally {
      // Aborting a synchronous check before /cancel can invalidate its ID.
      previous?.abort();
      if (current.current === request) {
        current.current = null;
        request.abort();
        setAction(undefined);
      }
    }
  }, []);

  const load = useCallback(() => run('load', async signal => {
    const data = await getMaintenance(bounded(signal));
    if (!signal.aborted) setState(data);
  }), [run]);

  useEffect(() => {
    void load();
    return () => {
      current.current?.abort();
      current.current = null;
    };
  }, [load]);

  function check() {
    if (!state?.can_check) return;
    void run('check', async signal => {
      // The check is synchronous. Read its server ID once so it can be cancelled.
      const timer = setTimeout(async () => {
        try {
          const progress = await getMaintenance(bounded(signal));
          if (current.current?.signal === signal && progress.update.stage === 'checking') setState(progress);
        } catch { /* The original request still owns the result. */ }
      }, 600);
      try {
        const result = await checkUpdate(bounded(signal, 50000));
        if (current.current?.signal === signal) setState(result);
      } finally {
        clearTimeout(timer);
      }
    });
  }

  const stale = feedback === 'loadError' || feedback === 'actionError' || feedback === 'changed';
  const locked = !!action || !!pending || stale;
  const id = state && cancelId(state);
  const cancelable = !stale && id && (!pending || pending.plan?.id === id) &&
    (!action || action === 'verify' || (action === 'check' && state.update.stage === 'checking'));

  function cancel() {
    if (!cancelable || !id) return;
    if (action === 'verify') current.current?.abort();
    void run('cancel', async signal => {
      const result = await cancelUpdate(id, bounded(signal));
      if (signal.aborted) return;
      setState(result);
      if (result.update.stage === 'cancelled') setPending(undefined);
      else if (pending) await verify(pending, signal);
    });
  }

  const verify = useCallback(async (baseline: Baseline, signal: AbortSignal) => {
    setAction('verify');
    const outcome = await verifyService(baseline, signal, getMaintenance, readHealth, setState, setProof);
    if (signal.aborted) return;
    if (outcome !== 'unverified') setPending(undefined);
    setFeedback(outcome === 'stopped' ? undefined : outcome);
    if (outcome === 'verified' && !baseline.plan) {
      try {
        const fresh = await getMaintenance(bounded(signal));
        if (!signal.aborted) setState(fresh);
      } catch {
        if (!signal.aborted) setFeedback('loadError');
      }
    }
  }, []);

  function restart(plan?: UpdatePlan) {
    void run(plan ? 'confirm' : 'restart', async signal => {
      const preflight = bounded(signal);
      const [health, inventory, fresh] = await Promise.all([
        readHealth(preflight), listBots(preflight), getMaintenance(preflight),
      ]);
      if (signal.aborted) return;
      setState(fresh);
      if (!health.started_at || !Number.isFinite(Date.parse(health.started_at))) throw new Error('Missing baseline');
      if (plan) {
        const latest = planFor(fresh);
        if (!latest || latest.id !== plan.id || latest.channel !== plan.channel || latest.target_version !== plan.target_version) {
          setFeedback('changed');
          return;
        }
      } else if (serviceBusy(fresh)) { setFeedback('serviceBusy'); return; }
      const baseline: Baseline = { before: health.started_at, plan, bots: inventory.bots.filter(bot => bot.configured)
        .map(({ name, platform, project, binding_fingerprint }) => ({ name, platform, project, binding_fingerprint })) };
      try {
        if (plan) {
          const result = await confirmUpdate(plan, bounded(signal));
          if (!signal.aborted) setState(result);
        } else {
          await restartSystem(undefined, { signal: bounded(signal) });
        }
        if (!signal.aborted) setFeedback('requested');
      } catch (error) {
        if (signal.aborted || error instanceof ApiError) throw error;
        setFeedback('unknownResult');
      }
      if (signal.aborted) return;
      setPending(baseline);
      await verify(baseline, signal);
    });
  }

  function reload() {
    void run('reload', async signal => {
      const fresh = await getMaintenance(bounded(signal));
      if (signal.aborted) return;
      setState(fresh);
      if (serviceBusy(fresh)) { setFeedback('serviceBusy'); return; }
      const result = await reloadConfig({ signal: bounded(signal) });
      if (signal.aborted) return;
      const names = result.projects_updated || [];
      setFeedback(names.length ? 'reloaded' : 'noReload');
      setDetail(names.join(', '));
    });
  }

  function notice(project: string, binding: string) {
    const displayed = state?.notices.find(item => item.project === project);
    if (locked || !displayed || !canSaveNotice(displayed, binding)) return;
    void run('notice', async signal => {
      const fresh = await getMaintenance(bounded(signal));
      if (signal.aborted) return;
      const item = fresh.notices.find(item => item.project === project);
      if (!item || item.binding !== displayed.binding || !canSaveNotice(item, binding)) {
        setFeedback('changed');
        return;
      }
      const result = await saveNotice(project, binding, displayed.binding, bounded(signal));
      if (signal.aborted) return;
      setState(result);
      setFeedback(result.notices.some(item => item.project === project && item.binding === binding) ? 'noticeSaved' : 'changed');
      setDetail(project);
    });
  }

  const refresh = useCallback(() => {
    if (pending) void run('verify', signal => verify(pending, signal));
    else void load();
  }, [pending, run, verify, load]);

  useEffect(() => {
    window.addEventListener('cc:refresh', refresh);
    return () => window.removeEventListener('cc:refresh', refresh);
  }, [refresh]);

  return { state, action, feedback, detail, proof, pending, locked, stale, refresh, check, cancelable, cancel, restart, reload, notice };
}
