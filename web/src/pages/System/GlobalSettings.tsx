import { useEffect, useRef, useState, type FormEvent, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { Save } from 'lucide-react';
import { Card, Button } from '@/components/ui';
import { ApiError } from '@/api/client';
import { getGlobalSettings, updateGlobalSettings, type SettingsSnapshot, type ApplyReport } from '@/api/settings';
import { fields, groups, maxValue, modes, settingsPatch, validField, validSave, validSettings, type Field } from './settingsModel';

const control = 'min-h-10 w-full rounded-lg border border-gray-300 bg-white px-3 py-2 text-base focus:ring-2 focus:ring-accent dark:border-gray-700 dark:bg-gray-800 sm:text-sm';

type FieldProps = {
  field: Field;
  value: string | number | boolean;
  change: (value: string | number | boolean) => void;
};

function SettingField({ field, value, change }: FieldProps) {
  const { t } = useTranslation();
  const hintId = field.hint ? `${field.key}-hint` : undefined;
  const input = { id: field.key, 'aria-describedby': hintId };
  const invalid = !validField(field, value);
  return (
    <div className="grid min-w-0 items-center gap-2 py-3 sm:grid-cols-[minmax(0,1fr)_12rem] sm:gap-6">
      <div>
        <label htmlFor={field.key} className="text-sm font-medium">{t(`settings.${field.label}`)}</label>
        {field.hint && <p id={hintId} className="mt-1 text-sm text-gray-600 dark:text-gray-400">{t(`settings.${field.label}Hint`)}</p>}
      </div>
      {'toggle' in field ? (
        <input {...input} type="checkbox" role="switch" className="h-6 w-6 accent-accent sm:justify-self-end"
          checked={value === true} onChange={event => change(event.target.checked)} />
      ) : 'options' in field ? (
        <select {...input} className={control} value={String(value)} onChange={event => change(event.target.value)}>
          {field.options.map(option => <option value={option} key={option}>{option || t('settings.default')}</option>)}
        </select>
      ) : (
        <div>
          <input {...input} className={control} type="number" required min={field.min} step={1} max={maxValue(field)}
            aria-invalid={invalid} value={Number.isFinite(value) ? Number(value) : ''}
            onChange={event => change(event.target.valueAsNumber)} />
          {invalid && <p role="alert" className="mt-1 text-sm text-red-700 dark:text-red-300">
            {t('admin.maintenance.integer', { min: field.min, max: maxValue(field) })}
          </p>}
        </div>
      )}
    </div>
  );
}

function SavedChanges({ report }: { report: ApplyReport }) {
  const { t } = useTranslation();
  const action = report.restart.length ? 'restart' : report.reload.length ? 'reload' : null;
  return (
    <div role="status" className="space-y-1 text-sm">
      <p className="font-semibold">{t('admin.maintenance.saved')}</p>
      {modes.map(mode => report[mode].length > 0 && (
        <p key={mode}>{t(`admin.maintenance.apply.${mode}`, {
          fields: groups.flatMap(group => group.fields.filter(field => report[mode].includes(field.key)).map(field =>
            `${t(`settings.${group.title}`)} · ${t(`settings.${field.label}`)}`)).join(', '),
        })}</p>
      ))}
      {action && <Link className="inline-block py-2 underline underline-offset-4 hover:text-accent" to={`/maintenance?reason=${action}`}>
        {t('admin.maintenance.title')}
      </Link>}
    </div>
  );
}

type Phase = 'loading' | 'ready' | 'saving' | 'loadFailed' | 'conflict' | 'saveUnknown' | 'rejected';

export default function GlobalSettings({ children }: { children: ReactNode }) {
  const { t } = useTranslation();
  const [phase, setPhase] = useState<Phase>('loading');
  const [saved, setSaved] = useState<SettingsSnapshot | null>(null);
  const [draft, setDraft] = useState<SettingsSnapshot | null>(null);
  const [report, setReport] = useState<ApplyReport | null>(null);
  const saving = useRef(false);
  const dirty = fields.some(({ key }) => saved?.[key] !== draft?.[key]);
  const editable = phase === 'ready' || phase === 'rejected';
  const patch = settingsPatch(saved, draft);

  useEffect(() => {
    if (phase !== 'loading') return;
    const request = new AbortController();
    getGlobalSettings(request.signal).then(data => {
      if (request.signal.aborted) return;
      if (!validSettings(data)) { setPhase('loadFailed'); return; }
      setSaved(data);
      setDraft(data);
      setReport(null);
      setPhase('ready');
    }, () => { if (!request.signal.aborted) setPhase('loadFailed'); });
    return () => request.abort();
  }, [phase]);

  useEffect(() => {
    if (dirty || phase === 'saving') return;
    const refresh = () => setPhase('loading');
    window.addEventListener('cc:refresh', refresh);
    return () => window.removeEventListener('cc:refresh', refresh);
  }, [phase, dirty]);

  async function save(event: FormEvent) {
    event.preventDefault();
    if (!editable || !patch || saving.current) return;
    saving.current = true;
    setPhase('saving');
    try {
      const result = await updateGlobalSettings(patch);
      if (!validSave(result, patch)) { setPhase('saveUnknown'); return; }
      setSaved(result);
      setDraft(result);
      setReport(result.apply);
      setPhase('ready');
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) setPhase('conflict');
      else if (err instanceof ApiError && err.status === 400) setPhase('rejected');
      else setPhase('saveUnknown');
    } finally {
      saving.current = false;
    }
  }

  if (phase === 'loading') return <Card><p role="status" className="py-4 text-sm">{t('common.loading')}</p></Card>;
  const reloadRequired = !editable && phase !== 'saving';
  return (
    <>
      <form onSubmit={save} className="space-y-4">
        {draft && <Card>
          <fieldset disabled={!editable} className="min-w-0 divide-y divide-gray-200 dark:divide-gray-800">
            {groups.map(group => (
              <section key={group.title} className="grid gap-2 py-4 first:pt-0 last:pb-0 lg:grid-cols-[10rem_minmax(0,1fr)] lg:gap-6">
                <h2 className="pt-2 text-base font-semibold">{t(`settings.${group.title}`)}</h2>
                <div className="min-w-0">
                  {group.fields.map(field => (
                    <SettingField key={field.key} field={field} value={draft[field.key]} change={value => {
                      setDraft({ ...draft, [field.key]: value });
                      setPhase('ready');
                      setReport(null);
                    }} />
                  ))}
                </div>
              </section>
            ))}
          </fieldset>
        </Card>}
        <div className="sticky bottom-0 flex max-h-[45vh] flex-wrap items-center gap-3 overflow-auto rounded-xl border border-gray-200 bg-white p-4 dark:border-gray-800 dark:bg-gray-900">
          {reloadRequired ? (
            <>
              <p className="text-sm text-red-700 dark:text-red-300" role="alert">{t(`admin.maintenance.${phase}`)}</p>
              <Button type="button" variant="secondary" onClick={() => setPhase('loading')}>
                {dirty ? t('admin.maintenance.discard') : t('common.refresh')}
              </Button>
            </>
          ) : (
            <>
              <Button type="submit" disabled={!patch || !editable}>
                <Save aria-hidden size={16} /> {t(phase === 'saving' ? 'common.saving' : 'common.save')}
              </Button>
              {phase === 'rejected' && <p role="alert" className="text-sm text-red-700 dark:text-red-300">{t('admin.maintenance.rejected')}</p>}
              {report && <SavedChanges report={report} />}
            </>
          )}
        </div>
      </form>
      {editable && children}
    </>
  );
}
