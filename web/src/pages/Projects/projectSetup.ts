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
