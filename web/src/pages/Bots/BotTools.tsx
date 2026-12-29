import { useContext, useEffect, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { Check, Copy, RefreshCw, Stethoscope } from 'lucide-react';
import { Badge, Button, Card } from '@/components/ui';
import { listBots, type Bot } from '@/api/bots';
import { setupFeishuVerifyTools } from '@/api/setup';
import { verifyLarkCLIToolsOnce } from '@/pages/Projects/onboardingState';
import { botQuery, repairCommand, resolveBots, toolEvidence, type SavedToolCheck } from './model';
import { linkStyle, UpdateBotDirectory, useBotsTranslation } from './BotDirectory';

export function CopyButton({ text, label }: { text: string; label: string }) {
  const { t } = useBotsTranslation();
  const [result, setResult] = useState<'copied' | 'failed'>();
  async function copy() {
    try {
      await navigator.clipboard.writeText(text);
      setResult('copied');
    } catch {
      setResult('failed');
    }
  }
  return (
    <div className="flex flex-wrap items-center gap-2">
      <Button variant="secondary" onClick={copy}>
        {result === 'copied' ? <Check size={16} aria-hidden /> : <Copy size={16} aria-hidden />}
        {label}
      </Button>
      <span role="status" className="text-xs">{result && t(result === 'copied' ? 'copied' : 'copyFailed')}</span>
    </div>
  );
}

export function ToolRepair({ bot }: { bot: Bot }) {
  const { t } = useBotsTranslation();
  const command = repairCommand(bot);
  return (
    <details className="text-sm">
      <summary className="w-fit cursor-pointer rounded py-2 font-medium hover:underline focus-visible:outline-accent">{t('repair')}</summary>
      {command ? (
        <div className="space-y-3 py-2">
          <p className="text-pretty text-gray-600 dark:text-gray-300">{t('repairHint', { id: bot.app_id, slot: bot.platform_index })}</p>
          <code className="block select-all rounded-lg bg-gray-100 p-3 [overflow-wrap:anywhere] dark:bg-white/10">{command}</code>
          <CopyButton text={command} label={t('copyCommand')} />
        </div>
      ) : <p className="text-gray-600 dark:text-gray-300">{t('repairManually')}</p>}
    </details>
  );
}

export function BotTools({ bot, skillsPage = false }: { bot: Bot; skillsPage?: boolean }) {
  const { t } = useBotsTranslation();
  const updateDirectory = useContext(UpdateBotDirectory);
  const [check, setCheck] = useState<SavedToolCheck>();
  const [refreshFailed, setRefreshFailed] = useState(false);
  const query = botQuery(bot);
  const pending = useRef<AbortController | null>(null);
  useEffect(() => () => {
    pending.current?.abort();
    pending.current = null;
  }, []);

  async function verify() {
    if (pending.current) return;
    const controller = new AbortController();
    pending.current = controller;
    setCheck('checking');
    const { project, platform, binding_fingerprint } = bot;
    const { outcome } = await verifyLarkCLIToolsOnce({
      target: { project, platformType: platform, bindingFingerprint: binding_fingerprint },
      verifyFn: options => setupFeishuVerifyTools({ project, platform_type: platform, binding_fingerprint }, options),
      signal: controller.signal,
    });
    if (controller.signal.aborted) return;
    const saved = outcome === 'ready' ? 'verified' : outcome === 'not_ready' ? 'unavailable' :
      outcome === 'binding_mismatch' ? 'stale' : 'unknown';
    const timeout = window.setTimeout(() => controller.abort(), 15_000);
    try {
      const data = await listBots(controller.signal);
      if (controller.signal.aborted) return;
      const target = resolveBots(data.bots, new URLSearchParams(query)).selected;
      setRefreshFailed(false);
      setCheck(target?.configured ? saved : 'stale');
      if (target) updateDirectory?.(data);
    } catch {
      if (pending.current === controller) {
        setCheck(saved);
        setRefreshFailed(true);
      }
    } finally {
      window.clearTimeout(timeout);
      if (pending.current === controller) pending.current = null;
    }
  }

  const { saved, runtime, restart } = toolEvidence(bot, check, refreshFailed);
  return (
    <Card className="space-y-3 motion-reduce:animate-none">
      <h2 className="font-semibold">{t('tools')}</h2>
      <dl aria-live="polite" className="grid gap-3 text-sm lg:grid-cols-2">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <dt>{t('savedIdentity')}</dt>
          <dd><Badge variant={saved === 'verified' ? 'success' : saved === 'unavailable' ? 'warning' : 'default'}>
            {t(`toolState.${saved}`)}
          </Badge></dd>
        </div>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <dt>{t('runtimeIdentity')}</dt>
          <dd><Badge variant={runtime === 'ready' ? 'success' : restart || runtime === 'unavailable' ? 'warning' : 'default'}>
            {t(`toolState.${runtime}`)}
          </Badge></dd>
        </div>
      </dl>
      {refreshFailed ? <p role="alert" className="text-sm text-red-700 dark:text-red-300">{t('loadError')}</p> :
        restart ? (
          <p className="text-sm text-amber-800 dark:text-amber-300">
            {t(bot.tools_pending ? 'detail.profile_pending' : 'detail.not_loaded')} {t('remedy.restart_service')}{' '}
            <Link to="/maintenance" className={linkStyle}>{t('maintenance')}</Link>
          </p>
        ) : saved === 'verified' && runtime !== 'ready' && (
          <p className="text-sm text-gray-600 dark:text-gray-300">{t('checkRuntime')}</p>
        )}
      <p className="text-pretty text-sm text-gray-600 dark:text-gray-300">{t('toolsHint')}</p>
      {skillsPage && (
        <p className="text-sm text-gray-600 dark:text-gray-300">
          <code>lark-cli skills list</code> · <code>lark-cli skills read &lt;name&gt;</code>
        </p>
      )}
      {check === 'stale' ? <p role="alert" className="text-sm">{t('stale')}</p> :
        bot.configured && !refreshFailed && !(restart && saved === 'verified') && <ToolRepair bot={bot} />}
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        {bot.configured && check !== 'stale' && (
          <Button variant="secondary" disabled={check === 'checking'} onClick={verify}>
            <RefreshCw size={15} aria-hidden />{t('verifyTools')}
          </Button>
        )}
        <Link to={`/diagnostics?${query}`} className={linkStyle}><Stethoscope size={16} aria-hidden />{t('diagnostics')}</Link>
        <Link to={`/${skillsPage ? 'bots' : 'skills'}?${query}`} className={linkStyle}>{t(skillsPage ? 'botDetails' : 'viewSkills')}</Link>
      </div>
    </Card>
  );
}
