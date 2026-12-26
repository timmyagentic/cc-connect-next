// The directory belongs to the server, which may use a different OS than the browser.
export function projectNameForDirectory(directory: string, existing: string[]): string {
  const path = directory.trim().replace(/\\/g, '/');
  if (!/^(?:[a-z]:)?\/+[^/]/i.test(path)) return '';
  const folder = path.split('/').filter(Boolean).pop()!;
  if (folder === '.' || folder === '..') return '';
  const base = folder.replace(/[^a-z0-9_-]+/gi, '-').replace(/^-+|-+$/g, '') || 'my-project';
  const names = new Set(existing);
  let name = base;
  for (let suffix = 2; names.has(name); suffix++) name = `${base}-${suffix}`;
  return name;
}

// Only accept a bot AppLink. No redirects, extra parameters, credentials or fragments.
export function botChatUrl(value?: string, appId?: string): string | undefined {
  const match = typeof value === 'string' &&
    /^https:\/\/applink\.(?:feishu\.cn|larksuite\.com)\/client\/bot\/open\?appId=(cli_[a-zA-Z0-9]+)$/.exec(value);
  if (!match || (appId !== undefined && match[1] !== appId)) return undefined;
  return value;
}

export function pairingTask(code: string, task: string) {
  return code + ' ' + task;
}

function formatProjectFlag(project: string): string {
  if (/^[A-Za-z0-9._-]+$/.test(project)) return project;
  return "'" + project.replace(/'/g, "'\\''") + "'";
}

// Compute the exact CLI command(s) for any pending Feishu/Lark platforms.
// Index is 1-based among feishu/lark entries only, matching --platform-index.
export function pendingFeishuCLICommands(
  project: string,
  platforms?: { type: string; pairing_pending?: boolean }[],
): string[] {
  const name = project.trim();
  if (!name || !platforms?.length) return [];
  let feishuCount = 0;
  const pendingIndexes: number[] = [];
  for (const p of platforms) {
    if (p.type !== 'feishu' && p.type !== 'lark') continue;
    feishuCount++;
    if (p.pairing_pending) pendingIndexes.push(feishuCount);
  }
  if (pendingIndexes.length === 0) return [];
  const base = `cc-connect-next feishu setup --project ${formatProjectFlag(name)}`;
  if (feishuCount === 1) return [base];
  return pendingIndexes.map((idx) => `${base} --platform-index ${idx}`);
}
