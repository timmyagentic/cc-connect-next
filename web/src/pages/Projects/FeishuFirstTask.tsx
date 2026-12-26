import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Copy, ExternalLink } from 'lucide-react';
import type { FeishuChat } from '@/api/setup';
import { Button } from '@/components/ui';
import { botChatUrl, pairingTask } from './projectSetup';

// Show the immediate post-QR setup receipt. Keep one-time codes out of URLs and storage.
export default function FeishuFirstTask({ project, saved }: { project: string; saved: FeishuChat }) {
  const { t } = useTranslation();
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState('');
  const code = saved.pairing_code;
  const link = botChatUrl(saved.bot_url);
  const name = saved.bot_name?.trim();
  const example = t('setup.exampleTask');

  const copyTask = async () => {
    if (!code) return;
    setBusy(true);
    try {
      await navigator.clipboard.writeText(pairingTask(code, example));
      setNotice('setup.taskCopied');
    } catch {
      setNotice('setup.copyManually');
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className="w-full rounded-xl bg-gray-100 dark:bg-white/5 p-3 text-sm text-gray-700 dark:text-gray-200 space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="min-w-0 break-all">
          <strong>{name || t('setup.feishuLabel')}</strong>
          <div className="text-xs text-gray-500 dark:text-gray-400">{t('setup.projectName')} · {project}</div>
        </div>
        {link && (
          <a href={link} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 text-blue-700 dark:text-blue-300 hover:underline">
            {t('setup.openBot')} <ExternalLink size={14} />
          </a>
        )}
      </div>
      {!link && <p>{name ? t('setup.findBot', { name }) : t('setup.findNewBot')}</p>}
      {code ? (
        <>
          <p>{t('setup.pairFirstTask')}</p>
          <div className="select-all break-words rounded-lg bg-white dark:bg-gray-900 p-2" dir="ltr">
            <code className="break-all">{code}</code> {example}
          </div>
          <div className="flex flex-wrap gap-2">
            <Button size="sm" variant="secondary" disabled={busy} onClick={copyTask}>
              <Copy size={14} /> {t('setup.copyTask')}
            </Button>
          </div>
        </>
      ) : (
        <p>{t('setup.firstTask')}</p>
      )}
      {notice && <p role="status" className="text-xs">{t(notice)}</p>}
    </section>
  );
}
