import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { Download, RefreshCw, RotateCcw } from 'lucide-react';
import { Card, Button } from '@/components/ui';
import type { MaintenanceState, UpdatePlan } from '@/api/maintenance';
import { planFor, serviceBusy, updateBusy } from './maintenanceModel';
import { useMaintenance } from './useMaintenance';
import NoticeSettings from './NoticeSettings';

type Controls = ReturnType<typeof useMaintenance>;
type Confirmation = 'restart' | 'reload' | UpdatePlan;
const secondary = 'text-sm text-gray-600 dark:text-gray-400';
const warning = 'text-sm text-amber-800 dark:text-amber-300';

function RequestHint() {
  const { t } = useTranslation();
  const [search] = useSearchParams();
  const reason = search.get('reason');
  const project = search.get('project');
  if (reason === 'removed' && project) return <p className={warning}>{t('admin.maintenance.removed', { project })}</p>;
  if (reason === 'restart' || reason === 'reload') return <p className={warning}>{t(`admin.maintenance.hint.${reason}`)}</p>;
  return null;
}

function Feedback({ controls }: { controls: Controls }) {
  const { t } = useTranslation();
  const { feedback, detail, proof, stale, pending, action } = controls;
  const retry = pending && !action;
  const message = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (feedback && feedback !== 'noticeSaved') message.current?.scrollIntoView({ block: 'nearest' });
  }, [feedback]);
  return (
    <div ref={message} role={stale ? 'alert' : 'status'} className="space-y-2 text-sm empty:hidden">
      {feedback && feedback !== 'noticeSaved' && <p className={stale || retry ? warning : 'font-medium'}>{t(`admin.maintenance.${feedback}`, { detail })}</p>}
      {!feedback && action && !['load', 'check', 'verify'].includes(action) && <p>{t('common.loading')}</p>}
      {!feedback && retry && <p className={warning}>{t('admin.maintenance.unverified')}</p>}
      {action === 'verify' && <p>{t('admin.maintenance.verifying')}</p>}
      {proof?.restarted && <>
        <p>{t(proof.results.length ? 'admin.maintenance.started' : 'admin.maintenance.noBots')}</p>
        <ul tabIndex={0} className="max-h-56 divide-y divide-gray-200 overflow-auto dark:divide-gray-800">
          {proof.results.map((bot, index) => (
            <li key={`${bot.project}-${index}`} className="flex flex-wrap justify-between gap-2 py-2">
              <span>{bot.project} · {bot.name || bot.platform} · {bot.platform} {bot.binding_fingerprint?.slice(0, 8)}</span>
              <span className={bot.state === 'ready' ? '' : warning}>{t(`admin.maintenance.bot.${bot.state}`)}</span>
            </li>
          ))}
        </ul>
      </>}
    </div>
  );
}

function VersionInfo({ state }: { state: MaintenanceState }) {
  const { t } = useTranslation();
  return (
    <dl className="grid min-w-0 grid-cols-2 gap-4 sm:grid-cols-4">
      {[
        ['version', state.current_version], ['channel', t(`admin.maintenance.${state.channel}`)],
        ['installation', t(`admin.maintenance.${state.installation}`)], ['tasks', state.active_tasks],
      ].map(([key, value]) => (
        <div key={key} className="min-w-0">
          <dt className={secondary}>{t(`admin.maintenance.${key}`)}</dt>
          <dd className="mt-1 font-medium tabular-nums">{value}</dd>
        </div>
      ))}
    </dl>
  );
}

function UpdateSection({ state, controls, ask }: { state: MaintenanceState; controls: Controls; ask: (action: Confirmation) => void }) {
  const { t, i18n } = useTranslation();
  const { update } = state;
  const { action, locked, check, cancelable, cancel } = controls;
  const plan = planFor(state);
  const checking = action === 'check';
  const stage = checking ? 'checking' : update.stage;
  return (
    <Card>
      <VersionInfo state={state} />
      <div className="mt-4 space-y-3 border-t border-gray-200 pt-4 dark:border-gray-800">
        <div role="status" className="space-y-1">
          <h2 className="text-base font-semibold">{t(`admin.maintenance.stage.${stage}`)} {!checking && update.target_version}</h2>
          {state.reason && !checking && <p className={secondary}>{t(`admin.maintenance.reason.${state.reason}`)}</p>}
          {!checking && update.reason && <p className={warning}>{t(`admin.maintenance.reason.${update.reason}`)}</p>}
          {!checking && update.recovery && <p className="text-sm">{t(`admin.maintenance.recovery.${update.recovery}`)}</p>}
          {!checking && update.connections_pending && <p className={warning}>{t('admin.maintenance.connectionsPending')}</p>}
        </div>
        {!checking && update.archive_asset && <p className={secondary}>{t('admin.maintenance.asset', { name: update.archive_asset })}</p>}
        {!checking && update.expires_at && stage === 'available' && <p className={secondary}>
          {t('admin.maintenance.expires', { time: new Date(update.expires_at).toLocaleString(i18n.language) })}
        </p>}
        {!checking && update.notes && (
          <details open={stage === 'available'}>
            <summary className="cursor-pointer py-2 text-sm font-medium">{t('admin.maintenance.notes')}</summary>
            <div tabIndex={0} className="max-h-56 overflow-auto whitespace-pre-wrap rounded-lg bg-gray-100 p-3 text-sm dark:bg-gray-900">{update.notes}</div>
          </details>
        )}
        <div className="flex flex-wrap items-center gap-3">
          {plan && !checking && <Button disabled={locked} onClick={() => ask(plan)}>
            <Download aria-hidden size={16} /> {t('admin.maintenance.install')}
          </Button>}
          {cancelable && <Button variant="secondary" onClick={cancel}>{t('admin.maintenance.cancel')}</Button>}
          {!updateBusy(state) && !checking && <Button variant={plan ? 'secondary' : 'primary'} disabled={locked || !state.can_check} onClick={check}>
            <RefreshCw aria-hidden size={16} /> {t('admin.maintenance.check')}
          </Button>}
        </div>
        <details>
          <summary className="cursor-pointer py-2 text-sm font-medium">{t('admin.maintenance.rollback')}</summary>
          <p className={secondary}>{t('admin.maintenance.rollbackHint')}</p>
        </details>
      </div>
    </Card>
  );
}

function ConfirmAction({ request, state, controls, close }: {
  request: Confirmation; state: MaintenanceState; controls: Controls; close: () => void;
}) {
  const { t } = useTranslation();
  const dialog = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  useLayoutEffect(() => {
    const element = dialog.current!;
    element.showModal();
    return () => element.close();
  }, []);
  const plan = typeof request === 'object' ? request : undefined;
  const title = typeof request === 'string' ? t(`system.${request}`) : t('admin.maintenance.install');
  const blocked = controls.locked || (plan ? planFor(state)?.id !== plan.id || state.channel !== plan.channel ||
    state.update.target_version !== plan.target_version : serviceBusy(state));
  function confirm() {
    if (blocked) return;
    close();
    if (request === 'reload') controls.reload();
    else controls.restart(plan);
  }
  return (
    <dialog ref={dialog} aria-labelledby={titleId} onCancel={close}
      className="m-auto w-11/12 max-w-lg rounded-xl bg-white p-6 text-gray-900 backdrop:bg-black/50 dark:bg-gray-900 dark:text-white">
      <h2 id={titleId} className="mb-4 text-lg font-semibold">{title}</h2>
      <div className="space-y-3 text-sm text-gray-700 [overflow-wrap:anywhere] dark:text-gray-200">
        {plan && <>
          <p className="text-base font-semibold">{state.current_version} → {plan.target_version} ({t(`admin.maintenance.${plan.channel}`)})</p>
          <p>{t('admin.maintenance.asset', { name: state.update.archive_asset || t(`admin.maintenance.${state.installation}`) })}</p>
        </>}
        <p>{t(`admin.maintenance.impact.${plan ? 'install' : request}`, { total: state.active_tasks })}</p>
        <div className="flex flex-wrap justify-end gap-3 pt-3">
          <Button autoFocus variant="secondary" onClick={close}>{t('common.cancel')}</Button>
          <Button variant={request === 'restart' ? 'danger' : 'primary'} disabled={blocked} onClick={confirm}>{title}</Button>
        </div>
      </div>
    </dialog>
  );
}

export default function Maintenance() {
  const { t } = useTranslation();
  const controls = useMaintenance();
  const { state, action, locked, pending, refresh } = controls;
  const [request, ask] = useState<Confirmation>();
  return (
    <div className="min-w-0 space-y-6 text-gray-900 [overflow-wrap:anywhere] dark:text-gray-100">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-xl font-semibold">{t('admin.maintenance.title')}</h1>
        <Button variant="secondary" disabled={!!action} onClick={refresh}>
          <RefreshCw aria-hidden size={16} /> {t(pending ? 'admin.maintenance.retry' : 'common.refresh')}
        </Button>
      </div>
      {controls.feedback !== 'verified' && controls.feedback !== 'reloaded' && <RequestHint />}
      <Feedback controls={controls} />
      {action === 'load' && <p className={secondary} role="status">{t('common.loading')}</p>}
      {state && <>
        <UpdateSection state={state} controls={controls} ask={ask} />
        <Card>
          <h2 className="text-base font-semibold">{t('admin.maintenance.service')}</h2>
          <p className={`mt-2 ${secondary}`}>{t(serviceBusy(state) ? 'admin.maintenance.serviceBusy' : 'admin.maintenance.serviceHint')}</p>
          <div className="mt-4 flex flex-wrap gap-3">
            <Button variant="secondary" disabled={locked || serviceBusy(state)} onClick={() => ask('reload')}>
              <RefreshCw aria-hidden size={16} /> {t('system.reload')}
            </Button>
            <Button variant="danger" disabled={locked || serviceBusy(state)} onClick={() => ask('restart')}>
              <RotateCcw aria-hidden size={16} /> {t('system.restart')}
            </Button>
          </div>
        </Card>
        <NoticeSettings notices={state.notices ?? []} enabled={state.notice_enabled} locked={locked || updateBusy(state)}
          save={controls.notice} saved={controls.feedback === 'noticeSaved' ? controls.detail : undefined} />
        {request && <ConfirmAction request={request} state={state} controls={controls} close={() => ask(undefined)} />}
      </>}
    </div>
  );
}
