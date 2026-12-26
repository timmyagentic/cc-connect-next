import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Copy, ExternalLink, RefreshCw } from 'lucide-react';
import { ApiError } from '@/api/client';
import { getFeishuPairing, type FeishuChat } from '@/api/setup';
import { Button } from '@/components/ui';
import { botChatUrl, pairingTask } from './projectSetup';

// Without a saved result the operator has returned to an unpaired project.
// Only request a code on an explicit click. Keep it out of URLs and storage.
export default function FeishuFirstTask({ project, saved }: { project: string; saved?: FeishuChat }) {
  const { t } = useTranslation();
  const [chat, setChat] = useState(saved);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState('');
  const [unavailable, setUnavailable] = useState(false);
  const code = chat?.pairing_code;
  const link = botChatUrl(chat?.bot_url);
  const name = chat?.bot_name?.trim();
  const example = t('setup.exampleTask');

  const getCode = async () => {
    setBusy(true);
    setNotice('');
    try {
      const result = await getFeishuPairing(project);
      if (!result.pairing_code) throw new Error();
      setChat({ ...result, bot_name: result.bot_name || (result.bot_url === chat?.bot_url ? name : undefined) });
      setNotice('setup.pairingShown');
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        setChat(undefined);
        setUnavailable(true);
        setNotice('setup.pairingEnded');
      } else {
        setNotice('setup.pairingRetry');
      }
    } finally {
      setBusy(false);
    }
  };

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
      {chat && !link && <p>{name ? t('setup.findBot', { name }) : t('setup.findNewBot')}</p>}
      {code ? (
        <>
          <p>{t('setup.pairFirstTask')}</p>
          <div className="select-all break-words rounded-lg bg-white dark:bg-gray-900 p-2" dir="ltr">
            <code className="break-all">{code}</code> {example}
          </div>
        </>
      ) : chat && <p>{t('setup.firstTask')}</p>}
      {!unavailable && (code || !chat) && (
        <div className="flex flex-wrap gap-2">
          {code && (
            <Button size="sm" variant="secondary" disabled={busy} onClick={copyTask}>
              <Copy size={14} /> {t('setup.copyTask')}
            </Button>
          )}
          <Button size="sm" variant={code ? 'ghost' : 'secondary'} disabled={busy} onClick={getCode}>
            <RefreshCw size={14} /> {t('setup.getPairing')}
          </Button>
        </div>
      )}
      {notice && <p role="status" className="text-xs">{t(notice)}</p>}
    </section>
  );
}
