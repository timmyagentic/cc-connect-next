import { useState } from 'react';
import { NavLink } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { Activity, Bot, CalendarClock, ChevronLeft, ChevronRight, FolderKanban, MessageSquare, Plug, Puzzle, Settings, ShieldCheck, Stethoscope, Wrench, X } from 'lucide-react';
import { cn } from '@/lib/utils';

const sections = [
  [['overview', '/', Activity], ['bots', '/bots', Bot], ['projects', '/projects', FolderKanban], ['chat', '/chat', MessageSquare], ['cron', '/cron', CalendarClock]],
  [['access', '/access', ShieldCheck], ['providers', '/providers', Plug], ['skills', '/skills', Puzzle]],
  [['diagnostics', '/diagnostics', Stethoscope], ['maintenance', '/maintenance', Wrench], ['settings', '/system', Settings]],
] as const;

export default function Sidebar({ onClose }: { onClose?: () => void }) {
  const { t } = useTranslation();
  const [collapsed, setCollapsed] = useState(false);
  const small = !onClose && collapsed;
  return (
    <aside className={cn('flex h-dvh flex-col border-r border-gray-200 bg-white dark:border-white/10 dark:bg-[#18191d]',
      onClose ? 'w-full' : small ? 'w-16' : 'w-60')}>
      <div className={cn('flex h-16 shrink-0 items-center gap-3 px-4', small && 'justify-center')}>
        <img src="/a7.png" alt={small ? 'Codex on Lark' : ''} className="h-8 w-8 shrink-0" />
        {!small && <span className="text-base font-semibold tracking-tight text-gray-900 dark:text-white">Codex on Lark</span>}
        {onClose && <button className="ml-auto rounded-lg p-2 text-gray-600 dark:text-gray-300" onClick={onClose} aria-label={t('common.close')}><X size={19} /></button>}
      </div>
      <nav className="flex-1 divide-y divide-gray-100 overflow-y-auto px-3 dark:divide-white/10" aria-label={t('admin.center.menu')}>
        {sections.map(group => (
          <div className="space-y-1 py-3" key={group[0][0]}>
            {group.map(([key, route, Icon]) => {
              const label = t(`admin.center.${key}`);
              return <NavLink key={route} to={route} end={route === '/'} onClick={onClose} title={small ? label : undefined}
                aria-label={label} className={({ isActive }) => cn('flex min-h-10 items-center gap-3 rounded-lg py-2 text-sm font-medium transition-colors',
                  small ? 'justify-center' : 'px-3', isActive ? 'bg-accent/10 text-accent' : 'text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-white/10')}>
                <Icon size={18} className="shrink-0" aria-hidden />{!small && label}
              </NavLink>;
            })}
          </div>
        ))}
      </nav>
      {!onClose && <button type="button" aria-label={t(small ? 'admin.center.expand' : 'admin.center.collapse')}
        onClick={() => setCollapsed(!small)} className="m-3 flex min-h-10 items-center justify-center gap-2 rounded-lg text-xs text-gray-600 hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-white/10">
        {small ? <ChevronRight size={16} /> : <><ChevronLeft size={16} />{t('admin.center.collapse')}</>}
      </button>}
    </aside>
  );
}
