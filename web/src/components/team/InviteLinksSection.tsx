import React, { useCallback, useEffect, useState } from 'react';
import { Badge, Button, Select } from '@tokeny/ui';
import { Check, Copy, Link2, Loader2, RefreshCw, Trash2 } from 'lucide-react';
import { api, ApiError } from '../../api';
import type { InviteLinkItem } from '../../types';
import {
  INVITE_EXPIRY_OPTIONS,
  INVITE_MAX_USES_OPTIONS,
  INVITE_ROLE_OPTIONS,
  buildJoinUrl,
  formatInviteExpiry,
  roleLabel,
  roleTone,
} from './teamUtils';

type ExpiryValue = (typeof INVITE_EXPIRY_OPTIONS)[number]['value'];
type MaxUsesValue = (typeof INVITE_MAX_USES_OPTIONS)[number]['value'];

interface Props {
  workspaceId: string;
  onToast?: (msg: string, tone?: 'info' | 'success' | 'error') => void;
}

export const InviteLinksSection: React.FC<Props> = ({ workspaceId, onToast }) => {
  const [links, setLinks] = useState<InviteLinkItem[]>([]);
  const [loading, setLoading] = useState(false);
  const [role, setRole] = useState<'member' | 'viewer'>('member');
  const [expiry, setExpiry] = useState<ExpiryValue>('168');
  const [maxUses, setMaxUses] = useState<MaxUsesValue>('0');
  const [creating, setCreating] = useState(false);
  const [freshUrl, setFreshUrl] = useState('');
  const [copied, setCopied] = useState(false);
  const [revokingId, setRevokingId] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      setLinks(await api.listInviteLinks(workspaceId));
    } catch {
      setLinks([]);
    } finally {
      setLoading(false);
    }
  }, [workspaceId]);

  useEffect(() => {
    setFreshUrl('');
    void load();
  }, [load]);

  const copy = async (url: string) => {
    try {
      await navigator.clipboard.writeText(url);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1800);
      onToast?.('邀请链接已复制到剪贴板', 'success');
    } catch {
      onToast?.('请手动选中链接进行复制', 'info');
    }
  };

  const create = async () => {
    if (creating) return;
    setCreating(true);
    try {
      const created = await api.createInviteLink(workspaceId, {
        role,
        expiresInHours: Number(expiry),
        maxUses: Number(maxUses),
      });
      if (created.token) {
        const url = buildJoinUrl(window.location.origin, created.token);
        setFreshUrl(url);
        void copy(url);
      }
      setLinks((prev) => [created, ...prev.filter((l) => l.id !== created.id)]);
    } catch (err) {
      onToast?.(err instanceof ApiError ? err.message : '生成邀请链接失败', 'error');
    } finally {
      setCreating(false);
    }
  };

  const revoke = async (link: InviteLinkItem) => {
    if (revokingId) return;
    setRevokingId(link.id);
    try {
      await api.revokeInviteLink(workspaceId, link.id);
      setLinks((prev) => prev.map((l) => (l.id === link.id ? { ...l, revoked: true } : l)));
      onToast?.('邀请链接已撤销，持该链接将无法再加入团队', 'info');
    } catch (err) {
      onToast?.(err instanceof ApiError ? err.message : '撤销邀请链接失败', 'error');
    } finally {
      setRevokingId(null);
    }
  };

  return (
    <div
      data-testid="admin-invite-links"
      className="rounded-xl border border-line bg-subtle/60 p-3.5"
    >
      <div className="mb-2.5 flex items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-1.5 text-xs font-semibold text-fg">
          <Link2 className="h-3.5 w-3.5 text-brand" />
          <span>邀请链接</span>
          <span className="text-[11px] font-normal text-fg-muted">任何持链接的同组织成员都可加入</span>
        </div>
        <button
          type="button"
          onClick={() => void load()}
          className="inline-flex cursor-pointer items-center gap-1 rounded-md px-2 py-1 text-[11px] text-fg-muted transition-colors hover:bg-muted hover:text-fg"
        >
          <RefreshCw className={`h-3 w-3 ${loading ? 'animate-spin' : ''}`} />
          刷新
        </button>
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <Select
          aria-label="加入后的角色"
          data-testid="admin-invite-link-role"
          size="sm"
          minMenuWidth={120}
          wrapperClassName="w-[120px]"
          value={role}
          options={INVITE_ROLE_OPTIONS}
          onValueChange={(next) => {
            if (next === 'member' || next === 'viewer') setRole(next);
          }}
        />
        <Select
          aria-label="链接有效期"
          data-testid="admin-invite-link-expiry"
          size="sm"
          minMenuWidth={132}
          wrapperClassName="w-[132px]"
          value={expiry}
          options={INVITE_EXPIRY_OPTIONS.map((o) => ({
            value: o.value,
            label: o.value === '0' ? o.label : `有效期 ${o.label}`,
          }))}
          onValueChange={(next) => {
            if (next) setExpiry(next as ExpiryValue);
          }}
        />
        <Select
          aria-label="最多使用次数"
          data-testid="admin-invite-link-max-uses"
          size="sm"
          minMenuWidth={116}
          wrapperClassName="w-[116px]"
          value={maxUses}
          options={INVITE_MAX_USES_OPTIONS.map((o) => ({ value: o.value, label: o.label }))}
          onValueChange={(next) => {
            if (next) setMaxUses(next as MaxUsesValue);
          }}
        />
        <Button
          variant="primary"
          size="sm"
          data-testid="admin-invite-link-create"
          loading={creating}
          leadingIcon={<Link2 className="h-3.5 w-3.5" />}
          onClick={() => void create()}
        >
          生成邀请链接
        </Button>
      </div>

      {freshUrl && (
        <div
          data-testid="admin-invite-link-fresh-banner"
          className="mt-3 flex flex-wrap items-center justify-between gap-2 rounded-lg border border-emerald-500/30 bg-emerald-500/10 px-3 py-2"
        >
          <div className="min-w-0 flex-1">
            <div className="text-[11px] font-semibold text-emerald-700 dark:text-emerald-300">
              链接已生成（仅显示这一次，请立即复制）
            </div>
            <div
              data-testid="admin-invite-link-fresh-url"
              className="mt-0.5 truncate font-mono text-[11px] text-emerald-800 dark:text-emerald-200"
            >
              {freshUrl}
            </div>
          </div>
          <button
            type="button"
            onClick={() => void copy(freshUrl)}
            className="inline-flex shrink-0 cursor-pointer items-center gap-1 rounded-md bg-emerald-600 px-2.5 py-1 text-[11px] font-semibold text-white transition-colors hover:bg-emerald-500"
          >
            {copied ? <Check className="h-3 w-3" /> : <Copy className="h-3 w-3" />}
            {copied ? '已复制' : '复制链接'}
          </button>
        </div>
      )}

      <div className="mt-3 overflow-hidden rounded-lg border border-line bg-surface">
        <table className="w-full border-collapse text-left text-[11.5px]">
          <thead className="bg-subtle/80 text-[11px] font-semibold text-fg-muted">
            <tr>
              <th className="px-3 py-1.5">角色</th>
              <th className="px-3 py-1.5">已使用</th>
              <th className="px-3 py-1.5">有效期</th>
              <th className="px-3 py-1.5 text-right">操作</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-line">
            {links.map((l) => {
              const expired = Boolean(l.expiresAtMs && l.expiresAtMs <= Date.now());
              const usedUp = l.maxUses > 0 && l.useCount >= l.maxUses;
              const inactive = l.revoked || expired || usedUp;
              return (
                <tr key={l.id} className={inactive ? 'opacity-55' : ''}>
                  <td className="px-3 py-2">
                    <Badge size="sm" tone={roleTone(l.role)}>
                      {roleLabel(l.role)}
                    </Badge>
                  </td>
                  <td className="px-3 py-2 text-fg-secondary">
                    {l.useCount} / {l.maxUses > 0 ? l.maxUses : '不限'}
                  </td>
                  <td className="px-3 py-2 text-fg-secondary">
                    {l.revoked ? '已撤销' : usedUp ? '次数已用完' : formatInviteExpiry(l.expiresAtMs)}
                  </td>
                  <td className="px-3 py-2 text-right">
                    {!l.revoked && (
                      <button
                        type="button"
                        data-testid={`admin-invite-link-revoke-${l.id}`}
                        disabled={revokingId === l.id}
                        onClick={() => void revoke(l)}
                        className="inline-flex cursor-pointer items-center gap-1 rounded-md border border-rose-500/35 px-2 py-0.5 text-[11px] font-medium text-rose-600 transition-colors hover:bg-rose-500/10 disabled:opacity-50 dark:text-rose-300"
                      >
                        {revokingId === l.id ? (
                          <Loader2 className="h-3 w-3 animate-spin" />
                        ) : (
                          <Trash2 className="h-3 w-3" />
                        )}
                        撤销
                      </button>
                    )}
                  </td>
                </tr>
              );
            })}
            {links.length === 0 && (
              <tr>
                <td colSpan={4} className="px-3 py-4 text-center text-fg-muted">
                  {loading ? '正在加载...' : '暂无邀请链接'}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
    </div>
  );
};
