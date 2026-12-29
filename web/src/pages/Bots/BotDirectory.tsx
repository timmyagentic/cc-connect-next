import { createContext, useEffect, useState, type ReactNode } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { Bot as BotIcon, RefreshCw } from 'lucide-react';
import { listBots, type Bot } from '@/api/bots';
import { Badge, Button } from '@/components/ui';
import { botName, botQuery, botState, resolveBots } from './model';

export const linkStyle = 'inline-flex min-h-10 items-center gap-2 rounded-lg text-sm font-medium text-accent-dim hover:underline underline-offset-4 focus-visible:outline-accent dark:text-accent';
export const selectStyle = 'min-h-10 min-w-0 max-w-full rounded-lg border border-gray-300 bg-white px-3 text-sm text-gray-900 focus-visible:outline-accent dark:border-white/20 dark:bg-gray-900 dark:text-white';

export function useBotsTranslation() {
  return useTranslation('translation', { keyPrefix: 'admin.bots' });
}

export function useSnapshot<T>(read: (signal: AbortSignal) => Promise<T>) {
  const [revision, setRevision] = useState(0);
  const [data, setData] = useState<T | null>();
  const refresh = () => setRevision(n => n + 1);
  useEffect(() => {
    setData(undefined);
    const controller = new AbortController();
    const timer = window.setTimeout(() => {
      controller.abort();
      setData(null);
    }, 15_000);
    read(controller.signal)
      .then(value => { if (!controller.signal.aborted) setData(value); })
      .catch(() => { if (!controller.signal.aborted) setData(null); })
      .finally(() => window.clearTimeout(timer));
    window.addEventListener('cc:refresh', refresh);
    return () => {
      window.clearTimeout(timer);
      controller.abort();
      window.removeEventListener('cc:refresh', refresh);
    };
  }, [revision, read]);
  return { data, refresh, setData };
}

export function LoadingRows() {
  const { t } = useTranslation();
  return (
    <div role="status" className="space-y-3 py-3 motion-safe:animate-pulse">
      <span className="sr-only">{t('common.loading')}</span>
      <div className="h-4 w-2/3 rounded bg-gray-200 dark:bg-white/10" />
      <div className="h-4 w-1/2 rounded bg-gray-200 dark:bg-white/10" />
    </div>
  );
}

export function LoadError({ message, retry }: { message: string; retry: () => void }) {
  const { t } = useTranslation();
  return (
    <div role="alert" className="flex flex-wrap items-center gap-3 text-sm text-red-700 dark:text-red-300">
      {message}
      <Button variant="secondary" onClick={retry}>
        <RefreshCw size={15} aria-hidden /> {t('setup.retry')}
      </Button>
    </div>
  );
}

export function BotStatus({ bot }: { bot: Bot }) {
  const { t } = useBotsTranslation();
  const state = botState(bot);
  const variant = state === 'ready' ? 'success' : state === 'unavailable' ? 'danger' :
    state === 'unknown' ? 'default' : 'warning';
  return <Badge variant={variant}>{t(`connection.${state}`)}</Badge>;
}

// Refresh the entire directory after a saved-profile check without remounting
// the selected tool panel and losing that independent verification result.
export const UpdateBotDirectory = createContext<((data: { bots: Bot[] }) => void) | null>(null);

export function BotDirectory({ children }: {
  children: (bots: Bot[], target: ReturnType<typeof resolveBots>, refresh: () => void) => ReactNode;
}) {
  const { t } = useBotsTranslation();
  const [params] = useSearchParams();
  const { data, refresh, setData } = useSnapshot(listBots);
  if (data === undefined) return <LoadingRows />;
  if (!Array.isArray(data?.bots)) return <LoadError message={t('loadError')} retry={refresh} />;
  if (!data.bots.length) {
    return (
      <div className="flex flex-col items-center gap-2 py-12 text-center text-sm text-gray-600 dark:text-gray-300">
        <BotIcon size={32} aria-hidden />
        <p>{t('empty')}</p>
        <Link to="/projects" className={linkStyle}>{t('projects')}</Link>
      </div>
    );
  }
  return (
    <UpdateBotDirectory.Provider value={setData}>
      {children(data.bots, resolveBots(data.bots, params), refresh)}
    </UpdateBotDirectory.Provider>
  );
}

export function BotChooser({ children }: { children: (bot: Bot) => ReactNode }) {
  const { t } = useBotsTranslation();
  const [, setParams] = useSearchParams();
  return (
    <BotDirectory>
      {(_, { selected, choices, hasTarget }, refresh) => (
        <>
          <label className="flex flex-wrap items-center gap-3 text-sm font-medium text-gray-800 dark:text-gray-200">
            {t('target')}
            <select
              value={selected ? botQuery(selected) : ''}
              className={`${selectStyle} w-full sm:w-96`}
              onChange={e => setParams(e.target.value)}
            >
              <option value="" disabled>{t('chooseBot')}</option>
              {choices.map(bot => (
                <option key={botQuery(bot)} value={botQuery(bot)}>
                  {bot.project} · {bot.platform} · {bot.name && !bot.name.includes(bot.app_id) ? `${bot.name} · ` : ''}{bot.app_id || botName(bot)}
                </option>
              ))}
            </select>
          </label>
          {!selected && (hasTarget || !choices.length) && <LoadError message={t('stale')} retry={refresh} />}
          {selected ? <div key={botQuery(selected)} className="space-y-4">{children(selected)}</div> :
            <Link to="/bots" className={linkStyle}>{t('allBots')}</Link>}
        </>
      )}
    </BotDirectory>
  );
}
