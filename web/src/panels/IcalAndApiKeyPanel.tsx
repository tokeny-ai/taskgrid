import React, { useEffect, useState } from 'react';
import { Badge, Button, Checkbox, ConfirmDialog, ConnectTokenyButton, IconButton, Select } from '@tokeny/ui';
import { Calendar, Check, Copy, KeyRound, Plus, Shield, Trash2 } from 'lucide-react';
import { api, ApiError } from '../api';
import type { APIKeyItem, ICalFeed } from '../types';

interface Props {
  workspaceId: string;
  onToast?: (msg: string, tone?: 'info' | 'success' | 'error') => void;
}

export const IcalAndApiKeyPanel: React.FC<Props> = ({ workspaceId, onToast }) => {
  const [feeds, setFeeds] = useState<ICalFeed[]>([]);
  const [keys, setKeys] = useState<APIKeyItem[]>([]);
  const [loading, setLoading] = useState(true);

  const [feedName, setFeedName] = useState('我的今日日程订阅');
  const [maskMode, setMaskMode] = useState<'busy_placeholder' | 'full_title' | 'exclude'>('busy_placeholder');
  const [freshFeedUrl, setFreshFeedUrl] = useState('');

  const [keyName, setKeyName] = useState('桌面端自动化助手');
  const [enableMcp, setEnableMcp] = useState(true);
  const [allowPrivate, setAllowPrivate] = useState(false);
  const [freshKeyText, setFreshKeyText] = useState('');

  const [copiedText, setCopiedText] = useState('');
  const [revokeTarget, setRevokeTarget] = useState<{ kind: 'feed' | 'key'; id: string } | null>(null);

  const loadAll = async () => {
    setLoading(true);
    try {
      const [fRes, kRes] = await Promise.all([api.listICalFeeds(workspaceId), api.listAPIKeys(workspaceId)]);
      setFeeds(fRes.feeds || []);
      setKeys(kRes.keys || []);
    } catch {
      // keep existing state
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void loadAll();
  }, [workspaceId]);

  const copyValue = async (val: string, label: string) => {
    try {
      await navigator.clipboard.writeText(val);
      setCopiedText(val);
      onToast?.(`已复制${label}`, 'success');
      setTimeout(() => setCopiedText(''), 1800);
    } catch {
      onToast?.('请手动选中复制', 'info');
    }
  };

  const handleCreateFeed = async () => {
    try {
      const res = await api.createICalFeed(workspaceId, {
        name: feedName.trim() || '我的事格日历订阅',
        includePrivate: maskMode !== 'exclude',
        privateMaskMode: maskMode,
      });
      if (res.feed.plainFeedUrl) {
        setFreshFeedUrl(res.feed.plainFeedUrl);
      }
      onToast?.('日历只读订阅地址已生成（仅展示一次，请妥善保存）', 'success');
      await loadAll();
    } catch (e) {
      onToast?.(e instanceof ApiError ? e.message : '生成订阅地址失败', 'error');
    }
  };

  const handleCreateKey = async () => {
    const scopes = ['task:read', 'task:write', 'sched:write'];
    if (enableMcp) scopes.push('mcp:invoke');
    try {
      const res = await api.createAPIKey({
        workspaceId,
        name: keyName.trim() || '自定义访问密钥',
        scopes,
        allowPrivateVault: allowPrivate,
      });
      if (res.key.plainTextKey) {
        setFreshKeyText(res.key.plainTextKey);
      }
      onToast?.('访问密钥已创建（明文仅展示一次）', 'success');
      await loadAll();
    } catch (e) {
      onToast?.(e instanceof ApiError ? e.message : '创建密钥失败', 'error');
    }
  };

  const confirmRevoke = async () => {
    if (!revokeTarget) return;
    try {
      if (revokeTarget.kind === 'feed') {
        await api.revokeICalFeed(workspaceId, revokeTarget.id);
        onToast?.('已吊销该日历订阅地址', 'info');
      } else {
        await api.revokeAPIKey(revokeTarget.id);
        onToast?.('访问密钥已立即吊销', 'info');
      }
      await loadAll();
    } catch (e) {
      onToast?.(e instanceof ApiError ? e.message : '吊销失败', 'error');
    }
  };

  return (
    <div className="flex flex-col gap-5">
      <ConnectTokenyButton appId="taskgrid" variant="card" />
      {/* Section 1: Read-only .ics Calendar Feeds */}
      <div className="flex flex-col gap-3 rounded-xl border border-line bg-surface p-4">
        <div className="flex items-center gap-2">
          <Calendar size={16} className="text-brand" />
          <h3 className="m-0 text-[14.5px] font-bold text-fg">外部日历只读订阅 (.ics)</h3>
        </div>
        <p className="m-0 text-[12.5px] text-fg-muted">
          可订阅到 Apple 日历、Outlook、飞书或钉钉日历，默认将个人私密时间块显示为「忙碌（私密日程）」以防泄露。
        </p>

        <div className="flex flex-wrap items-center gap-2">
          <input
            className="tk-input min-w-[180px] flex-1"
            value={feedName}
            onChange={(e) => setFeedName(e.target.value)}
            placeholder="订阅名称"
          />
          <Select
            size="sm"
            aria-label="私密日程脱敏策略"
            value={maskMode}
            options={[
              { value: 'busy_placeholder', label: '私密时间块脱敏为「忙碌」' },
              { value: 'exclude', label: '仅同步团队共享日程' },
              { value: 'full_title', label: '显示完整私密日程标题' },
            ]}
            onValueChange={(next) => setMaskMode(next as 'busy_placeholder' | 'full_title' | 'exclude')}
          />
          <Button variant="primary" size="sm" leadingIcon={<Plus size={13} />} onClick={handleCreateFeed}>
            生成订阅链接
          </Button>
        </div>

        {freshFeedUrl && (
          <div className="flex items-center justify-between gap-2.5 rounded-xl border border-brand-border bg-brand-soft/60 px-3 py-2.5 dark:bg-brand/15">
            <code className="break-all text-xs text-fg">{freshFeedUrl}</code>
            <Button
              variant="secondary"
              size="sm"
              leadingIcon={copiedText === freshFeedUrl ? <Check size={13} /> : <Copy size={13} />}
              onClick={() => copyValue(freshFeedUrl, '订阅链接')}
            >
              复制
            </Button>
          </div>
        )}

        {!loading && feeds.length > 0 && (
          <div className="flex flex-col gap-1.5">
            {feeds.map((f) => (
              <div
                key={f.id}
                className="flex items-center justify-between rounded-lg border border-line bg-subtle px-3 py-2"
              >
                <div>
                  <div className="text-[13px] font-semibold text-fg">{f.name}</div>
                  <div className="text-[11.5px] text-fg-muted">
                    凭证前缀：{f.tokenPrefix}... · 私密策略：
                    {f.privateMaskMode === 'busy_placeholder'
                      ? '脱敏为忙碌'
                      : f.privateMaskMode === 'exclude'
                        ? '仅团队日程'
                        : '完整标题'}
                  </div>
                </div>
                <IconButton
                  size="sm"
                  label="吊销订阅"
                  className="text-red-500 hover:bg-red-500/10 hover:text-red-600"
                  onClick={() => setRevokeTarget({ kind: 'feed', id: f.id })}
                >
                  <Trash2 size={14} />
                </IconButton>
              </div>
            ))}
          </div>
        )}
      </div>

      {/* Section 2: Scoped API & MCP Keys */}
      <div className="flex flex-col gap-3 rounded-xl border border-line bg-surface p-4">
        <div className="flex items-center gap-2">
          <KeyRound size={16} className="text-brand" />
          <h3 className="m-0 text-[14.5px] font-bold text-fg">工作空间接口与 MCP 代理密钥</h3>
        </div>
        <p className="m-0 text-[12.5px] text-fg-muted">
          用于对接外部自动化脚本或支持 MCP 协议的智能助手。所有密钥均锁定当前单一工作空间，默认不可读取个人私密内容。
        </p>

        <div className="flex flex-wrap items-center gap-2.5">
          <input
            className="tk-input min-w-[180px] flex-1"
            value={keyName}
            onChange={(e) => setKeyName(e.target.value)}
            placeholder="密钥用途备注"
          />
          <Checkbox size="sm" checked={enableMcp} onChange={setEnableMcp} label="允许 MCP 助手接入" />
          <Checkbox size="sm" checked={allowPrivate} onChange={setAllowPrivate} label="允许读取我的私密任务" />
          <Button variant="primary" size="sm" leadingIcon={<Plus size={13} />} onClick={handleCreateKey}>
            创建密钥
          </Button>
        </div>

        {freshKeyText && (
          <div className="flex items-center justify-between gap-2.5 rounded-xl border border-amber-500/35 bg-amber-500/10 px-3 py-2.5">
            <code className="break-all text-xs text-fg">{freshKeyText}</code>
            <Button
              variant="secondary"
              size="sm"
              leadingIcon={copiedText === freshKeyText ? <Check size={13} /> : <Copy size={13} />}
              onClick={() => copyValue(freshKeyText, '访问密钥')}
            >
              复制密钥
            </Button>
          </div>
        )}

        {!loading && keys.length > 0 && (
          <div className="flex flex-col gap-1.5">
            {keys.map((k) => (
              <div
                key={k.id}
                className="flex items-center justify-between rounded-lg border border-line bg-subtle px-3 py-2"
              >
                <div>
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="text-[13px] font-semibold text-fg">{k.name}</span>
                    <Badge size="sm" tone="brand">
                      {k.keyPrefix}...
                    </Badge>
                    {!k.allowPrivateVault && (
                      <Badge size="sm" tone="success" icon={<Shield size={10} />}>
                        私密隔离
                      </Badge>
                    )}
                  </div>
                  <div className="mt-0.5 text-[11.5px] text-fg-muted">
                    权限：{(k.scopes || []).join(' · ')}
                  </div>
                </div>
                <IconButton
                  size="sm"
                  label="吊销密钥"
                  className="text-red-500 hover:bg-red-500/10 hover:text-red-600"
                  onClick={() => setRevokeTarget({ kind: 'key', id: k.id })}
                >
                  <Trash2 size={14} />
                </IconButton>
              </div>
            ))}
          </div>
        )}
      </div>

      {revokeTarget && (
        <ConfirmDialog
          open
          danger
          title={revokeTarget.kind === 'feed' ? '吊销日历订阅地址' : '吊销访问密钥'}
          message={
            revokeTarget.kind === 'feed'
              ? '确定吊销该日历订阅地址吗？外部日历客户端将立即停止同步。'
              : '确定吊销该访问密钥吗？吊销后关联客户端将立即断开连接。'
          }
          confirmLabel="确认吊销"
          onClose={() => setRevokeTarget(null)}
          onConfirm={confirmRevoke}
        />
      )}
    </div>
  );
};
