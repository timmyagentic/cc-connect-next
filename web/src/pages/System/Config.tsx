import { useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { ChevronDown, FileCode, Settings2 } from 'lucide-react';
import { Card, Button } from '@/components/ui';
import { getConfigSummary } from '@/api/settings';
import GlobalSettings from './GlobalSettings';
import { readSummary } from './settingsModel';

function ConfigSummary() {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [retry, setRetry] = useState(0);
  const [content, setContent] = useState<string | null>(null);

  useEffect(() => {
    if (!open) return;
    const request = new AbortController();
    getConfigSummary(request.signal).then(readSummary).then(
      text => { if (!request.signal.aborted) setContent(text); },
      () => { if (!request.signal.aborted) setContent(''); },
    );
    return () => request.abort();
  }, [open, retry]);

  return (
    <Card>
      <button type="button" aria-expanded={open} aria-controls="config-summary"
        onClick={() => { setContent(null); setOpen(!open); }}
        className="flex min-h-10 w-full items-center gap-2 rounded-lg text-left text-sm font-semibold hover:text-accent focus-visible:ring-2 focus-visible:ring-accent">
        <FileCode aria-hidden size={16} /> {t('admin.maintenance.summary')}
        <ChevronDown aria-hidden size={16} className={open ? 'ml-auto rotate-180' : 'ml-auto'} />
      </button>
      <div id="config-summary" hidden={!open}>
        {open && (content === null ? <p role="status">{t('common.loading')}</p> : content ? (
          <pre tabIndex={0} className="mt-3 max-h-[60vh] overflow-auto rounded-lg bg-gray-100 p-4 text-xs dark:bg-gray-900">
            {content}
          </pre>
        ) : (
          <div role="alert" className="flex flex-wrap items-center gap-3 text-sm text-red-700 dark:text-red-300">
            {t('admin.maintenance.summaryFailed')}
            <Button variant="secondary" onClick={() => { setContent(null); setRetry(retry + 1); }}>{t('common.refresh')}</Button>
          </div>
        ))}
      </div>
    </Card>
  );
}

export default function SystemConfig() {
  const { t } = useTranslation();
  return (
    <div className="min-w-0 space-y-6 text-gray-900 dark:text-gray-100">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="flex items-center gap-2 text-xl font-semibold">
          <Settings2 aria-hidden size={18} /> {t('settings.title')}
        </h1>
        <Link className="text-sm underline underline-offset-4 hover:text-accent" to="/maintenance">
          {t('admin.maintenance.title')}
        </Link>
      </div>
      <GlobalSettings><ConfigSummary /></GlobalSettings>
    </div>
  );
}
