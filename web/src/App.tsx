import React, { useCallback, useEffect, useState } from 'react';
import { BrowserRouter, Navigate, Route, Routes, useLocation, useNavigate, useParams } from 'react-router-dom';
import {
  AdaptiveSheet,
  Button,
  ErrorBoundary,
  Input,
  ThemeProvider,
  ToastProvider,
  useToast,
  type ThemeMode,
  type Tone,
} from '@tokeny/ui';
import { api, ApiError, setUnauthorizedHandler } from './api';
import { JoinTeamPage } from './components/team/JoinTeamPage';
import { SsoLoginGate } from './components/TokenyShell';
import type { AIQuotaSnapshot, BootstrapResponse } from './types';
import { LandingPage } from './pages/LandingPage';
import { TaskApp } from './app/TaskApp';

const THEME_STORAGE_KEY = 'tkg.theme';

function readInitialTheme(): ThemeMode {
  try {
    const saved = window.localStorage.getItem(THEME_STORAGE_KEY);
    if (saved === 'dark' || saved === 'light' || saved === 'system') return saved;
  } catch {
    /* ignore */
  }
  return 'light';
}

const LegacyRedirect: React.FC = () => {
  const location = useLocation();
  const qs = new URLSearchParams(location.search);
  const next = new URLSearchParams();
  const tpl = qs.get('tpl');
  const ws = qs.get('workspaceId');
  if (tpl) next.set('tpl', tpl);
  if (ws) next.set('ws', ws);
  const s = next.toString();
  return <Navigate to={`/app${s ? `?${s}` : ''}`} replace />;
};

const JoinTeamRoute: React.FC<{
  boot: BootstrapResponse | null;
  bootLoading: boolean;
  theme: ThemeMode;
  onToggleTheme: () => void;
  onRefreshBoot: () => Promise<void>;
  onToast: (msg: string, tone?: 'info' | 'success' | 'error') => void;
}> = ({ boot, bootLoading, theme, onToggleTheme, onRefreshBoot, onToast }) => {
  const { token = '' } = useParams<{ token: string }>();
  const location = useLocation();
  const navigate = useNavigate();
  const [showLocalGate, setShowLocalGate] = useState(false);

  if (bootLoading) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-canvas text-[13.5px] text-fg-muted">
        正在验证团队邀请…
      </div>
    );
  }

  if (!boot?.authenticated && showLocalGate) {
    return (
      <SsoLoginGate
        nextPath={location.pathname + location.search}
        ssoEnabled={Boolean(boot?.ssoEnabled)}
        theme={theme}
        onToggleTheme={onToggleTheme}
        onAuthenticated={async () => {
          setShowLocalGate(false);
          await onRefreshBoot();
        }}
        onBackHome={() => setShowLocalGate(false)}
      />
    );
  }
  return (
    <JoinTeamPage
      token={token}
      authenticated={Boolean(boot?.authenticated)}
      ssoEnabled={Boolean(boot?.ssoEnabled)}
      onRequireLogin={() => {
        if (boot?.ssoEnabled) {
          window.location.href = `/api/v1/auth/sso/login?next=${encodeURIComponent(location.pathname + location.search)}`;
        } else {
          setShowLocalGate(true);
        }
      }}
      onJoined={async (workspaceId, workspaceName) => {
        await onRefreshBoot();
        onToast(workspaceName ? `已进入团队「${workspaceName}」` : '已成功加入团队', 'success');
        navigate(`/app?ws=${encodeURIComponent(workspaceId)}`, { replace: true });
      }}
      onGoHome={() => navigate(boot?.authenticated ? '/app' : '/', { replace: true })}
    />
  );
};

const TONE_MAP: Record<'info' | 'success' | 'error', Tone> = {
  info: 'info',
  success: 'success',
  error: 'danger',
};

const AppRoutes: React.FC<{ theme: ThemeMode; onToggleTheme: () => void }> = ({ theme, onToggleTheme }) => {
  const location = useLocation();
  const navigate = useNavigate();
  const [boot, setBoot] = useState<BootstrapResponse | null>(null);
  const [bootLoading, setBootLoading] = useState(true);
  const [quota, setQuota] = useState<AIQuotaSnapshot | null>(null);
  const [quotaLoading, setQuotaLoading] = useState(false);

  const toastApi = useToast();

  // Local standalone account switcher modal (unavailable in cloud/SSO)
  const [authModalOpen, setAuthModalOpen] = useState(false);
  const [authMode, setAuthMode] = useState<'login' | 'register'>('login');
  const [authEmail, setAuthEmail] = useState('');
  const [authPassword, setAuthPassword] = useState('');
  const [authName, setAuthName] = useState('');
  const [authBusy, setAuthBusy] = useState(false);

  const showToast = useCallback(
    (msg: string, tone: 'info' | 'success' | 'error' = 'info') => {
      toastApi.push({ title: msg, tone: TONE_MAP[tone], duration: 3200 });
    },
    [toastApi],
  );

  const refreshQuota = useCallback(async (wsId?: string) => {
    setQuotaLoading(true);
    try {
      const q = await api.getAIQuota(wsId);
      setQuota(q);
    } catch {
      // keep existing
    } finally {
      setQuotaLoading(false);
    }
  }, []);

  const refreshBoot = useCallback(async () => {
    try {
      const b = await api.bootstrap();
      setBoot(b);
      if (b.authenticated) {
        void refreshQuota(b.workspaces[0]?.id);
      }
    } catch {
      // keep fallback
    } finally {
      setBootLoading(false);
    }
  }, [refreshQuota]);

  useEffect(() => {
    void refreshBoot();
  }, [refreshBoot]);

  useEffect(() => {
    setUnauthorizedHandler(() => {
      void refreshBoot();
    });
    return () => setUnauthorizedHandler(null);
  }, [refreshBoot]);

  const handleLogout = async () => {
    try {
      await api.logout();
      showToast('已安全退出登录', 'info');
      await refreshBoot();
    } catch {
      await refreshBoot();
    }
  };

  const handleLocalAuthSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setAuthBusy(true);
    try {
      if (authMode === 'register') {
        await api.registerLocal(authEmail.trim(), authPassword, authName.trim());
        showToast('账号注册并登录成功', 'success');
      } else {
        await api.loginLocal(authEmail.trim(), authPassword);
        showToast('登录成功', 'success');
      }
      setAuthModalOpen(false);
      setAuthPassword('');
      await refreshBoot();
    } catch (err) {
      showToast(err instanceof ApiError ? err.message : '登录失败，请检查账号和密码', 'error');
    } finally {
      setAuthBusy(false);
    }
  };

  const defaultWsId = boot?.workspaces?.[0]?.id;
  const handleRefreshQuotaStable = useCallback(() => {
    void refreshQuota(defaultWsId);
  }, [refreshQuota, defaultWsId]);

  const isCloudOrSso = Boolean(boot?.ssoEnabled || boot?.mode === 'cloud');

  const appElement = () => {
    if (bootLoading) {
      return (
        <div className="flex min-h-screen items-center justify-center bg-canvas text-[13.5px] text-fg-muted">
          正在打开事格…
        </div>
      );
    }
    if (!boot || !boot.authenticated) {
      return (
        <SsoLoginGate
          nextPath={location.pathname + location.search}
          ssoEnabled={Boolean(boot?.ssoEnabled)}
          theme={theme}
          onToggleTheme={onToggleTheme}
          onAuthenticated={refreshBoot}
          onBackHome={() => navigate('/')}
        />
      );
    }
    return (
      <TaskApp
        boot={boot}
        quota={quota}
        quotaLoading={quotaLoading}
        theme={theme}
        onToggleTheme={onToggleTheme}
        onRefreshQuota={handleRefreshQuotaStable}
        onRefreshBoot={refreshBoot}
        onLogout={handleLogout}
        onOpenAuthModal={isCloudOrSso ? undefined : () => setAuthModalOpen(true)}
        onToast={showToast}
      />
    );
  };

  return (
    <>
      <Routes>
        <Route path="/" element={<LandingPage boot={boot} theme={theme} onToggleTheme={onToggleTheme} />} />
        <Route path="/app" element={appElement()} />
        <Route
          path="/join/:token"
          element={
            <JoinTeamRoute
              boot={boot}
              bootLoading={bootLoading}
              theme={theme}
              onToggleTheme={onToggleTheme}
              onRefreshBoot={refreshBoot}
              onToast={showToast}
            />
          }
        />
        <Route path="/workspace" element={<LegacyRedirect />} />
        <Route path="/projects" element={<LegacyRedirect />} />
        <Route path="/editor" element={<LegacyRedirect />} />
        <Route path="/editor/:scopeId" element={<LegacyRedirect />} />
        <Route path="*" element={<Navigate to="/" replace />} />
      </Routes>

      {!isCloudOrSso && (
        <AdaptiveSheet
          open={authModalOpen}
          onOpenChange={setAuthModalOpen}
          title={authMode === 'login' ? '切换成员账号' : '注册本地成员账号'}
          size="sm"
          height="auto"
        >
          <form onSubmit={handleLocalAuthSubmit} className="flex flex-col gap-3">
            {authMode === 'register' && (
              <Input
                label="成员昵称"
                wrapperClassName="w-full"
                required
                value={authName}
                onChange={(e) => setAuthName(e.target.value)}
                placeholder="例如：林致远"
              />
            )}
            <Input
              label="工作邮箱"
              type="email"
              wrapperClassName="w-full"
              required
              value={authEmail}
              onChange={(e) => setAuthEmail(e.target.value)}
              placeholder="name@company.com"
            />
            <Input
              label="登录密码（至少 8 位）"
              type="password"
              wrapperClassName="w-full"
              passwordToggle
              required
              minLength={8}
              value={authPassword}
              onChange={(e) => setAuthPassword(e.target.value)}
              placeholder="请输入密码"
            />
            <div className="mt-2 flex items-center justify-between gap-2">
              <Button
                variant="link"
                size="sm"
                onClick={() => setAuthMode((m) => (m === 'login' ? 'register' : 'login'))}
              >
                {authMode === 'login' ? '没有账号？注册新成员' : '已有账号？返回登录'}
              </Button>
              <Button type="submit" variant="primary" size="sm" loading={authBusy}>
                {authMode === 'login' ? '登录' : '注册并登录'}
              </Button>
            </div>
          </form>
        </AdaptiveSheet>
      )}
    </>
  );
};

export const App: React.FC = () => {
  const [theme, setTheme] = useState<ThemeMode>(readInitialTheme);

  useEffect(() => {
    const onStorage = (e: StorageEvent) => {
      if (e.key === THEME_STORAGE_KEY && (e.newValue === 'dark' || e.newValue === 'light' || e.newValue === 'system')) {
        setTheme(e.newValue);
      }
    };
    window.addEventListener('storage', onStorage);
    return () => window.removeEventListener('storage', onStorage);
  }, []);

  const toggleTheme = useCallback(() => {
    const root = document.documentElement;
    root.classList.add('tg-theme-switching');
    setTheme((prev) => {
      const next: ThemeMode = prev === 'dark' ? 'light' : 'dark';
      try {
        window.localStorage.setItem(THEME_STORAGE_KEY, next);
      } catch {
        /* ignore */
      }
      return next;
    });
    window.setTimeout(() => {
      void root.offsetHeight;
      root.classList.remove('tg-theme-switching');
    }, 60);
  }, []);

  return (
    <ErrorBoundary>
      <ThemeProvider theme={theme} syncDocument className="transition-none">
        <ToastProvider>
          <BrowserRouter>
            <AppRoutes theme={theme} onToggleTheme={toggleTheme} />
          </BrowserRouter>
        </ToastProvider>
      </ThemeProvider>
    </ErrorBoundary>
  );
};

export default App;
