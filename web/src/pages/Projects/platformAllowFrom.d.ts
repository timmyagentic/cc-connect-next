import type { PlatformConfigInfo } from '@/api/projects';

export interface PlatformAllowFromEntry {
  index: number;
  allowFrom: string;
}

export interface PlatformAllowFromGroup {
  type: string;
  count: number;
  editable: boolean;
  conflicting: boolean;
  initialValue: string;
  entries: PlatformAllowFromEntry[];
}

export function buildPlatformAllowFromGroups(
  platformConfigs?: PlatformConfigInfo[],
): PlatformAllowFromGroup[];

export function buildDirtyPlatformAllowFromPatch(
  groups: PlatformAllowFromGroup[],
  editedValues: Record<string, string>,
): Record<string, string> | undefined;
