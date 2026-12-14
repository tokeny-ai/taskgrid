import React from 'react';
import {
  AdaptiveSheet,
  AppSwitcher,
  ConnectTokenyButton,
  CreditsPill,
  DEFAULT_POINTS_PER_CREDIT,
  SsoLoginGate as UiSsoLoginGate,
  TOKENY_ECOSYSTEM_APPS as UI_ECOSYSTEM_APPS,
  TOKENY_MEMBERSHIP_URL,
  TOKENY_SITE_URL,
  TOKENY_SSO_URL,
  TokenyLogoMark,
  TokenyUserMenu as UiTokenyUserMenu,
  useTokenyTheme,
  type BottomSheetHeight,
  type DialogSize,
  type ThemeMode,
  type TokenyAppItem,
} from '@tokeny/ui';
import { Moon, Sun, UserCog } from 'lucide-react';
import { api, sanitizeNextPath } from '../api';
import type { AIQuotaSnapshot, BootstrapResponse } from '../types';

export {
  DEFAULT_POINTS_PER_CREDIT,
  TOKENY_MEMBERSHIP_URL,
  TOKENY_SITE_URL,
  TOKENY_SSO_URL,
  TokenyLogoMark,
};

export interface TaskGridEcosystemApp extends TokenyAppItem {
  displayName: string;
  desc: string;
  current: boolean;
}

const CANONICAL_APP_URLS: Record<string, string> = {
  diagramforge: 'https://diagram.tokeny-ai.com',
  inkgrid: 'https://inkgrid.tokeny-ai.com',
  phasegrid: 'https://phasegrid.tokeny-ai.com',
  lumagrid: 'https://lumagrid.tokeny-ai.com',
  taskgrid: '/app',
};

export const MATRIX_APPS: ReadonlyArray<TaskGridEcosystemApp> = UI_ECOSYSTEM_APPS.map((app) => {
  if (app.id === 'taskgrid') {
    return {
      ...app,
      name: '事格',
      nameEn: 'TaskGrid',
      description: '个人时间块专注与团队敏捷行动',
      href: '/app',
      displayName: '事格 TaskGrid',
      desc: '个人时间块专注与团队敏捷行动',
      current: true,
    };
  }
  return {
    ...app,
    href: CANONICAL_APP_URLS[app.id] || app.href,
    displayName: `${app.name} ${app.nameEn ?? ''}`.trim(),
    desc: app.description,
    current: false,
  };
});

/** 9-Grid Ecosystem App Switcher powered by @tokeny/ui (aligned with 绘界 DiagramForge) */
export const TokenyAppSwitcher: React.FC<{ align?: 'start' | 'end'; className?: string }> = ({
  align = 'start',
  className,
}) => (
  <AppSwitcher
    current="taskgrid"
    apps={[...MATRIX_APPS]}
    align={align}
    className={className}
  />
);

/** Unified 32px Credits Pill powered by @tokeny/ui */
export const TokenyCreditsPill: React.FC<{
  quota: AIQuotaSnapshot | null;
  loading?: boolean;
  onRefresh?: () => void;
}> = ({ quota }) => {
  const rechargeUrl = quota?.rechargeUrl || TOKENY_MEMBERSHIP_URL;
  const points = typeof quota?.availablePoints === 'number' ? quota.availablePoints : null;
  const pointsPerCredit =
    typeof quota?.pointsPerCredit === 'number' && quota.pointsPerCredit > 0
      ? quota.pointsPerCredit
      : DEFAULT_POINTS_PER_CREDIT;

  return (
    <span className="inline-flex items-center gap-2">
      <ConnectTokenyButton appId="taskgrid" className="hidden lg:inline-flex" />
      <CreditsPill
        points={points}
        pointsPerCredit={pointsPerCredit}
        href={rechargeUrl}
        testId="tokeny-credits-pill"
      />
    </span>
  );
};

/** Unified 32px User Pill & Portal Menu powered by @tokeny/ui */
export const TokenyUserMenu: React.FC<{
  boot: BootstrapResponse | null;
  onLogout: () => Promise<void> | void;
  onOpenAuthModal?: () => void;
  onOpenSettings?: () => void;
  theme?: ThemeMode;
  onToggleTheme?: () => void;
}> = ({ boot, onLogout, onOpenAuthModal, onOpenSettings, theme, onToggleTheme }) => {
  const user = boot?.user ?? null;
  const isCloudOrSSO = Boolean(boot?.ssoEnabled || boot?.mode === 'cloud');
  const membershipUrl = boot?.rechargeUrl || TOKENY_MEMBERSHIP_URL;

  const extraItems = [
    ...(onToggleTheme
      ? [
          {
            key: 'toggle-theme',
            label: theme === 'dark' ? '切换浅色主题' : '切换深色主题',
            icon: theme === 'dark' ? <Sun size={14} className="text-amber-500" /> : <Moon size={14} className="text-fg-muted" />,
            onClick: onToggleTheme,
          },
        ]
      : []),
    ...(!isCloudOrSSO && onOpenAuthModal
      ? [
          {
            key: 'switch-local-account',
            label: '切换或注册成员账号',
            icon: <UserCog size={14} className="text-fg-muted" />,
            onClick: onOpenAuthModal,
          },
        ]
      : []),
  ];

  return (
    <UiTokenyUserMenu
      user={
        user
          ? {
              displayName: user.displayName,
              email: user.emailDisplay,
              avatarUrl: user.avatarUrl || null,
            }
          : null
      }
      isGuest={!boot?.authenticated}
      loginHref={boot?.ssoEnabled ? `/api/v1/auth/sso/login?next=${encodeURIComponent('/app')}` : '/app'}
      membershipUrl={isCloudOrSSO ? membershipUrl : undefined}
      onLogin={!boot?.ssoEnabled && onOpenAuthModal ? onOpenAuthModal : undefined}
      onOpenAdmin={onOpenSettings}
      onLogout={boot?.authenticated ? onLogout : undefined}
      extraItems={extraItems}
      testId="account-menu-btn"
    />
  );
};

const TASKGRID_SSO_BENEFITS: string[] = [
  '个人私密日程、农历月/周/日时间块排期、四象限、番茄专注与习惯打卡全功能开箱即用',
  '个人空间与团队空间天然隔离，一键切换团队看板协同与成员管理',
  '与序格 PhaseGrid 同一账号打通项目任务，全矩阵共享 Tokeny 统一积分',
];

const TASKGRID_LOCAL_BENEFITS: string[] = [
  '个人私密日程、农历月/周/日时间块排期、四象限、番茄专注与习惯打卡全功能开箱即用',
  '个人空间与团队空间天然隔离，支持团队邀请链接与成员权限管理',
  '支持自定义 OpenAI 兼容模型接口（BYOK）、只读日历订阅与无头 PDF 导出',
];

/** Unified SSO + Local Login Gate powered by @tokeny/ui (aligned with 绘界 DiagramForge) */
export const SsoLoginGate: React.FC<{
  nextPath?: string;
  ssoEnabled?: boolean;
  theme?: ThemeMode;
  onToggleTheme?: () => void;
  onAuthenticated?: () => Promise<void> | void;
  onBackHome?: () => void;
}> = ({ nextPath, ssoEnabled = true, theme = 'light', onToggleTheme, onAuthenticated, onBackHome }) => {
  const { resolvedTheme } = useTokenyTheme();
  const effectiveThemeMode: 'light' | 'dark' = theme === 'system' ? resolvedTheme : theme;
  const safeNext = sanitizeNextPath(nextPath || window.location.pathname + window.location.search);

  const handleSsoLogin = () => {
    window.location.href = `/api/v1/auth/sso/login?next=${encodeURIComponent(safeNext)}`;
  };

  const handleLocalSubmit = async (payload: {
    mode: 'login' | 'register';
    email: string;
    password: string;
    displayName?: string;
  }) => {
    if (payload.mode === 'register') {
      await api.registerLocal(payload.email, payload.password, payload.displayName || payload.email.split('@')[0]);
    } else {
      await api.loginLocal(payload.email, payload.password);
    }
    await onAuthenticated?.();
  };

  return (
    <div className="relative flex min-h-screen w-screen items-center justify-center overflow-y-auto bg-canvas px-4 py-8 text-fg tk-dot-grid">
      <div className="w-full max-w-[780px]">
        <UiSsoLoginGate
          productName="事格 TaskGrid"
          tagline={
            ssoEnabled
              ? '使用 Tokeny 统一账号进入个人专注与团队行动协同工作台，并与序格项目排期双向联动。'
              : '登录本地工作区账号，开启个人时间块专注与团队敏捷协同。'
          }
          benefits={ssoEnabled ? TASKGRID_SSO_BENEFITS : TASKGRID_LOCAL_BENEFITS}
          ssoEnabled={ssoEnabled}
          providerName="Tokeny"
          onSsoLogin={handleSsoLogin}
          onLocalSubmit={!ssoEnabled ? handleLocalSubmit : undefined}
          onBackHome={onBackHome ?? (() => { window.location.href = '/'; })}
          themeMode={effectiveThemeMode}
          onToggleTheme={onToggleTheme}
        />
      </div>
    </div>
  );
};

function mapWidthToDialogSize(width: number): DialogSize {
  if (width <= 460) return 'sm';
  if (width <= 560) return 'md';
  if (width <= 720) return 'lg';
  if (width <= 960) return 'xl';
  return '2xl';
}

/** Unified Adaptive Modal wrapper: Dialog on Desktop/Tablet, drag-to-dismiss BottomSheet on Mobile */
export const TokenyModal: React.FC<{
  open: boolean;
  title: string;
  description?: string;
  width?: number;
  sheetHeight?: BottomSheetHeight;
  onClose: () => void;
  footer?: React.ReactNode;
  bodyClassName?: string;
  testId?: string;
  children: React.ReactNode;
}> = ({ open, title, description, width = 640, sheetHeight, onClose, footer, bodyClassName, testId, children }) => (
  <AdaptiveSheet
    open={open}
    onOpenChange={(next) => {
      if (!next) onClose();
    }}
    title={title}
    description={description}
    size={mapWidthToDialogSize(width)}
    height={sheetHeight ?? (width >= 800 ? 'full' : 'auto')}
    footer={footer}
    bodyClassName={bodyClassName}
    testId={testId}
  >
    {children}
  </AdaptiveSheet>
);
