import type { CronRun } from '@/api/cron';

export function runTime(value: string | undefined, locale: string): string;
export function runDuration(ms: number | undefined, locale: string): string;
export function resultPath(project: string, run: CronRun): string;
export function canRetryRun(run: CronRun): boolean;
export function retryFailureNotice(error: unknown): 'rejected' | 'uncertain';
