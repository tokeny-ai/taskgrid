import React, { useEffect, useState } from 'react';
import { Alert, Button, Card } from '@tokeny/ui';
import { CheckCircle2, Loader2, Users } from 'lucide-react';
import { api, ApiError } from '../../api';
import { TokenyLogoMark } from '../TokenyShell';
import type { InviteLinkPreview } from '../../types';
import { formatInviteExpiry, roleLabel } from './teamUtils';

export interface JoinTeamPageProps {
  token: string;
  authenticated?: boolean;
  ssoEnabled?: boolean;
  onRequireLogin?: () => void;
  onJoined: (workspaceId: string, workspaceName: string) => Promise<void>;
  onGoHome: () => void;
}

function describeError(err: unknown): string {
  if (err instanceof ApiError && (err.status === 404 || err.status === 410)) {
    return '邀请链接无效、已过期、已撤销或使用次数已满，请联系团队管理员重新获取。';
  }
  if (err instanceof ApiError && err.status === 403) {
    return '当前账号不属于该团队所在组织，无法加入。';
  }
  return err instanceof Error && err.message ? err.message : '加载邀请信息失败，请稍后重试。';
}

export const JoinTeamPage: React.FC<JoinTeamPageProps> = ({
  token,
  authenticated = true,
  ssoEnabled = false,
  onRequireLogin,
  onJoined,
  onGoHome,
}) => {
  const [preview, setPreview] = useState<InviteLinkPreview | null>(null);
  const [error, setError] = useState(token ? '' : '邀请链接不完整，请检查复制的链接地址。');
  const [loading, setLoading] = useState(Boolean(token));
  const [joining, setJoining] = useState(false);

  useEffect(() => {
    if (!token) return;
    let cancelled = false;
    setLoading(true);
    setError('');
    api
      .getInviteLinkPreview(token)
      .then((res) => {
        if (!cancelled) setPreview(res);
      })
      .catch((err: unknown) => {
        if (!cancelled) setError(describeError(err));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [token]);

  const join = async () => {
    if (!token || joining) return;
    setJoining(true);
    setError('');
    try {
      const res = await api.joinInviteLink(token);
      await onJoined(res.workspaceId, res.workspaceName || preview?.workspaceName || '');
    } catch (err) {
      setError(describeError(err));
    } finally {
      setJoining(false);
    }
  };

  return (
    <div className="tk-dot-grid flex min-h-screen w-screen flex-col items-center justify-center bg-canvas px-4 py-8 text-fg">
      <Card variant="elevated" data-testid="join-team-card" className="w-full max-w-md p-6">
        <div className="flex items-center gap-2.5">
          <TokenyLogoMark size={32} className="shrink-0" />
          <div>
            <div className="text-sm font-bold text-fg">加入团队</div>
            <div className="text-[11px] text-fg-muted">事格 TaskGrid 团队协作邀请</div>
          </div>
        </div>

        <div className="mt-5">
          {loading ? (
            <div className="flex items-center justify-center gap-2 py-10 text-xs text-fg-muted">
              <Loader2 className="h-4 w-4 animate-spin text-brand" />
              正在验证邀请链接...
            </div>
          ) : error ? (
            <Alert tone="danger" data-testid="join-team-error" title={error} />
          ) : preview ? (
            <div className="space-y-4">
              <div className="rounded-xl border border-brand-border/70 bg-brand-soft/45 p-4">
                <div className="flex items-center gap-2.5">
                  <span className="inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-xl bg-brand text-brand-foreground">
                    <Users className="h-4.5 w-4.5" />
                  </span>
                  <div className="min-w-0">
                    <div className="truncate text-sm font-bold text-fg">
                      {preview.workspaceName || '团队空间'}
                    </div>
                    <div className="text-[11px] text-fg-muted">
                      {preview.inviterName ? `${preview.inviterName} 邀请你加入` : '你收到了团队加入邀请'}
                    </div>
                  </div>
                </div>
                <dl className="mt-3 grid grid-cols-2 gap-2 text-[11px]">
                  <div>
                    <dt className="text-fg-dim">加入后的角色</dt>
                    <dd className="mt-0.5 font-semibold text-fg">{roleLabel(preview.role)}</dd>
                  </div>
                  <div>
                    <dt className="text-fg-dim">链接有效期</dt>
                    <dd className="mt-0.5 font-semibold text-fg">
                      {formatInviteExpiry(preview.expiresAtMs)}
                    </dd>
                  </div>
                </dl>
              </div>
              {preview.alreadyMember && (
                <div className="flex items-center gap-1.5 text-[11.5px] text-emerald-600 dark:text-emerald-400">
                  <CheckCircle2 className="h-3.5 w-3.5" />
                  你已是该团队成员，可直接进入
                </div>
              )}
              {authenticated ? (
                <Button
                  variant="primary"
                  size="lg"
                  data-testid="join-team-submit"
                  loading={joining}
                  onClick={() => void join()}
                  className="w-full"
                >
                  {preview.alreadyMember ? '进入团队' : '加入团队'}
                </Button>
              ) : (
                <Button
                  variant="primary"
                  size="lg"
                  data-testid="join-team-login"
                  onClick={onRequireLogin}
                  className="w-full"
                >
                  {ssoEnabled ? '使用 Tokeny 账号登录并加入' : '登录并加入团队'}
                </Button>
              )}
            </div>
          ) : null}
        </div>

        <div className="mt-5 border-t border-line pt-4 text-center">
          <Button variant="link" size="sm" onClick={onGoHome}>
            返回我的空间
          </Button>
        </div>
      </Card>
    </div>
  );
};
