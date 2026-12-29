import i18n from 'i18next';
import { initReactI18next } from 'react-i18next';
import en from './locales/en.json';
import zh from './locales/zh.json';
import zhTW from './locales/zh-TW.json';
import ja from './locales/ja.json';
import es from './locales/es.json';
import ko from './locales/ko.json';

// Features own their copy, while sharing the existing language and fallback chain.
const modules = import.meta.glob<Record<string, Record<string, unknown>>>('./admin/*.json', {
  eager: true, import: 'default',
});
function withAdmin(language: string, base: object) {
  const admin = Object.fromEntries(Object.entries(modules).map(([path, strings]) => [
    path.slice(path.lastIndexOf('/') + 1, -5), strings[language],
  ]));
  return { translation: { ...base, admin } };
}

const saved = localStorage.getItem('cc_lang') || navigator.language.split('-')[0] || 'en';

i18n.use(initReactI18next).init({
  resources: {
    en: withAdmin('en', en),
    zh: withAdmin('zh', zh),
    'zh-TW': withAdmin('zh-TW', zhTW),
    ja: withAdmin('ja', ja),
    es: withAdmin('es', es),
    ko: withAdmin('ko', ko),
  },
  lng: saved,
  fallbackLng: 'en',
  interpolation: { escapeValue: false },
});

export default i18n;
