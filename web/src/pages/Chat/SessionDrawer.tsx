import { useLayoutEffect, useRef } from 'react';
import { useTranslation } from 'react-i18next';
import { X, MessageSquare, Plus } from 'lucide-react';
import type { Session } from '@/api/sessions';
import { cn } from '@/lib/utils';

interface Props {
  open: boolean;
  onClose: () => void;
  sessions: Session[];
  currentSessionId: string;
  onSelect: (session: Session) => void;
  onNewSession?: () => void;
}

export default function SessionDrawer({ open, onClose, sessions, currentSessionId, onSelect, onNewSession }: Props) {
  const { t, i18n } = useTranslation();
  const dialog = useRef<HTMLDialogElement>(null);

  // The native modal keeps keyboard focus away from the underlying composer
  // and restores it to the opener on Escape or close.
  useLayoutEffect(() => {
    const node = dialog.current;
    if (!open || !node) return;
    node.showModal();
    return () => node.close();
  }, [open]);

  if (!open) return null;
  const date = new Intl.DateTimeFormat(i18n.language, { month: 'short', day: 'numeric' });
  const iconButton = 'p-2.5 rounded-lg text-gray-600 dark:text-gray-300 hover:bg-gray-100 dark:hover:bg-white/[0.08] focus-visible:ring-2 focus-visible:ring-accent';

  return (
    <dialog
      ref={dialog}
      onCancel={onClose}
      onClick={(e) => { if (e.target === e.currentTarget) onClose(); }}
      aria-labelledby="sessions-title"
      aria-describedby="sessions-hint"
      className="fixed inset-y-0 right-0 ml-auto mr-0 p-0 h-dvh max-h-full w-80 max-w-full bg-white dark:bg-[#151515] text-gray-900 dark:text-white shadow-2xl backdrop:bg-black/30 dark:backdrop:bg-black/60"
    >
      <div className="flex h-full flex-col">
        <div className="shrink-0 border-b border-gray-200 dark:border-white/10 p-4">
          <div className="flex items-center gap-1">
            <h3 id="sessions-title" className="flex-1 text-base font-semibold">{t('chat.sessions')}</h3>
            <button type="button" onClick={onClose} className={iconButton} aria-label={t('common.close')}>
              <X size={18} />
            </button>
          </div>
          <p id="sessions-hint" className="mt-1 text-sm text-gray-600 dark:text-gray-300">{t('admin.chat.drawerHint')}</p>
        </div>

        <div className="flex-1 overflow-y-auto overscroll-contain p-2">
          {sessions.length === 0 ? (
            <p className="text-center text-sm text-gray-600 dark:text-gray-300 py-8">{t('sessions.noSessions')}</p>
          ) : sessions.map((s) => {
            const current = s.id === currentSessionId;
            const timestamp = Date.parse(s.updated_at || s.created_at);
            return (
              <button
                key={s.id}
                type="button"
                onClick={() => onSelect(s)}
                aria-current={current ? 'true' : undefined}
                className={cn(
                  'block w-full rounded-xl p-3 mb-1 text-left focus-visible:ring-2 focus-visible:ring-accent',
                  current ? 'bg-accent/10 ring-1 ring-accent/30' : 'hover:bg-gray-100 dark:hover:bg-white/[0.06]',
                )}
              >
                <span className="flex items-center gap-2">
                  <MessageSquare size={14} className="shrink-0" />
                  <span className="flex-1 truncate text-sm font-medium">{s.chat_name || s.user_name || s.name || s.id}</span>
                  {Number.isFinite(timestamp) && (
                    <span className="shrink-0 text-xs text-gray-600 dark:text-gray-400">{date.format(timestamp)}</span>
                  )}
                </span>
                {s.last_message && (
                  <span className="block truncate text-xs text-gray-600 dark:text-gray-300 mt-1">
                    {s.last_message.content.replace(/\n/g, ' ').slice(0, 80)}
                  </span>
                )}
                <span className="flex flex-wrap items-center gap-2 mt-2 text-xs text-gray-600 dark:text-gray-400">
                  <span className="truncate">{[s.platform, s.id].filter(Boolean).join(' · ')}</span>
                  {s.busy && <span className="text-amber-800 dark:text-amber-300">{t('admin.chat.running')}</span>}
                  {current && <span className="ms-auto font-medium">{t('admin.chat.viewing')}</span>}
                </span>
              </button>
            );
          })}
        </div>
        {onNewSession && (
          <button type="button" className="m-2 flex justify-center items-center gap-2 rounded-lg py-3 text-sm font-medium hover:bg-gray-100 dark:hover:bg-white/[0.06] focus-visible:ring-2 focus-visible:ring-accent" onClick={onNewSession}>
            <Plus size={16} /> {t('cmd.new')}
          </button>
        )}
      </div>
    </dialog>
  );
}
