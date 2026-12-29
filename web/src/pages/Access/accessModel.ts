import type { AccessBot, AccessPatch, AccessProject, AccessRisk, AccessSnapshot, AccessUsers } from '@/api/access';

// Deep links may omit the platform only if the fingerprint is unambiguous
// within the requested project. Never retarget a stale or malformed link.
export function resolveScope(projects: AccessProject[], query: URLSearchParams) {
  const name = query.get('project');
  const type = query.get('platform');
  const fingerprint = query.get('bot');
  const malformed = ['project', 'platform', 'bot'].some(k => query.getAll(k).length > 1 || query.get(k) === '');
  const matches = name ? projects.filter(p => p.name === name) : projects;
  const project = !malformed && matches.length === 1 && (name || !fingerprint) ? matches[0] : undefined;
  const bots = project?.bots.filter(b => (!type || b.type === type) && (!fingerprint || b.binding_fingerprint === fingerprint)) ?? [];
  const bot = bots.length === 1 && bots[0].binding_fingerprint && (fingerprint || !type) ? bots[0] : undefined;
  const stale = malformed || (!!name && !project) || (!!(fingerprint || type) && !bot);
  return { project, bot, stale };
}

const ids = (text = '') => text ? text.split(',').map(v => v.trim()) : [];
const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);
export const openList = (values: string[]) => !values.length || (values.length === 1 && values[0] === '*');

export function accessDraft(project: AccessProject, bot?: AccessBot) {
  return {
    allow_from: ids(bot?.allow_from),
    allow_chat: ids(bot?.allow_chat),
    admin_from: ids(project.admin_from),
    disabled_commands: project.disabled_commands,
    mode: project.mode,
    users: project.users ?? { default_role: '', roles: {} } as AccessUsers,
  };
}
export type AccessDraft = ReturnType<typeof accessDraft>;

// Never include unrelated fields. In particular an omitted array is not [],
// and removing all roles is an explicit, confirmed policy change.
export function accessChanges(revision: string, project: AccessProject, bot: AccessBot | undefined, draft: AccessDraft) {
  const initial = accessDraft(project, bot);
  const patch: AccessPatch = { revision, project: project.name };
  const risks: AccessRisk[] = [];
  const fields = (Object.keys(initial) as Array<keyof AccessDraft>).filter(key => !same(initial[key], draft[key]));
  for (const key of fields) {
    switch (key) {
      case 'allow_from':
      case 'allow_chat':
        if (!bot?.editable) throw new Error('access_binding');
        patch.bot ??= { type: bot.type, binding_fingerprint: bot.binding_fingerprint };
        patch.bot[key] = draft[key].join(',');
        if (openList(draft[key])) risks.push(key);
        break;
      case 'admin_from':
        patch.admin_from = draft.admin_from.join(',');
        if (patch.admin_from === '*') risks.push('admin_from');
        break;
      case 'mode':
        patch.mode = draft.mode;
        if (draft.mode === 'yolo') risks.push('full_access');
        break;
      case 'disabled_commands': patch.disabled_commands = draft.disabled_commands; break;
      case 'users':
        patch.users = draft.users;
        if (!Object.keys(draft.users.roles).length) risks.push('clear_roles');
        if (Object.values(draft.users.roles).some(role => role.user_ids.includes('*'))) risks.push('role_wildcard');
        break;
    }
  }
  return { patch, fields, risks, initial };
}

// The engine expands * to built-ins only and stops there. Never combine it
// with other IDs or use it as a replacement for custom/skill restrictions.
export function commandSelection(commands: string[], value: string[]) {
  const normalize = (id: string) => id.replace(/^\//, '').toLowerCase();
  const builtins = new Set(commands);
  const selected = new Set(value.map(normalize));
  const other = value.filter(v => normalize(v) !== '*' && !builtins.has(normalize(v)));
  const wildcard = selected.has('*');
  const expanded = wildcard ? [...commands, ...other] : value;
  const checked = (id: string) => selected.has(id) || (wildcard && builtins.has(id));
  return {
    all: commands.length > 0 && commands.every(checked),
    options: [...new Set([...commands, ...other.map(normalize)])],
    other,
    checked,
    toggleAll: (on: boolean) => !on ? other : other.length ? [...commands, ...other] : ['*'],
    toggle: (id: string, on: boolean) => on ? [...expanded, id] : expanded.filter(v => normalize(v) !== id),
  };
}

export function validIDs(list: string[], group = false) {
  if (openList(list)) return true;
  const pattern = group ? /^oc_[\w-]+$/ : /^ou_[\w-]+$/;
  return list.every(v => pattern.test(v)) && new Set(list.map(v => v.toLowerCase())).size === list.length;
}

export function addAccessRole(users: AccessUsers, name: string): AccessUsers {
  return { ...users, roles: { ...users.roles, [name]: { user_ids: [], disabled_commands: [] } } };
}

export function removeAccessRole(users: AccessUsers, name: string): AccessUsers {
  const roles = { ...users.roles };
  delete roles[name];
  return { default_role: users.default_role === name ? '' : users.default_role, roles };
}

export function validUsers(users: AccessUsers) {
  const roles = Object.entries(users.roles);
  if (!roles.length) return true;
  if (users.default_role && !roles.some(([key]) => key === users.default_role)) return false;
  const seen = new Set<string>();
  return roles.every(([, { user_ids, rate_limit }]) => {
    if (rate_limit && (!Number.isSafeInteger(rate_limit.max_messages) || rate_limit.max_messages < 0 ||
      !Number.isSafeInteger(rate_limit.window_secs) || rate_limit.window_secs <= 0)) return false;
    return user_ids.length > 0 && validIDs(user_ids) && user_ids.every(value => {
      const id = value.toLowerCase();
      if (seen.has(id)) return false;
      seen.add(id);
      return true;
    });
  });
}

// A partial or old response must not turn a missing ACL into an editable
// "everyone" default, or turn an uncertain save into a success notice.
export function validSnapshot(data: AccessSnapshot, patch?: AccessPatch) {
  const strings = (v: unknown) => Array.isArray(v) && v.every(entry => typeof entry === 'string');
  if (typeof data?.revision !== 'string' || !data.revision || !Array.isArray(data.projects) ||
    !strings(data.commands) || !data.commands.length || data.commands.some(id => !id || id === '*')) return false;
  if (!data.projects.every(p => p && typeof p.name === 'string' && typeof p.editable === 'boolean' &&
    typeof p.admin_from === 'string' && typeof p.mode === 'string' && strings(p.disabled_commands) &&
    (strings(p.modes) || (!p.editable && p.modes === null)) && Array.isArray(p.bots) &&
    p.bots.every(b => b && typeof b.type === 'string' && typeof b.binding_fingerprint === 'string' &&
      typeof b.editable === 'boolean' && typeof b.allow_from === 'string' && typeof b.allow_chat === 'string') &&
    (p.users === null || (typeof p.users?.default_role === 'string' && p.users.roles &&
      Object.values(p.users.roles).every(role => role && strings(role.user_ids) && strings(role.disabled_commands) &&
        (role.rate_limit === undefined || (Number.isSafeInteger(role.rate_limit?.max_messages) &&
          Number.isSafeInteger(role.rate_limit?.window_secs)))))))) return false;
  if (!patch) return true;
  if (data.revision === patch.revision) return false;
  const projects = data.projects.filter(p => p.name === patch.project);
  const project = projects[0];
  const restart = !!(patch.bot || patch.mode || project?.restart_required);
  if (projects.length !== 1 || data.restart_required !== restart || data.reload_required !== !restart) return false;
  if (patch.bot) {
    const target = patch.bot;
    const bots = project.bots.filter(b => b.type === target.type && b.binding_fingerprint === target.binding_fingerprint);
    if (bots.length !== 1 || (target.allow_from !== undefined && bots[0].allow_from !== target.allow_from) ||
      (target.allow_chat !== undefined && bots[0].allow_chat !== target.allow_chat)) return false;
  }
  if (patch.users) {
    const roles = Object.entries(patch.users.roles);
    if (roles.length === 0 ? project.users !== null : project.users?.default_role !== patch.users.default_role ||
      roles.length !== Object.keys(project.users.roles).length || roles.some(([name, expected]) => {
        const got = project.users?.roles[name];
        return !got || !same(got.user_ids, expected.user_ids) || !same(got.disabled_commands, expected.disabled_commands) ||
          got.rate_limit?.window_secs !== expected.rate_limit?.window_secs || got.rate_limit?.max_messages !== expected.rate_limit?.max_messages;
      })) return false;
  }
  return (patch.admin_from === undefined || project.admin_from === patch.admin_from) &&
    (patch.mode === undefined || project.mode === patch.mode) &&
    (patch.disabled_commands === undefined || same(patch.disabled_commands, project.disabled_commands));
}
