import { useEffect, useRef, useState } from 'react';
import { Link, useLocation } from 'react-router-dom';
import { ArrowLeft, Bot as BotIcon, ChevronRight, ExternalLink, RefreshCw, Search, Settings, ShieldCheck, Stethoscope } from 'lucide-react';
import type { Bot } from '@/api/bots';
import { Badge, Button, Card } from '@/components/ui';
import { BotActivity } from './BotActivity';
import { BotDirectory, BotStatus, linkStyle, selectStyle, useBotsTranslation } from './BotDirectory';
import { BotTools } from './BotTools';
import { accessScope, botName, botQuery, botReason, botState, canOpenBot, oneOf, safeAvatar } from './model';

function BotIdentity({ bot }: { bot: Bot }) {
  const { t } = useBotsTranslation();
  const [failed, setFailed] = useState(false);
  const avatar = safeAvatar(bot.avatar_url);
  const name = botName(bot);
  return (
    <div className="flex min-w-0 items-center gap-3">
      {avatar && !failed ? (
        <img src={avatar} alt="" loading="lazy" referrerPolicy="no-referrer" className="size-10 shrink-0 rounded-lg" onError={() => setFailed(true)} />
      ) : <BotIcon size={24} aria-hidden className="shrink-0 text-gray-500 dark:text-gray-400" />}
      <div className="min-w-0">
        <p className="font-semibold">{name}</p>
        <p className="text-xs text-gray-600 dark:text-gray-400">
          {bot.platform === 'feishu' ? t('feishu') : 'Lark'}
          {(!bot.app_id || !name.includes(bot.app_id)) && ` · ${bot.app_id || t('unknown')}`}
        </p>
      </div>
    </div>
  );
}

function BotList({ bots, unique }: { bots: Bot[]; unique: Map<string, Bot | null> }) {
  const { t } = useBotsTranslation();
  const [search, setSearch] = useState('');
  const [state, setState] = useState('');
  const query = search.trim().toLowerCase();
  const filtered = bots.filter(bot => (!state || botState(bot) === state) &&
    [bot.project, bot.name, bot.platform, bot.app_id].some(value => value?.toLowerCase().includes(query)));
  return (
    <>
      <div className="flex flex-wrap items-center gap-3">
        <label className="relative min-w-0 flex-1">
          <Search size={16} className="absolute left-3 top-3 text-gray-500" aria-hidden />
          <input type="search" value={search} onChange={e => setSearch(e.target.value)} className={`${selectStyle} w-full !pl-10`}
            placeholder={t('search')} aria-label={t('search')} />
        </label>
        <select className={selectStyle} value={state} onChange={e => setState(e.target.value)} aria-label={t('connectionLabel')}>
          <option value="">{t('allStates')}</option>
          {['ready', 'standby', 'starting', 'unavailable', 'not_loaded', 'unknown'].map(key => (
            <option key={key} value={key}>{t(`connection.${key}`)}</option>
          ))}
        </select>
      </div>
      {!filtered.length && <p role="status" className="py-8 text-center text-sm">{t('noResults')}</p>}
      <ul className="divide-y divide-gray-200 rounded-xl bg-white text-sm dark:divide-white/10 dark:bg-white/[0.04]">
        {filtered.map((bot, index) => {
          const key = botQuery(bot);
          const known = unique.get(key);
          const row = (
            <>
              <BotIdentity bot={bot} />
              <span className="text-gray-600 dark:text-gray-300">{bot.project}</span>
              <div className="flex flex-wrap gap-2">
                <BotStatus bot={bot} />
                {bot.settings_pending && <Badge variant="warning">{t('pending')}</Badge>}
                {!bot.configured && <Badge>{t('runtimeOnly')}</Badge>}
              </div>
              {known && <ChevronRight size={18} aria-hidden className="absolute right-3 top-1/2 -translate-y-1/2 text-gray-500" />}
            </>
          );
          const layout = 'relative grid items-center gap-2 py-4 pl-4 pr-10 md:grid-cols-[2fr_1fr_1fr] md:gap-4';
          return (
            <li key={`${key}:${index}`}>
              {known ? (
                <Link to={`/bots?${key}`} className={`${layout} rounded-xl hover:bg-gray-100 focus-visible:outline-accent dark:hover:bg-white/10`}>
                  {row}
                </Link>
              ) : (
                <div className={layout}>
                  {row}
                  <p className="text-xs text-amber-800 md:col-span-full dark:text-amber-300">
                    {t(`detail.${botReason(bot) || 'unknown_binding'}`)}{' '}
                    <Link className={linkStyle} to={`/projects/${encodeURIComponent(bot.project)}`}>{t('projectSettings')}</Link>
                  </p>
                </div>
              )}
            </li>
          );
        })}
      </ul>
    </>
  );
}

function BotPolicy({ bot }: { bot: Bot }) {
  const { t } = useBotsTranslation();
  const toggle = (value?: boolean) => t(value === true ? 'on' : value === false ? 'off' : 'unknown');
  const scope = (value?: string) => {
    const rule = accessScope(value);
    return rule.key === 'allowList' ? t(rule.key, { count: rule.count }) : t(rule.key);
  };
  const isolation = oneOf(['off', 'topics_only', 'topic_per_message'], bot.thread_isolation);
  const rules = [
    ['senders', scope(bot.allow_from)],
    ['chats', scope(bot.allow_chat)],
    ['groupsOnly', toggle(bot.group_only)],
    ['noMention', bot.group_reply_all_chat_count && bot.group_reply_all_chat_count > 0
      ? t('selectedGroups', { count: bot.group_reply_all_chat_count }) : toggle(bot.group_reply_all)],
    ['context', toggle(bot.group_context)],
    ['shared', toggle(bot.group_shared_session)],
    ['isolation', isolation ? t(`thread.${isolation}`) : t('unknown')],
  ];
  return (
    <Card className="motion-reduce:animate-none">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="font-semibold">{t('policy')}</h2>
        <Link className={linkStyle} to={`/access?${botQuery(bot)}`}><ShieldCheck size={16} aria-hidden />{t('access')}</Link>
      </div>
      <dl className="mt-2 grid gap-x-6 gap-y-3 text-sm lg:grid-cols-2">
        {rules.map(([label, value]) => (
          <div key={label} className="flex flex-wrap items-baseline justify-between gap-2">
            <dt className="text-gray-600 dark:text-gray-400">{t(label)}</dt>
            <dd>{value}</dd>
          </div>
        ))}
      </dl>
    </Card>
  );
}

function BotDetail({ bot }: { bot: Bot }) {
  const { t } = useBotsTranslation();
  const reason = botReason(bot);
  return (
    <>
      <Card className="space-y-4 motion-reduce:animate-none">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <BotIdentity bot={bot} />
          <BotStatus bot={bot} />
        </div>
        <dl className="grid gap-3 text-sm md:grid-cols-2">
          {[
            ['project', bot.project], ['workDir', bot.work_dir || t('unknown')],
            ['configuration', t(bot.configured ? 'saved' : 'runtimeOnly')],
            ['runtime', t(bot.loaded ? 'loaded' : 'connection.not_loaded')],
          ].map(([key, value]) => (
            <div key={key}>
              <dt className="text-gray-600 dark:text-gray-400">{t(key)}</dt>
              <dd>{value}</dd>
            </div>
          ))}
        </dl>
        {reason && <p className="text-sm text-gray-600 dark:text-gray-300">{t(`detail.${reason}`)}</p>}
        {(bot.settings_pending || !bot.loaded || !bot.configured) && (
          <div className="flex flex-wrap items-center gap-2 text-sm text-amber-800 dark:text-amber-300">
            {t(bot.settings_pending ? 'pendingHint' : !bot.loaded ? 'savedOnlyHint' : 'runtimeOnlyHint')}
            <Link to="/maintenance" className={linkStyle}>{t('maintenance')}</Link>
          </div>
        )}
        <div className="flex flex-wrap gap-x-4 gap-y-2">
          {canOpenBot(bot) && (
            <a href={bot.open_url} target="_blank" rel="noopener noreferrer" className={linkStyle}>
              <ExternalLink size={16} aria-hidden />{t('openBot')}
            </a>
          )}
          <Link to={`/diagnostics?${botQuery(bot)}`} className={linkStyle}><Stethoscope size={16} aria-hidden />{t('diagnostics')}</Link>
          <Link to={`/projects/${encodeURIComponent(bot.project)}`} className={linkStyle}><Settings size={16} aria-hidden />{t('projectSettings')}</Link>
        </div>
      </Card>
      <BotActivity bot={bot} />
      <BotPolicy bot={bot} />
      <BotTools bot={bot} />
    </>
  );
}

export default function Bots() {
  const { t } = useBotsTranslation();
  const { search } = useLocation();
  const heading = useRef<HTMLHeadingElement>(null);
  // Same-path navigation from a long list does not reset the layout's scroll pane.
  useEffect(() => {
    heading.current?.closest('main')?.scrollTo(0, 0);
  }, [search]);
  return (
    <div className="space-y-4 text-gray-900 [overflow-wrap:anywhere] dark:text-white">
      <h1 ref={heading} className="text-xl font-semibold">{t('title')}</h1>
      <BotDirectory>
        {(bots, { selected, hasTarget, unique }, refresh) => (
          <>
            <div className="flex flex-wrap items-center justify-between gap-2">
              {hasTarget
                ? <Link to="/bots" className={linkStyle}><ArrowLeft size={16} aria-hidden />{t('allBots')}</Link>
                : <Link to="/projects" className={linkStyle}>{t('projects')}</Link>}
              <Button onClick={refresh} variant="secondary"><RefreshCw size={15} aria-hidden />{t('recheck')}</Button>
            </div>
            {!hasTarget ? <BotList bots={bots} unique={unique} /> : selected
              ? <BotDetail key={botQuery(selected)} bot={selected} />
              : <p role="alert" className="text-sm text-amber-800 dark:text-amber-300">{t('stale')}</p>}
          </>
        )}
      </BotDirectory>
    </div>
  );
}
