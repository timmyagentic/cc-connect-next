import api from './client';

export interface SystemStatus {
  version: string;
  uptime_seconds: number;
  connected_platforms: string[];
  projects_count: number;
  bridge_adapters: { platform: string; project: string; capabilities: string[] }[];
}

export interface RuntimePlatformHealth {
  name: string;
  state: 'starting' | 'ready' | 'standby' | 'unavailable';
  binding_fingerprint?: string;
  reason?: string;
}

export interface RuntimeProjectHealth {
  name: string;
  ready: boolean;
  platforms: RuntimePlatformHealth[];
}

export interface RuntimeHealthResponse {
  ready: boolean;
  started_at?: string;
  uptime_seconds?: number;
  projects: RuntimeProjectHealth[];
}

export const getStatus = (signal?: AbortSignal) => api.get<SystemStatus>('/status', undefined, { signal });
export const getHealth = (options?: { signal?: AbortSignal }) =>
  api.get<RuntimeHealthResponse>('/health', undefined, options);
export const restartSystem = (
  body?: { session_key?: string; platform?: string },
  options?: { signal?: AbortSignal },
) => api.post('/restart', body, options);
export const reloadConfig = (options?: { signal?: AbortSignal }) =>
  api.post<{ message: string; projects_added?: string[]; projects_removed?: string[]; projects_updated: string[] }>('/reload', undefined, options);
