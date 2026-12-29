import api from './client';
import type { AgentCapabilityManifest } from './projects';

export interface CronJob {
  id: string;
  project: string;
  session_key: string;
  cron_expr: string;
  prompt: string;
  exec: string;
  work_dir: string;
  description: string;
  enabled: boolean;
  silent: boolean;
  mute: boolean;
  session_mode: string;
  mode: string;
  model?: string;
  reasoning_effort?: string;
  backend?: string;
  timeout_mins: number | null;
  created_at: string;
  last_run: string;
  last_error: string;
}

export type CronCapabilities = Pick<AgentCapabilityManifest, 'runtime'> & {
  tools?: { id: string; parameters?: { name: string; allowed_values?: string[] }[] }[];
};

export const getCronCapabilities = (project: string) =>
  api.get<CronCapabilities>(`/projects/${project}/capabilities`, { sections: 'runtime,tools' });

export const listCronJobs = (project?: string) =>
  api.get<{ jobs: CronJob[] }>('/cron', project ? { project } : undefined);
export const createCronJob = (body: Partial<CronJob>) => api.post<CronJob>('/cron', body);
export const updateCronJob = (id: string, fields: Record<string, any>) => api.patch<CronJob>(`/cron/${id}`, fields);
export const deleteCronJob = (id: string) => api.delete(`/cron/${id}`);
export const triggerCronJob = (id: string) => api.post<{ id: string; status: string }>(`/cron/${id}/exec`);

// The list and history deliberately omit the full editor definition, target,
// agent identity, diagnostics and command output.
export type CronSchedule = Pick<CronJob,
  'id' | 'project' | 'description' | 'cron_expr' | 'enabled' | 'mute' | 'silent' |
  'model' | 'reasoning_effort' | 'backend'> & {
  shell: boolean;
  last_run?: string;
  last_failed?: boolean;
  next_run?: string;
};

export interface CronRun {
  run_id: string;
  trigger: 'scheduled' | 'manual' | 'retry' | 'unknown';
  started_at: string;
  scheduler_finished_at?: string;
  scheduler_duration_ms?: number;
  scheduler_status: 'running' | 'succeeded' | 'failed' | 'interrupted' | 'timed_out' | 'unknown';
  execution_status: 'not_started' | 'running' | 'succeeded' | 'failed' | 'unknown';
  execution_started_at?: string;
  execution_finished_at?: string;
  execution_duration_ms?: number;
  terminal_status?: 'succeeded' | 'failed' | 'unknown';
  delivery_status: 'sent' | 'muted' | 'not_sent' | 'unconfirmed' | 'unknown';
  reason?: string;
  session_id?: string;
  can_retry: boolean;
}

export interface CronRunsPage {
  available: boolean;
  runs: CronRun[];
  has_more?: boolean;
}

export const listCronSchedules = (signal?: AbortSignal) =>
  api.get<{ jobs: CronSchedule[] }>('/cron/schedules', undefined, { signal });

export const listCronRuns = (job: CronSchedule, before?: string, signal?: AbortSignal) =>
  api.get<CronRunsPage>(`/cron/${encodeURIComponent(job.id)}/runs`,
    { project: job.project, ...(before ? { before } : {}) }, { signal });

export const retryCronRun = (job: CronSchedule, runID: string) =>
  api.post<{ run_id: string; status: string }>(`/cron/${encodeURIComponent(job.id)}/runs/${encodeURIComponent(runID)}/retry`,
    { project: job.project, confirm: true });
