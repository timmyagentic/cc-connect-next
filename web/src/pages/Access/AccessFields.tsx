import { useTranslation } from 'react-i18next';
import { Plus, Trash2, X } from 'lucide-react';
import { Button, Input } from '@/components/ui';
import type { AccessRole, AccessUsers } from '@/api/access';
import { globalSettingsContract } from '@/generated/configContract';
import { addAccessRole, commandSelection, openList, removeAccessRole, validIDs, validUsers } from './accessModel';

export const hint = 'text-sm text-gray-600 dark:text-gray-400';
export const warning = 'text-sm text-amber-800 dark:text-amber-300';
export const errorText = 'text-sm text-red-700 dark:text-red-300';
export const selectClass = 'mt-1 block min-h-10 w-full min-w-0 max-w-full rounded-lg border border-gray-300 bg-white px-3 text-sm text-gray-900 focus-visible:outline-accent dark:border-white/20 dark:bg-gray-900 dark:text-white';
const choice = 'min-h-4 min-w-4 shrink-0 accent-accent-dim dark:accent-accent';

interface ListProps { value: string[]; onChange: (values: string[]) => void }
type ListKind = 'allow_from' | 'allow_chat' | 'admin_from' | 'members';

export function IdentityList({ kind, value, onChange }: ListProps & { kind: ListKind }) {
  const { t } = useTranslation('translation', { keyPrefix: 'admin.access' });
  const wildcard = value.length === 1 && value[0] === '*';
  const placeholder = kind === 'allow_from' && value.length === 1 && value[0] === 'your-feishu-open-id';
  const group = kind === 'allow_chat';
  const valid = placeholder || validIDs(value, group);
  const add = () => onChange(wildcard || placeholder ? [''] : [...value, '']);
  return (
    <fieldset className="min-w-0 space-y-2">
      <legend className="text-sm font-medium">{t(kind)}</legend>
      {placeholder ? <p className={warning}>{t('unclaimed')}</p> : openList(value) ? (
        <p className={kind === 'admin_from' && !value.length ? hint : warning}>
          {wildcard && <code className="mr-2">*</code>}
          {kind === 'admin_from' && !value.length ? t('noAdmins') : kind === 'members' && !value.length ? t('needMembers') : t(`open.${kind}`)}
        </p>
      ) : value.map((id, index) => (
        <div key={index} className="flex min-w-0 items-center gap-1">
          <div className="min-w-0 flex-1">
            <Input aria-label={`${t(kind)} ${index + 1}`} value={id} autoFocus={!id} autoComplete="off" spellCheck={false}
              placeholder={group ? 'oc_…' : 'ou_…'} className="font-mono" aria-invalid={!valid}
              onChange={event => {
                const text = event.target.value.trim();
                const ids = text ? text.split(/[,，\s]+/).filter(Boolean) : [''];
                onChange([...value.slice(0, index), ...ids, ...value.slice(index + 1)]);
              }} />
          </div>
          <Button variant="ghost" aria-label={`${t('remove')} ${id || index + 1}`} className="min-h-10 min-w-10 px-2"
            onClick={() => onChange(value.filter((_, i) => i !== index))}><X size={16} aria-hidden /></Button>
        </div>
      ))}
      {!valid && <p className={errorText} role="alert">{t(group ? 'chatFormat' : 'userFormat')}</p>}
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="secondary" size="sm" className="min-h-9" onClick={add} disabled={value.includes('')}>
          <Plus size={15} aria-hidden />{t(group ? 'addChat' : 'addUser')}
        </Button>
        {!wildcard && <Button variant="ghost" size="sm" className="min-h-9" onClick={() => onChange(['*'])}>{t('wildcard')}</Button>}
      </div>
    </fieldset>
  );
}

type DraftInput = [string, (value: string) => void];

export function CommandList({ commands, value, onChange, input }: ListProps & { commands: string[]; input: DraftInput }) {
  const { t } = useTranslation('translation', { keyPrefix: 'admin.access' });
  const [custom, setCustom] = input;
  const selection = commandSelection(commands, value);
  const summary = selection.all ? [t('allCommands'), ...selection.other] : value;
  const next = custom.trim().replace(/^\//, '').toLowerCase();
  const valid = /^[\p{L}\p{N}_][\p{L}\p{N}_.-]{0,127}$/u.test(next) && !selection.checked(next);
  const add = () => { if (valid) { onChange(selection.toggle(next, true)); setCustom(''); } };
  return (
    <details className="min-w-0 text-sm">
      <summary className="cursor-pointer break-words py-2 font-medium hover:text-accent-dim dark:hover:text-accent">
        {t('disabled_commands')} <span className={hint}>{summary.join(', ') || t('none')}</span>
      </summary>
      <label className="flex min-h-10 items-center gap-2">
        <input type="checkbox" className={choice} checked={selection.all} onChange={e => onChange(selection.toggleAll(e.target.checked))} />{t('allCommands')}
      </label>
      <fieldset className="min-w-0 space-y-3">
        <div className="grid max-h-56 grid-cols-2 gap-x-3 overflow-y-auto p-1 sm:grid-cols-3 lg:grid-cols-4">
          {selection.options.map(command => (
            <label key={command} className="flex min-h-10 cursor-pointer items-center gap-2 break-all rounded px-1 hover:bg-gray-100 dark:hover:bg-white/5">
              <input type="checkbox" checked={selection.checked(command)} className={choice}
                onChange={event => onChange(selection.toggle(command, event.target.checked))} />
              <span>/{command}</span>
            </label>
          ))}
        </div>
        <div className="flex min-w-0 flex-wrap items-end gap-2">
          <div className="min-w-0 flex-1"><Input label={t('customCommand')} value={custom} autoComplete="off" onChange={event => setCustom(event.target.value)}
            onKeyDown={event => { if (event.key === 'Enter') add(); }} /></div>
          <Button variant="secondary" disabled={!valid} onClick={add}>{t('add')}</Button>
        </div>
      </fieldset>
    </details>
  );
}

export function Roles({ value, onChange, commands, inputFor }: {
  value: AccessUsers; onChange: (v: AccessUsers) => void; commands: string[]; inputFor: (id: string) => DraftInput;
}) {
  const { t } = useTranslation('translation', { keyPrefix: 'admin.access' });
  const [name, setName] = inputFor('name');
  const entries = Object.entries(value.roles);
  const key = name.trim();
  const validName = /^[\p{L}\p{N}_][\p{L}\p{N}_.-]{0,127}$/u.test(key) && !Object.prototype.hasOwnProperty.call(value.roles, key);
  const add = () => {
    if (!validName) return;
    onChange(addAccessRole(value, key));
    setName('');
  };
  const remove = (role: string) => {
    const [, clear] = inputFor(`role:${role}`);
    clear('');
    onChange(removeAccessRole(value, role));
  };
  return (
    <div className="min-w-0 space-y-3">
      <h3 className="font-medium">{t('users')}</h3>
      <p className={hint}>{t('roleHint')}</p>
      {entries.length > 0 && <label className="block text-sm font-medium">{t('defaultRole')}
        <select value={value.default_role} className={selectClass} onChange={e => onChange({ ...value, default_role: e.target.value })}>
          <option value="">{t('implicitRole')}</option>
          {value.default_role && !entries.some(([name]) => name === value.default_role) && <option value={value.default_role} disabled>{value.default_role}</option>}
          {entries.map(([name]) => <option key={name}>{name}</option>)}
        </select>
      </label>}
      {entries.map(([name, role]) => {
        const update = (patch: Partial<AccessRole>) => onChange({ ...value, roles: { ...value.roles, [name]: { ...role, ...patch } } });
        const limit = role.rate_limit;
        return (
          <fieldset key={name} className="min-w-0 space-y-3 border-t border-gray-200 py-2 dark:border-white/10">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h4 className="break-all font-medium">{name}</h4>
              <Button variant="danger" size="sm" className="min-h-9" onClick={() => remove(name)}><Trash2 size={14} aria-hidden />{t('removeRole')}</Button>
            </div>
            <IdentityList kind="members" value={role.user_ids} onChange={user_ids => update({ user_ids })} />
            <CommandList commands={commands} input={inputFor(`role:${name}`)} value={role.disabled_commands} onChange={disabled_commands => update({ disabled_commands })} />
            <label className="flex min-h-10 items-center gap-2 text-sm font-medium">
              <input type="checkbox" className={choice} checked={!!limit} onChange={e => update({ rate_limit: e.target.checked ? {
                max_messages: globalSettingsContract.rateLimitMaxMessages.defaultValue, window_secs: globalSettingsContract.rateLimitWindowSecs.defaultValue,
              } : undefined })} />{t('rate')}
            </label>
            {limit && <div className="grid grid-cols-2 gap-3">
              <Input type="number" label={t('messages')} min={0} step={1} value={Number.isNaN(limit.max_messages) ? '' : limit.max_messages}
                onChange={e => update({ rate_limit: { ...limit, max_messages: e.target.valueAsNumber } })} />
              <Input type="number" label={t('seconds')} min={1} step={1} value={Number.isNaN(limit.window_secs) ? '' : limit.window_secs}
                onChange={e => update({ rate_limit: { ...limit, window_secs: e.target.valueAsNumber } })} />
            </div>}
            <p className={hint}>{t('rateHint')}</p>
          </fieldset>
        );
      })}
      {!validUsers(value) && <p role="alert" className={errorText}>{t('errors.access_roles')}</p>}
      <div className="flex min-w-0 flex-wrap items-end gap-2">
        <div className="min-w-0 flex-1"><Input label={t('roleName')} value={name} autoComplete="off" aria-invalid={!!name && !validName}
          onChange={event => setName(event.target.value)} onKeyDown={event => { if (event.key === 'Enter') add(); }} /></div>
        <Button variant="secondary" disabled={!validName} onClick={add}><Plus size={15} aria-hidden />{t('addRole')}</Button>
      </div>
      {!!name && !validName && <p role="alert" className={errorText}>{t('roleFormat')}</p>}
    </div>
  );
}
