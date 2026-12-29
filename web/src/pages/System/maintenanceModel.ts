import type { Bot } from '@/api/bots';
import type { MaintenanceState, Notice, UpdatePlan } from '@/api/maintenance';
import type { RuntimeHealthResponse } from '@/api/status';

export function updateBusy(state: MaintenanceState) {
  return state.reason === 'busy' || !['idle', 'up_to_date', 'available', 'expired', 'completed', 'cancelled', 'failed'].includes(state.update.stage);
}

export function serviceBusy(state: MaintenanceState) {
  return state.active_tasks !== 0 || updateBusy(state);
}

export function planFor({ update, channel, reason }: MaintenanceState): UpdatePlan | null {
  if (reason || update.stage !== 'available' || !update.can_confirm || !update.id || !update.target_version) return null;
  if (channel !== 'stable' && channel !== 'beta') return null;
  if (update.expires_at && !(Date.parse(update.expires_at) > Date.now())) return null;
  return { id: update.id, channel, target_version: update.target_version };
}

export function cancelId({ update }: MaintenanceState) {
  return update.can_cancel && update.id && ['checking', 'available', 'waiting'].includes(update.stage) ? update.id : null;
}

export function canSaveNotice(item: Notice, binding: string) {
  return item.can_save && binding !== item.binding &&
    (binding === '' || item.bots.filter(bot => bot.binding === binding).length === 1);
}

function version(value?: string) {
  return value?.trim().replace(/^v/, '');
}

export function targetRunning(plan: UpdatePlan, { current_version, channel, update }: MaintenanceState) {
  return (update.stage === 'completed' || update.stage === 'idle') && !update.connections_pending &&
    (!update.id || update.id === plan.id) && (!update.target_version || version(update.target_version) === version(plan.target_version)) &&
    channel === plan.channel && version(current_version) === version(plan.target_version);
}

export type Target = Pick<Bot, 'project' | 'platform' | 'name' | 'binding_fingerprint'>;
export interface Baseline {
  before: string;
  bots: Target[];
  plan?: UpdatePlan;
}

// Match against the disk inventory, including new bots absent from the old service.
// Aggregate ready also permits standby in some runtimes; this check does not.
export function verifyHealth(before: string, bots: Target[], health: RuntimeHealthResponse) {
  const restarted = !!health.started_at && Date.parse(health.started_at) > Date.parse(before);
  const projects = restarted ? health.projects : [];
  const results = bots.map(bot => {
    const project = projects.find(item => item.name === bot.project);
    const matches = project?.platforms.filter(platform => platform.name === bot.platform &&
      !!bot.binding_fingerprint && platform.binding_fingerprint === bot.binding_fingerprint);
    const state = matches?.length === 1 ? matches[0].state : 'not_loaded';
    return { ...bot, state };
  });
  const identities = new Set(bots.map(bot => JSON.stringify([bot.project, bot.platform, bot.binding_fingerprint])));
  const ready = restarted && health.ready === true && results.length > 0 && identities.size === bots.length &&
    results.every(bot => bot.state === 'ready') && projects.every(project => project.ready && project.platforms.length > 0) &&
    // /web setup also attaches a Bridge transport. It participates in the
    // service health verdict but is not a configured bot to be matched.
    projects.reduce((count, project) => count + project.platforms.filter(p =>
      p.name !== 'bridge' || !!p.binding_fingerprint).length, 0) === bots.length;
  return { restarted, ready, results };
}

export type Proof = ReturnType<typeof verifyHealth>;

function delay(ms: number, signal: AbortSignal) {
  return new Promise<void>(resolve => {
    const timer = setTimeout(finish, ms);
    function finish() {
      clearTimeout(timer);
      signal.removeEventListener('abort', finish);
      resolve();
    }
    signal.addEventListener('abort', finish, { once: true });
  });
}

// Only invoked by an explicit action. Each retry is read-only and shares the
// original baseline; a lost POST response is not a reason to reissue it.
export async function verifyService(
  { before, bots, plan }: Baseline,
  signal: AbortSignal,
  readState: (signal: AbortSignal) => Promise<MaintenanceState>,
  readHealth: (signal: AbortSignal) => Promise<RuntimeHealthResponse>,
  onState: (state: MaintenanceState) => void,
  onProof: (proof: Proof) => void,
  attempts = 12,
) {
  const deadline = Date.now() + 25000;
  for (let attempt = 0; attempt < attempts && !signal.aborted; attempt++) {
    if (attempt) await delay(1500, signal);
    const remaining = deadline - Date.now();
    if (signal.aborted || remaining <= 0) break;
    const request = AbortSignal.any([signal, AbortSignal.timeout(Math.min(remaining, 4000))]);
    try {
      let pendingConnections = false;
      if (plan) {
        const current = await readState(request);
        if (request.aborted) continue;
        onState(current);
        if (current.update.id && current.update.id !== plan.id) return 'changed';
        if (['failed', 'cancelled', 'expired'].includes(current.update.stage)) return 'stopped';
        pendingConnections = !!current.update.connections_pending;
        if (!pendingConnections && !targetRunning(plan, current)) continue;
      }
      const health = await readHealth(request);
      if (request.aborted) continue;
      const proof = verifyHealth(before, bots, health);
      onProof(proof);
      if (!pendingConnections && proof.ready) return 'verified';
    } catch {
      // Brief disconnects are expected during replacement. A timeout remains unverified.
    }
  }
  return 'unverified';
}
