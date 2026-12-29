import { useEffect, useRef, useState } from 'react';
import { Outlet, useLocation } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import Sidebar from './Sidebar';
import Header from './Header';
import Footer from './Footer';

export default function Layout() {
  const { t } = useTranslation();
  const { pathname } = useLocation();
  const drawer = useRef<HTMLDialogElement>(null);
  const main = useRef<HTMLElement>(null);
  const [open, setOpen] = useState(false);

  useEffect(() => { main.current?.scrollTo(0, 0); drawer.current?.close(); }, [pathname]);
  useEffect(() => {
    const desktop = window.matchMedia('(min-width: 1024px)');
    const close = () => { if (desktop.matches) drawer.current?.close(); };
    desktop.addEventListener('change', close);
    return () => desktop.removeEventListener('change', close);
  }, []);

  return (
    <div className="flex h-dvh overflow-hidden bg-slate-50 text-slate-900 dark:bg-[#101114] dark:text-gray-100">
      <a href="#main" className="sr-only focus:not-sr-only focus:fixed focus:z-50 focus:bg-white focus:p-3 focus:text-gray-900">{t('admin.center.skip')}</a>
      <div className="hidden lg:flex"><Sidebar /></div>
      <dialog ref={drawer} id="navigation" aria-label={t('admin.center.menu')}
        onClose={() => setOpen(false)} onClick={event => { if (event.target === drawer.current) drawer.current?.close(); }}
        className="m-0 h-dvh max-h-none w-72 max-w-[90vw] border-0 bg-transparent p-0 backdrop:bg-black/40">
        <Sidebar onClose={() => drawer.current?.close()} />
      </dialog>
      <div className="flex min-w-0 flex-1 flex-col overflow-hidden">
        <Header menuOpen={open} onMenu={() => { drawer.current?.showModal(); setOpen(true); }} />
        <main id="main" tabIndex={-1} ref={main} className="min-h-0 flex-1 overflow-y-auto px-4 pb-4 pt-5 sm:px-6 lg:px-8 lg:pt-7">
          <div className="mx-auto flex min-h-full w-full min-w-0 max-w-screen-xl flex-col">
            <div className="min-w-0 flex-1"><Outlet key={pathname} /></div>
            <Footer />
          </div>
        </main>
      </div>
    </div>
  );
}
