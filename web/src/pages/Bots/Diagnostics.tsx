import { useEffect, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { Stethoscope } from 'lucide-react';
import { ApiError } from '@/api/client';
import { runDiagnostics, type Bot, type DiagnosticCheck } from '@/api/bots';
import { Badge, Button, Card } from '@/components/ui';
import { BotActivity } from './BotActivity';
import { BotChooser, linkStyle, LoadingRows, useBotsTranslation } from './BotDirectory';
import { CopyButton, ToolRepair } from './BotTools';
import { botQuery, diagnosticReport, diagnosticRows } from './model';

type Result = 'checking' | 'timeout' | 'stale' | 'error' | 'noChecks' | DiagnosticCheck[];
const variants = { ok: 'success', warning: 'warning', error: 'danger', skipped: 'default', unknown: 'default' } as const;

function Results({ bot, checks }: { bot: Bot; checks: DiagnosticCheck[] }) {
  const { t } = useBotsTranslation();
  const rows = diagnosticRows(checks);
  const toolIssue = rows.some(row => row.remediation === 'check_tools' || row.remediation === 'check_profile');
  const report = diagnosticReport(checks);
  return (
    <>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 aria-live="polite" className="font-semibold">
          {t('passed', { passed: rows.filter(row => row.state === 'ok').length, total: rows.length })}
        </h2>
        <CopyButton text={report} label={t('copyReport')} />
      </div>
      <ul className="divide-y divide-gray-200 dark:divide-white/10">
        {rows.map(({ id, state, detail, remediation }) => (
          <li className="space-y-1 py-3 text-sm" key={id}>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h3 className="font-medium">{t(`check.${id}`)}</h3>
              <Badge variant={variants[state]}>{t(`status.${state}`)}</Badge>
            </div>
            {detail && <p className="text-gray-600 dark:text-gray-300">{t(`detail.${detail}`)}</p>}
            {remediation && <p className="text-pretty text-gray-700 dark:text-gray-200">{t(`remedy.${remediation}`)}</p>}
          </li>
        ))}
      </ul>
      {toolIssue && <ToolRepair bot={bot} />}
      <details className="text-sm">
        <summary className="w-fit cursor-pointer rounded py-2 font-medium hover:underline focus-visible:outline-accent">{t('previewReport')}</summary>
        <pre className="select-all whitespace-pre-wrap rounded-lg bg-gray-100 p-3 text-xs dark:bg-white/10">{report}</pre>
      </details>
    </>
  );
}

function DiagnosticRun({ bot }: { bot: Bot }) {
  const { t } = useBotsTranslation();
  const [result, setResult] = useState<Result>();
  const [attempt, setAttempt] = useState(0);
  const pending = useRef<AbortController | null>(null);
  useEffect(() => () => pending.current?.abort(), []);

  async function run() {
    if (pending.current) return;
    const controller = new AbortController();
    pending.current = controller;
    setAttempt(count => count + 1);
    setResult('checking');
    // The server bounds its probes to 20 seconds. Allow a little transport time.
    const timeout = window.setTimeout(() => {
      pending.current = null;
      controller.abort();
      setResult('timeout');
    }, 25_000);
    controller.signal.addEventListener('abort', () => window.clearTimeout(timeout), { once: true });
    try {
      const { checks } = await runDiagnostics(bot, controller.signal);
      if (!controller.signal.aborted) setResult(Array.isArray(checks) && checks.length ? checks : 'noChecks');
    } catch (err) {
      if (!controller.signal.aborted) {
        setResult(err instanceof ApiError && [400, 404, 409].includes(err.status) ? 'stale' : 'error');
      }
    } finally {
      window.clearTimeout(timeout);
      if (pending.current === controller) pending.current = null;
    }
  }

  return (
    <>
      <Card className="space-y-4 motion-reduce:animate-none">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <p className="max-w-prose text-pretty text-sm text-gray-600 dark:text-gray-300">{t('readOnly')}</p>
          <Button onClick={run} disabled={result === 'checking' || result === 'stale'}>
            <Stethoscope size={16} aria-hidden />
            {t(result === 'checking' ? 'toolState.checking' : result ? 'runAgain' : 'run')}
          </Button>
        </div>
        {result === 'checking' && <LoadingRows />}
        {typeof result === 'string' && result !== 'checking' && (
          <p role="alert" className="text-sm text-red-700 dark:text-red-300">{t(result === 'stale' ? 'stale' : `runError.${result}`)}</p>
        )}
        {Array.isArray(result) && <Results bot={bot} checks={result} />}
        <div className="flex flex-wrap gap-x-4 gap-y-2">
          <Link to={`/bots?${botQuery(bot)}`} className={linkStyle}>{t('botDetails')}</Link>
          <Link to={`/projects/${encodeURIComponent(bot.project)}`} className={linkStyle}>{t('projectSettings')}</Link>
          <Link to={`/access?${botQuery(bot)}`} className={linkStyle}>{t('access')}</Link>
          <Link to="/maintenance" className={linkStyle}>{t('maintenance')}</Link>
        </div>
      </Card>
      <BotActivity key={attempt} bot={bot} />
    </>
  );
}

export default function Diagnostics() {
  const { t } = useBotsTranslation();
  return (
    <div className="space-y-4 text-gray-900 [overflow-wrap:anywhere] dark:text-white">
      <h1 className="text-xl font-semibold">{t('diagnostics')}</h1>
      <BotChooser>{bot => <DiagnosticRun bot={bot} />}</BotChooser>
    </div>
  );
}
