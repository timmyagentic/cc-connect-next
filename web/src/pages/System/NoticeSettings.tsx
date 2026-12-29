import { useId, useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { Notice } from '@/api/maintenance';
import { Card, Button } from '@/components/ui';
import { canSaveNotice } from './maintenanceModel';

type Controls = { locked: boolean; saved?: string; save: (project: string, binding: string) => void };

function botLabel(bot: Notice['bots'][number]) {
  return `${bot.hint} (${bot.platform}) · ${bot.binding.slice(0, 8)}`;
}

function NoticeRow({ item, locked, saved, save }: Controls & { item: Notice }) {
  const { t } = useTranslation();
  const [binding, setBinding] = useState(item.binding);
  const title = useId();
  const select = useId();
  const selected = item.bots.find(bot => bot.binding && bot.binding === item.selected);
  const missing = item.binding && !item.bots.some(bot => bot.binding === item.binding);
  const disabled = locked || !item.can_save;
  return (
    <section aria-labelledby={title} className="grid min-w-0 gap-4 py-4 last:pb-0 lg:grid-cols-2">
      <div className="min-w-0 space-y-1">
        <h3 id={title} className="font-semibold">{item.project}</h3>
        <p>{t('admin.maintenance.recipients', { total: item.admin_count })} {item.admin_hints?.join(', ')}</p>
        {selected && <p>{t('admin.maintenance.selected', { name: botLabel(selected) })}</p>}
        {item.reason && item.reason !== 'disabled' && <p className="text-amber-800 dark:text-amber-300">{t(`admin.maintenance.notice.${item.reason}`)}</p>}
      </div>
      <div className="min-w-0 space-y-2">
        <label className="block font-medium" htmlFor={select}>{t('admin.maintenance.sender')}</label>
        <div className="flex min-w-0 flex-col items-start gap-2 sm:flex-row sm:items-center">
          <select value={binding} id={select} disabled={disabled} onChange={event => setBinding(event.target.value)}
            className="min-h-10 min-w-0 w-full sm:flex-1 rounded-lg border border-gray-300 bg-white px-3 py-2 text-base focus:ring-2 focus:ring-accent disabled:opacity-70 dark:border-gray-700 dark:bg-gray-800 sm:text-sm">
            <option value="">{t('admin.maintenance.auto')}</option>
            {missing && <option value={item.binding} disabled>{t('admin.maintenance.missing')}</option>}
            {item.bots.map((bot, index) => (
              <option key={`${bot.binding}-${index}`} value={bot.binding} disabled={!bot.binding || item.bots.filter(other => other.binding === bot.binding).length !== 1}>
                {botLabel(bot)} · {t(bot.ready ? 'admin.maintenance.bot.ready' : 'admin.maintenance.bot.unavailable')}
              </option>
            ))}
          </select>
          <Button type="button" variant="secondary" disabled={disabled || !canSaveNotice(item, binding)}
            aria-label={`${t('common.save')} · ${item.project}`} onClick={() => save(item.project, binding)}>{t('common.save')}</Button>
        </div>
        {saved === item.project && binding === item.binding && <p role="status" className="text-sm">
          {t('admin.maintenance.noticeSaved', { detail: item.project })}
        </p>}
      </div>
    </section>
  );
}

export default function NoticeSettings({ notices, enabled, ...controls }: Controls & { notices: Notice[]; enabled: boolean }) {
  const { t } = useTranslation();
  return (
    <Card>
      <h2 className="text-base font-semibold">{t('admin.maintenance.notices')}</h2>
      <p className="mt-2 text-sm text-gray-600 dark:text-gray-400">{t(enabled ? 'admin.maintenance.enabled' : 'admin.maintenance.notice.disabled')}</p>
      {notices.length ? (
        <div className="mt-2 divide-y divide-gray-200 text-sm dark:divide-gray-800">
          {notices.map(item => <NoticeRow {...controls} item={item} key={`${item.project}:${item.binding}`} />)}
        </div>
      ) : <p className="mt-4 text-sm">{t('admin.maintenance.noNotices')}</p>}
    </Card>
  );
}
