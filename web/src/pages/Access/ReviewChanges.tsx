import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { ArrowRight } from 'lucide-react';
import { Button } from '@/components/ui';
import type { AccessRisk } from '@/api/access';
import type { AccessDraft, accessChanges } from './accessModel';
import { errorText, hint, warning } from './AccessFields';

interface ReviewProps {
  changes: ReturnType<typeof accessChanges>;
  draft: AccessDraft;
  label: string;
  pendingRestart: boolean;
  saving: boolean;
  failure: string;
  cancel: () => void;
  save: () => void;
  reload: () => void;
}

export default function ReviewChanges({ changes, draft, label, pendingRestart, saving, failure, cancel, save, reload }: ReviewProps) {
  const { t } = useTranslation('translation', { keyPrefix: 'admin.access' });
  const dialog = useRef<HTMLDialogElement>(null);
  const [confirmed, setConfirmed] = useState<AccessRisk[]>([]);
  const { patch, risks, fields, initial } = changes;
  const refresh = ['access_conflict', 'access_binding', 'save'].includes(failure);
  useEffect(() => {
    const el = dialog.current!;
    el.showModal();
    return () => el.close();
  }, []);
  const describe = (values: AccessDraft, field: keyof AccessDraft) => {
    if (field === 'mode') return t(`modes.${values.mode}`, { defaultValue: values.mode });
    if (field === 'users') {
      const { users } = values;
      const roles = Object.entries(users.roles);
      if (!roles.length) return t('none');
      return <>{t('defaultRole')}: {users.default_role || t('implicitRole')}
        {roles.map(([key, role]) => <div key={key} className="mt-1">
          <strong>{key}</strong>: {role.user_ids.join(', ')}
          <br />{t('disabled_commands')}: {role.disabled_commands.join(', ') || t('none')}
          {role.rate_limit && <><br />{t('messages')}: {role.rate_limit.max_messages} · {t('seconds')}: {role.rate_limit.window_secs}</>}
        </div>)}
      </>;
    }
    if (values[field].length) return values[field].join(', ');
    if (field === 'allow_from' || field === 'allow_chat') return t(`open.${field}`);
    return t('none');
  };
  return (
    <dialog ref={dialog} aria-labelledby="access-review" onCancel={event => { event.preventDefault(); if (!saving) cancel(); }}
      className="max-h-[85dvh] w-full max-w-[min(36rem,92vw)] space-y-4 overflow-y-auto rounded-xl bg-white p-4 text-gray-900 shadow-xl backdrop:bg-black/50 dark:bg-gray-900 dark:text-gray-100 sm:p-6">
      <h2 id="access-review" className="text-xl font-semibold">{t('review')}</h2>
      <div className="space-y-1 break-all text-sm font-medium">
        <p>{t('project')}: {patch.project}</p>
        {patch.bot && <p>{t('botScope')}: {label}</p>}
        {fields.some(field => field !== 'allow_from' && field !== 'allow_chat') && <p className={hint}>{t('projectHint', { project: patch.project })}</p>}
      </div>
      <dl className="space-y-3 text-sm">
        {fields.map(field => <div key={field}>
          <dt className="font-medium">{t(field)}</dt>
          <dd className="mt-1 grid grid-cols-[1fr_auto_1fr] items-start gap-2 break-all">
            <div className={`min-w-0 ${hint}`}>{describe(initial, field)}</div><ArrowRight aria-label={t('to')} size={15} />
            <div className="min-w-0">{describe(draft, field)}</div>
          </dd>
        </div>)}
      </dl>
      <p className={hint}>{t(pendingRestart || patch.bot || patch.mode ? 'restart' : 'reload')}</p>
      {risks.map(key => <label key={key} className={`flex min-h-10 cursor-pointer items-start gap-3 ${warning}`}>
        <input className="mt-1 h-4 w-4 shrink-0" type="checkbox" disabled={saving} checked={confirmed.includes(key)}
          onChange={e => setConfirmed(e.target.checked ? [...confirmed, key] : confirmed.filter(k => k !== key))} />
        {t(`risk.${key}`)}
      </label>)}
      {failure && <p role="alert" className={errorText}>{t(`errors.${failure}`)}</p>}
      <div className="flex flex-wrap justify-end gap-2">
        <Button variant="secondary" disabled={saving} onClick={cancel}>{t('back')}</Button>
        {refresh ? <Button onClick={reload}>{t('reread')}</Button>
          : <Button disabled={saving || !!failure || risks.some(key => !confirmed.includes(key))} onClick={save}>{t(saving ? 'saving' : 'save')}</Button>}
      </div>
    </dialog>
  );
}
