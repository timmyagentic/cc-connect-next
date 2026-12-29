import api from './client';

export interface FeishuBeginResponse {
  device_code: string;
  qr_url: string;
  interval: number;
  expires_in: number;
}

export interface FeishuPollResponse {
  status: 'pending' | 'completed' | 'denied' | 'expired' | 'error';
  base_url?: string;
  app_id?: string;
  app_secret?: string;
  platform?: 'feishu' | 'lark' | string;
  owner_open_id?: string;
  slow_down?: boolean;
  error?: string;
}

export const setupFeishuBegin = () =>
  api.post<FeishuBeginResponse>('/setup/feishu/begin', {});

export const setupFeishuPoll = (deviceCode: string, baseUrl?: string) =>
  api.post<FeishuPollResponse>('/setup/feishu/poll', { device_code: deviceCode, base_url: baseUrl });

export type FeishuSetupSaveMode = 'create' | 'add';

export type FeishuAllowFromScope =
  | 'owner_only'
  | 'group_and_app_availability'
  | 'closed'
  | 'configured';

export interface FeishuSetupSaveResponse {
  project: string;
  platform_type: 'feishu' | 'lark' | string;
  binding_fingerprint: string;
  bot_name?: string;
  bot_open_url?: string;
  work_dir?: string;
  agent_type?: string;
  agent_mode?: string;
  allow_from_scope?: FeishuAllowFromScope;
  allow_from_closed?: boolean;
  owner_verified?: boolean;
  created?: boolean;
  config_saved: boolean;
  restart_required: boolean;
  lark_cli_ready?: boolean;
  lark_cli_status?: string;
  lark_cli_reason?: string;
  lark_cli_remediation?: string;
  message: string;
}

export interface FeishuSetupVerifyToolsRequest {
  project: string;
  platform_type: string;
  binding_fingerprint: string;
}

export interface FeishuSetupVerifyToolsResponse {
  project: string;
  platform_type: string;
  binding_fingerprint: string;
  binding_matched: boolean;
  lark_cli_ready: boolean;
  lark_cli_status: string;
  lark_cli_reason?: string;
  lark_cli_remediation?: string;
}

export const setupFeishuSave = (
  body: {
    project: string; app_id: string; app_secret: string; platform_type: string;
    owner_open_id?: string; work_dir?: string; agent_type?: string; mode?: FeishuSetupSaveMode;
  },
  options?: { signal?: AbortSignal },
) => api.post<FeishuSetupSaveResponse>('/setup/feishu/save', body, options);

export const setupFeishuVerifyTools = (
  body: FeishuSetupVerifyToolsRequest,
  options?: { signal?: AbortSignal },
) => api.post<FeishuSetupVerifyToolsResponse>('/setup/feishu/verify-tools', body, options);
