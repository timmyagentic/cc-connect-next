import api from './client';

export type UpdateStage = 'idle' | 'checking' | 'up_to_date' | 'available' | 'expired' | 'waiting'
  | 'downloading' | 'verifying-package' | 'installing' | 'verifying' | 'restarting' | 'completed' | 'failed' | 'cancelled';

export interface UpdatePlan {
  id: string;
  channel: 'stable' | 'beta';
  target_version: string;
}

export interface Notice {
  project: string;
  binding: string;
  selected: string;
  admin_count: number;
  admin_hints: string[];
  can_save: boolean;
  reason?: 'disabled' | 'no_admin' | 'missing_binding' | 'ambiguous' | 'unsupported' | 'offline';
  bots: { binding: string; platform: string; hint: string; ready: boolean }[];
}

export interface MaintenanceState {
  current_version: string;
  installation: 'standalone' | 'npm' | 'unknown';
  channel: UpdatePlan['channel'];
  active_tasks: number;
  notice_enabled: boolean;
  can_check: boolean;
  reason?: 'dev_build' | 'unavailable' | 'busy' | 'channel_mismatch';
  update: {
    stage: UpdateStage;
    id?: string;
    target_version?: string;
    archive_asset?: string;
    notes?: string;
    expires_at?: string;
    can_confirm: boolean;
    can_cancel: boolean;
    reason?: 'check_failed' | 'plan_mismatch' | 'plan_expired' | 'preflight_failed' | 'wait_timeout'
      | 'install_failed' | 'verification_failed' | 'restart_failed' | 'version_mismatch' | 'interrupted'
      | 'npm_scripts_blocked' | 'persistence_failed' | 'timeout';
    recovery?: 'check_again' | 'check_installation' | 'restore_backup' | 'restart_manually';
    connections_pending?: boolean;
  };
  notices: Notice[];
}

export const getMaintenance = (signal: AbortSignal) =>
  api.get<MaintenanceState>('/maintenance', undefined, { signal });
export const checkUpdate = (signal: AbortSignal) =>
  api.post<MaintenanceState>('/maintenance/check', {}, { signal });
export const confirmUpdate = ({ id, channel, target_version }: UpdatePlan, signal: AbortSignal) =>
  api.post<MaintenanceState>('/maintenance/confirm', { id, channel, target_version }, { signal });
export const cancelUpdate = (id: string, signal: AbortSignal) =>
  api.post<MaintenanceState>('/maintenance/cancel', { id }, { signal });
export const saveNotice = (project: string, binding: string, previous: string, signal: AbortSignal) =>
  api.request<MaintenanceState>('PATCH', '/maintenance/notice', { project, binding, previous }, undefined, { signal });
