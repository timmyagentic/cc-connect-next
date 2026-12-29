import { Link } from 'react-router-dom';
import { ArrowRight, History, MessageSquareReply, MessageSquareText, Terminal } from 'lucide-react';
import { getActivity } from '@/api/activity';
import type { Bot } from '@/api/bots';
import { Card } from '@/components/ui';
import { linkStyle, LoadError, LoadingRows, useBotsTranslation, useSnapshot } from './BotDirectory';
import { botTurnDestination, matchesBot, oneOf } from './model';

const stages = [
  ['received_at', MessageSquareText], ['submitted_at', Terminal], ['replied_at', MessageSquareReply],
] as const;

function BotEvents({ bot }: { bot: Bot }) {
  const { t, i18n } = useBotsTranslation();
  const { data, refresh } = useSnapshot(getActivity);
  if (data === undefined) return <LoadingRows />;
  if (!Array.isArray(data?.bots)) return <LoadError message={t('activityError')} retry={refresh} />;

  const activity = data.bots.find(item => matchesBot(bot, item));
  const destination = botTurnDestination(bot, data);
  const failure = oneOf([
    'agent_start', 'prompt_send', 'agent_error', 'platform_delivery', 'idle_timeout',
    'turn_deadline', 'event_channel_closed',
  ], activity?.failure_stage);
  const timestamp = (value?: string) => value && Number.isFinite(Date.parse(value))
    ? <time dateTime={value} className="tabular-nums">{new Date(value).toLocaleString(i18n.language)}</time>
    : <span className="text-gray-500 dark:text-gray-400">{t('noRecord')}</span>;

  return (
    <>
      <ol className="grid grid-cols-1 gap-3 lg:grid-cols-3">
        {stages.map(([key, Icon], index) => (
          <li key={key} className="flex items-center gap-3">
            <Icon size={18} aria-hidden className="shrink-0 text-gray-500 dark:text-gray-400" />
            <div className="flex-1 text-sm">
              <p className="text-gray-600 dark:text-gray-400">{t(key)}</p>
              {timestamp(activity?.[key])}
            </div>
            {index < stages.length - 1 && <ArrowRight size={16} aria-hidden className="hidden text-gray-400 lg:block" />}
          </li>
        ))}
      </ol>
      {(activity?.failure_stage || activity?.failed_at) && (
        <p className="flex flex-wrap items-baseline gap-2 text-sm text-amber-800 dark:text-amber-300">
          <span>{t('lastFailure')}: {failure ? t(`failure.${failure}`) : t('unknown')}</span>
          {timestamp(activity.failed_at)}
        </p>
      )}
      <p className="text-pretty text-xs text-gray-600 dark:text-gray-400">{t('activityHint')}</p>
      {destination && (
        <Link to={destination} className={linkStyle}>
          <History size={16} aria-hidden />{t('viewSession')}
        </Link>
      )}
    </>
  );
}

export function BotActivity({ bot }: { bot: Bot }) {
  const { t } = useBotsTranslation();
  return (
    <Card className="space-y-4 motion-reduce:animate-none">
      <h2 className="font-semibold">{t('activity')}</h2>
      <BotEvents bot={bot} />
    </Card>
  );
}
