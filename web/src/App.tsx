import { lazy, Suspense } from 'react';
import { useTranslation } from 'react-i18next';
import { Routes, Route, Navigate } from 'react-router-dom';
import { useAuthStore } from '@/store/auth';
import Layout from '@/components/Layout/Layout';
import Login from '@/pages/Login';
import Dashboard from '@/pages/Dashboard';
import ProjectList from '@/pages/Projects/ProjectList';
import ProjectDetail from '@/pages/Projects/ProjectDetail';
import ChatList from '@/pages/Chat/ChatList';

const ChatView = lazy(() => import('@/pages/Chat/ChatView'));
const CronList = lazy(() => import('@/pages/Cron/CronList'));
const SystemConfig = lazy(() => import('@/pages/System/Config'));
const ProviderList = lazy(() => import('@/pages/Providers/ProviderList'));
const SkillList = lazy(() => import('@/pages/Skills/SkillList'));
const Bots = lazy(() => import('@/pages/Bots/Bots'));
const Diagnostics = lazy(() => import('@/pages/Bots/Diagnostics'));
const Access = lazy(() => import('@/pages/Access/AccessPage'));
const Maintenance = lazy(() => import('@/pages/System/Maintenance'));

function ProtectedRoute({ children }: { children: React.ReactNode }) {
  const isAuthenticated = useAuthStore((s) => s.isAuthenticated);
  if (!isAuthenticated) return <Navigate to="/login" replace />;
  return <>{children}</>;
}

export default function App() {
  const isAuthenticated = useAuthStore((s) => s.isAuthenticated);

  const { t } = useTranslation();
  return (
    <Suspense fallback={<div role="status" className="p-6 text-sm dark:text-white">{t('common.loading')}</div>}>
      <Routes>
        <Route path="/login" element={isAuthenticated ? <Navigate to="/" replace /> : <Login />} />
        <Route element={<ProtectedRoute><Layout /></ProtectedRoute>}>
          <Route index element={<Dashboard />} />
          <Route path="projects" element={<ProjectList />} />
          <Route path="projects/:name" element={<ProjectDetail />} />
          <Route path="providers" element={<ProviderList />} />
          <Route path="skills" element={<SkillList />} />
          <Route path="chat" element={<ChatList />} />
          <Route path="chat/:name" element={<ChatView />} />
          <Route path="cron" element={<CronList />} />
          <Route path="bots" element={<Bots />} />
          <Route path="diagnostics" element={<Diagnostics />} />
          <Route path="access" element={<Access />} />
          <Route path="maintenance" element={<Maintenance />} />
          <Route path="system" element={<SystemConfig />} />
          <Route path="*" element={<Navigate to="/" replace />} />
        </Route>
      </Routes>
    </Suspense>
  );
}
