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
