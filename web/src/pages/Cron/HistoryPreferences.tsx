import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { History } from 'lucide-react';
import api, { ApiError } from '@/api/client';
import { Button } from '@/components/ui';

type Snapshot = { history_enabled: boolean; history_recording: boolean; revision: string };

export default function HistoryPreferences() {
  const { t } = useTranslation();
  const dialog = useRef<HTMLDialogElement>(null);
  const request = useRef<AbortController | null>(null);
  const [snapshot, setSnapshot] = useState<Snapshot>();
  const [error, setError] = useState('');
  const [saving, setSaving] = useState(false);
  const [acknowledged, setAcknowledged] = useState(false);
  useEffect(() => () => request.current?.abort(), []);

  async function readOrChange(change?: Snapshot) {
    if (saving) return;
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setSaving(!!change);
    setError('');
    setAcknowledged(false);
    if (!change) setSnapshot(undefined);
    const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(10000)]);
    try {
      const data = change ? await api.request<Snapshot>('PATCH', '/settings', {
        revision: change.revision, history_enabled: !change.history_enabled, confirm_history: true,
      }, undefined, { signal }) : await api.get<Snapshot>('/settings', undefined, { signal });
      if (controller.signal.aborted) return;
      if (!data?.revision || typeof data.history_enabled !== 'boolean' || typeof data.history_recording !== 'boolean' ||
        (change && change.history_enabled === data.history_enabled)) throw new Error('unverified');
      setSnapshot(data);
    } catch (e) {
      if (!controller.signal.aborted) setError(e instanceof ApiError && e.status === 409 ? 'conflict' : change ? 'saveFailed' : 'unknown');
    } finally {
      if (!controller.signal.aborted) setSaving(false);
    }
  }

  return <>
    <Button type="button" variant="secondary" onClick={() => { dialog.current?.showModal(); void readOrChange(); }}>
      <History size={16} aria-hidden />{t('admin.runs.preferences')}
    </Button>
    <dialog ref={dialog} onClose={() => request.current?.abort()} onCancel={e => { if (saving) e.preventDefault(); }}
      aria-labelledby="history-preferences" className="m-auto w-11/12 max-w-md space-y-4 rounded-2xl bg-white p-6 text-sm text-slate-900 backdrop:bg-black/40 dark:bg-gray-900 dark:text-white">
      <h2 id="history-preferences" className="text-lg font-semibold">{t('admin.runs.preferences')}</h2>
      <p>{t('admin.runs.historyScope')}</p>
      <p className="text-amber-800 dark:text-amber-300">{t('admin.runs.privacy')}</p>
      {error ? <div role="alert" className="space-y-3"><p>{t(`admin.center.${error}`)}</p>
        <Button variant="secondary" onClick={() => void readOrChange()}>{t('common.refresh')}</Button></div> :
        snapshot ? <div className="space-y-3">
          <p role="status">{t(snapshot.history_enabled ? 'admin.runs.savedOn' : 'admin.runs.savedOff')} · {t(snapshot.history_recording ? 'admin.runs.loaded' : 'admin.runs.notLoaded')}</p>
          {snapshot.history_enabled !== snapshot.history_recording && <Link to="/maintenance?reason=restart" className="block font-medium text-accent underline">{t('admin.runs.applyHistory')}</Link>}
          <label className="flex items-start gap-2"><input className="mt-0.5 h-4 w-4 shrink-0" type="checkbox" disabled={saving} checked={acknowledged} onChange={e => setAcknowledged(e.target.checked)} />
            {t('admin.runs.acknowledge')}</label>
        </div> : <p role="status">{t('common.loading')}</p>}
      <div className="flex flex-wrap justify-end gap-2">
        <Button variant="secondary" onClick={() => dialog.current?.close()} disabled={saving}>{t('common.close')}</Button>
        {snapshot && !error && <Button loading={saving} disabled={!acknowledged || saving} onClick={() => void readOrChange(snapshot)}>
          {t(snapshot.history_enabled ? 'admin.runs.stopSaving' : 'admin.runs.startSaving')}
        </Button>}
      </div>
    </dialog>
  </>;
}
