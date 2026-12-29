import api from './client';

export interface AccessBot {
  type: string;
  binding_fingerprint: string;
  editable: boolean;
  allow_from: string;
  allow_chat: string;
  group_only: boolean;
}

export interface AccessRole {
  user_ids: string[];
  disabled_commands: string[];
  rate_limit?: { max_messages: number; window_secs: number };
}

export interface AccessUsers {
  default_role: string;
  roles: Record<string, AccessRole>;
}

export interface AccessProject {
  name: string;
  editable: boolean;
  bots: AccessBot[];
  admin_from: string;
  disabled_commands: string[];
  mode: string;
  modes: string[];
  users: AccessUsers | null;
  restart_required: boolean;
  reload_required: boolean;
}

export interface AccessSnapshot {
  revision: string;
  projects: AccessProject[];
  commands: string[];
  restart_required: boolean;
  reload_required: boolean;
}

export type AccessRisk = 'allow_from' | 'allow_chat' | 'admin_from' | 'full_access' | 'role_wildcard' | 'clear_roles';

export interface AccessPatch {
  project: string;
  revision: string;
  bot?: Pick<AccessBot, 'type' | 'binding_fingerprint'> & Partial<Pick<AccessBot, 'allow_from' | 'allow_chat'>>;
  admin_from?: string;
  disabled_commands?: string[];
  mode?: string;
  users?: AccessUsers;
  confirm_risks?: AccessRisk[];
}

export const readAccess = (signal: AbortSignal) => api.get<AccessSnapshot>('/access', undefined, { signal });
export const saveAccess = (patch: AccessPatch, signal: AbortSignal) =>
  api.request<AccessSnapshot>('PATCH', '/access', patch, undefined, { signal });
