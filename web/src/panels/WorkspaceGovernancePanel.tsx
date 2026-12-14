import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { Avatar, Badge, Button, Checkbox, ConfirmDialog, Input, PromptDialog, Select } from '@tokeny/ui';
import {
  CheckCircle2,
  Loader2,
  Lock,
  LogOut,
  Plus,
  RefreshCw,
  Save,
  ShieldCheck,
  Trash2,
  UserCheck,
  UserPlus,
  Users,
} from 'lucide-react';
import { api, ApiError, formatDisplayEmail } from '../api';
import { InviteLinksSection } from '../components/team/InviteLinksSection';
import { UserSearchAdd } from '../components/team/UserSearchAdd';
import {
  formatDateTime,
  getAssignableRoleOptions,
  roleLabel,
  roleTone,
} from '../components/team/teamUtils';
import type {
  AuditLogEntry,
  BootstrapResponse,
  UserSearchItem,
  WorkspaceMember,
  WorkspaceRole,
  WorkspaceSummary,
} from '../types';

interface Props {
  boot: BootstrapResponse;
  workspace: WorkspaceSummary;
  members: WorkspaceMember[];
  onDataChanged?: () => void;
  onTeamCreated?: (ws: WorkspaceSummary) => Promise<void> | void;
  onWorkspaceLeft?: (leftName: string) => Promise<void> | void;
  onToast?: (msg: string, tone?: 'info' | 'success' | 'error') => void;
}

type ConfirmActionState =
  | null
  | { kind: 'remove'; member: WorkspaceMember }
  | { kind: 'leave' }
  | { kind: 'offboard' };

export const WorkspaceGovernancePanel: React.FC<Props> = ({
  boot,
  workspace,
  members: snapshotMembers,
  onDataChanged,
  onTeamCreated,
  onWorkspaceLeft,
  onToast,
}) => {
  const isOwner = workspace.role === 'owner';
  const isAdmin = workspace.role === 'owner' || workspace.role === 'admin';
  const isTeam = workspace.kind === 'team';
  const meId = boot.user?.id || '';

  const [wsName, setWsName] = useState(workspace.name);
  const [dailyCap, setDailyCap] = useState(workspace.dailyCapacityMin || 360);
  const [savingWs, setSavingWs] = useState(false);

  // Quick-create team inside personal space privacy card (aligned with 绘界 DiagramForge)
  const [newTeamName, setNewTeamName] = useState('');
  const [creatingTeam, setCreatingTeam] = useState(false);

  // Live member roster (loaded directly & synced with snapshot)
  const [liveMembers, setLiveMembers] = useState<WorkspaceMember[]>(snapshotMembers);
  const [loadingMembers, setLoadingMembers] = useState(false);
  const [memberBusyId, setMemberBusyId] = useState<string | null>(null);

  // Offboarding handover & confirmations
  const [departingId, setDepartingId] = useState('');
  const [targetId, setTargetId] = useState('');
  const [handingOver, setHandingOver] = useState(false);
  const [confirmAction, setConfirmAction] = useState<ConfirmActionState>(null);
  const [confirmPurge, setConfirmPurge] = useState(false);

  // Audit logs
  const [logs, setLogs] = useState<AuditLogEntry[]>([]);
  const [chainIntact, setChainIntact] = useState(true);

  // Self-hosted BYOK AI settings
  const showByok = boot.mode !== 'cloud' && !boot.managedAiOnly;
  const [aiBaseUrl, setAiBaseUrl] = useState('');
  const [aiModel, setAiModel] = useState('');
  const [aiApiKey, setAiApiKey] = useState('');
  const [aiEnabled, setAiEnabled] = useState(false);
  const [aiKeyLast4, setAiKeyLast4] = useState('');

  useEffect(() => {
    setWsName(workspace.name);
    setDailyCap(workspace.dailyCapacityMin || 360);
  }, [workspace.id, workspace.name, workspace.dailyCapacityMin]);

  useEffect(() => {
    setLiveMembers(snapshotMembers);
  }, [snapshotMembers]);

  const loadMembers = useCallback(async () => {
    if (!isTeam) return;
    setLoadingMembers(true);
    try {
      const list = await api.listWorkspaceMembers(workspace.id);
      setLiveMembers(list);
    } catch {
      // keep existing snapshot members
    } finally {
      setLoadingMembers(false);
    }
  }, [isTeam, workspace.id]);

  const loadAuditAndAI = useCallback(() => {
    if (isAdmin) {
      api
        .listAuditLogs(workspace.id)
        .then((res) => {
          setLogs(res.logs || []);
          setChainIntact(Boolean(res.chainIntact));
        })
        .catch(() => setLogs([]));
    }
    if (showByok && isAdmin) {
      api
        .getAISettings(workspace.id)
        .then((s) => {
          setAiBaseUrl(s.baseUrl || '');
          setAiModel(s.modelName || '');
          setAiEnabled(Boolean(s.isEnabled));
          setAiKeyLast4(s.keyLast4 || '');
        })
        .catch(() => {});
    }
  }, [workspace.id, showByok, isAdmin]);

  useEffect(() => {
    void loadMembers();
    loadAuditAndAI();
  }, [loadMembers, loadAuditAndAI]);

  const assignableRoleOptions = useMemo(
    () => getAssignableRoleOptions(workspace.role),
    [workspace.role],
  );

  const handleQuickCreateTeam = async (e: React.FormEvent) => {
    e.preventDefault();
    const name = newTeamName.trim();
    if (!name || creatingTeam) return;
    setCreatingTeam(true);
    try {
      const res = await api.createWorkspace(name, 'team');
      setNewTeamName('');
      onToast?.(`已创建团队「${res.workspace.name}」，现在可以邀请同事加入了`, 'success');
      if (onTeamCreated) {
        await onTeamCreated(res.workspace);
      } else {
        onDataChanged?.();
      }
    } catch (err) {
      onToast?.(err instanceof ApiError ? err.message : '创建团队失败', 'error');
    } finally {
      setCreatingTeam(false);
    }
  };

  const handleSaveWorkspace = async () => {
    setSavingWs(true);
    try {
      await api.updateWorkspace(workspace.id, { name: wsName.trim(), dailyCapacityMin: dailyCap });
      onToast?.('空间设置已保存', 'success');
      onDataChanged?.();
    } catch (e) {
      onToast?.(e instanceof ApiError ? e.message : '保存失败', 'error');
    } finally {
      setSavingWs(false);
    }
  };

  const handleAddSearchedMember = async (u: UserSearchItem, role: WorkspaceRole) => {
    try {
      const res = await api.addWorkspaceMemberByUserId(workspace.id, u.id, role);
      onToast?.(`已添加成员「${res.member.displayName}」（${roleLabel(role)}）`, 'success');
      await loadMembers();
      loadAuditAndAI();
      onDataChanged?.();
    } catch (err) {
      onToast?.(err instanceof ApiError ? err.message : '添加成员失败', 'error');
      throw err;
    }
  };

  const handleChangeMemberRole = async (m: WorkspaceMember, nextRole: WorkspaceRole) => {
    if (m.role === nextRole || memberBusyId) return;
    setMemberBusyId(m.userId);
    try {
      const res = await api.updateWorkspaceMemberRole(workspace.id, m.userId, nextRole);
      setLiveMembers((prev) => prev.map((x) => (x.userId === m.userId ? res.member : x)));
      onToast?.(`已将「${m.displayName}」的角色更新为${roleLabel(nextRole)}`, 'success');
      loadAuditAndAI();
      onDataChanged?.();
    } catch (err) {
      onToast?.(err instanceof ApiError ? err.message : '更新成员角色失败', 'error');
    } finally {
      setMemberBusyId(null);
    }
  };

  const handleRemoveMember = async (m: WorkspaceMember) => {
    try {
      await api.removeWorkspaceMember(workspace.id, m.userId);
      setLiveMembers((prev) => prev.filter((x) => x.userId !== m.userId));
      onToast?.(`已将「${m.displayName}」移出团队`, 'info');
      loadAuditAndAI();
      onDataChanged?.();
    } catch (err) {
      onToast?.(err instanceof ApiError ? err.message : '移除成员失败', 'error');
    }
  };

  const handleLeaveWorkspace = async () => {
    try {
      await api.leaveWorkspace(workspace.id);
    } catch (err) {
      onToast?.(
        err instanceof ApiError && err.status === 409
          ? err.message || '您是该团队唯一的所有者，请先将其他成员设为所有者后再退出'
          : err instanceof ApiError
            ? err.message
            : '退出团队失败',
        'error',
      );
      return;
    }
    if (onWorkspaceLeft) {
      await onWorkspaceLeft(workspace.name);
    } else {
      onToast?.(`已退出团队「${workspace.name}」`, 'info');
      onDataChanged?.();
    }
  };

  const executeOffboard = async () => {
    setHandingOver(true);
    try {
      const cfm = await api.mintConfirmToken('governance.offboarding.execute', workspace.id, departingId, {
        departingUserId: departingId,
        targetUserId: targetId,
      });
      const res = await api.executeOffboarding(
        workspace.id,
        { departingUserId: departingId, targetUserId: targetId },
        cfm.confirmToken,
      );
      onToast?.(
        `交接完成：已移交 ${res.transferredTasksCount} 项团队任务与 ${res.transferredListsCount} 个团队计划（个人私密内容未受影响）`,
        'success',
      );
      setDepartingId('');
      setTargetId('');
      await loadMembers();
      loadAuditAndAI();
      onDataChanged?.();
    } catch (e) {
      onToast?.(e instanceof ApiError ? e.message : '离职交接失败', 'error');
    } finally {
      setHandingOver(false);
    }
  };

  const executePurgePrivate = async (phrase: string) => {
    if (phrase !== 'PURGE-PRIVATE') {
      onToast?.('确认口令不匹配，已取消操作', 'info');
      return;
    }
    try {
      const cfm = await api.mintConfirmToken('auth.purge_private_vault', workspace.id, workspace.id, {
        workspaceId: workspace.id,
      });
      await api.purgePrivateVault(workspace.id, cfm.confirmToken);
      onToast?.('已清空个人私密空间数据', 'info');
      loadAuditAndAI();
      onDataChanged?.();
    } catch (e) {
      onToast?.(e instanceof ApiError ? e.message : '清空失败', 'error');
    }
  };

  const handleSaveAI = async () => {
    try {
      await api.saveAISettings(workspace.id, {
        providerName: 'openai_compatible',
        baseUrl: aiBaseUrl.trim(),
        modelName: aiModel.trim(),
        apiKey: aiApiKey.trim() || undefined,
        isEnabled: aiEnabled,
      });
      setAiApiKey('');
      onToast?.('自定义模型配置已保存', 'success');
    } catch (e) {
      onToast?.(e instanceof ApiError ? e.message : '保存模型配置失败', 'error');
    }
  };

  const actionLabels: Record<string, string> = {
    'workspace.create': '创建工作空间',
    'workspace.member_add': '添加团队成员',
    'workspace.member_role_update': '调整成员角色',
    'workspace.member_remove': '移除团队成员',
    'workspace.member_leave': '成员主动退出团队',
    'workspace.invite_link_create': '生成团队邀请链接',
    'workspace.invite_link_revoke': '撤销团队邀请链接',
    'workspace.invite_link_join': '通过邀请链接加入团队',
    'auth.api_key.create': '创建访问密钥',
    'auth.purge_private_vault': '清空个人私密空间',
    'task.publish_to_team': '公开任务至团队',
    'bridge.create_connection': '建立序格连接',
    'bridge.delete_connection': '解除序格连接',
    'governance.offboarding.execute': '执行成员离职交接',
  };

  const targetLabels: Record<string, string> = {
    workspace: '工作空间',
    api_key: '访问密钥',
    task: '任务',
    phasegrid_connection: '序格连接',
    user: '成员账号',
    invite_link: '邀请链接',
  };

  return (
    <div className="flex flex-col gap-4">
      {/* Personal Space Privacy Wall + Quick-Create Team (1:1 aligned with 绘界 DiagramForge) */}
      {!isTeam ? (
        <div
          data-testid="personal-space-private-notice"
          className="rounded-2xl border border-brand-border bg-brand-soft/60 p-4.5 dark:bg-brand/12"
        >
          <div className="flex items-start gap-3">
            <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl bg-brand text-brand-foreground">
              <Lock className="h-5 w-5" />
            </div>
            <div className="min-w-0 flex-1">
              <h3 className="m-0 text-sm font-bold text-fg">
                个人空间仅自己可见，不支持拉人协作
              </h3>
              <p className="mt-1.5 mb-0 text-xs leading-relaxed text-fg-secondary">
                个人空间用于管理您的私人待办、番茄专注与习惯打卡，不会作为团队共享。只有新建独立团队后，才可以搜索同事加入或生成邀请链接协作，确保个人事务与团队项目严格隔离。
              </p>

              <form
                onSubmit={(e) => void handleQuickCreateTeam(e)}
                className="mt-3.5 flex flex-wrap items-center gap-2"
              >
                <Input
                  size="sm"
                  data-testid="admin-quick-create-team-input"
                  wrapperClassName="min-w-[220px] flex-1"
                  value={newTeamName}
                  onChange={(e) => setNewTeamName(e.target.value)}
                  maxLength={60}
                  placeholder="输入新团队名称，例如：核心架构研发团队"
                />
                <Button
                  type="submit"
                  variant="primary"
                  size="sm"
                  data-testid="admin-quick-create-team-submit"
                  loading={creatingTeam}
                  disabled={!newTeamName.trim()}
                  leadingIcon={<Plus className="h-3.5 w-3.5" />}
                >
                  新建团队并邀请成员
                </Button>
              </form>
            </div>
          </div>
        </div>
      ) : (
        /* TEAM SPACE: Search & Add + Invite Links + Member Table (1:1 aligned with 绘界 DiagramForge) */
        <div className="flex flex-col gap-4">
          {isAdmin && (
            <div className="rounded-xl border border-line bg-subtle/60 p-3.5">
              <div className="mb-2.5 flex flex-wrap items-center gap-1.5 text-xs font-semibold text-fg">
                <UserPlus className="h-3.5 w-3.5 text-brand" />
                <span>添加成员</span>
                <span className="text-[11px] font-normal text-fg-muted">
                  搜索同组织的用户，直接加入当前团队
                </span>
              </div>
              <UserSearchAdd
                testId="admin-member-search"
                workspaceId={workspace.id}
                roleOptions={assignableRoleOptions}
                defaultRole="member"
                membershipLabel={(u) => {
                  if (u.memberRole) return `已是${roleLabel(u.memberRole)}`;
                  return liveMembers.some((m) => m.userId === u.id) ? '已是成员' : null;
                }}
                onAdd={handleAddSearchedMember}
              />
            </div>
          )}

          {isAdmin && <InviteLinksSection workspaceId={workspace.id} onToast={onToast} />}

          {/* Team Members Table */}
          <div>
            <div className="mb-2 flex items-center justify-between gap-2">
              <div className="flex items-center gap-1.5">
                <Users className="h-3.5 w-3.5 text-brand" />
                <h4 className="m-0 text-xs font-bold text-fg">
                  团队成员 ({liveMembers.length})
                </h4>
              </div>
              <div className="flex items-center gap-1.5">
                <button
                  type="button"
                  onClick={() => void loadMembers()}
                  className="inline-flex cursor-pointer items-center gap-1 rounded-md px-2 py-1 text-[11px] text-fg-muted transition-colors hover:bg-muted hover:text-fg"
                >
                  <RefreshCw className={`h-3 w-3 ${loadingMembers ? 'animate-spin' : ''}`} />
                  刷新
                </button>
                <button
                  type="button"
                  data-testid="admin-leave-workspace"
                  onClick={() => setConfirmAction({ kind: 'leave' })}
                  className="inline-flex cursor-pointer items-center gap-1 rounded-md border border-line bg-surface px-2.5 py-1 text-[11px] font-medium text-fg-secondary transition-colors hover:border-rose-500/45 hover:text-rose-600 dark:hover:text-rose-400"
                >
                  <LogOut className="h-3 w-3" />
                  退出团队
                </button>
              </div>
            </div>

            {loadingMembers && liveMembers.length === 0 ? (
              <div className="flex items-center justify-center gap-2 py-8 text-xs text-fg-muted">
                <Loader2 className="h-4 w-4 animate-spin text-brand" />
                正在加载成员列表...
              </div>
            ) : (
              <div
                data-testid="admin-members-table"
                className="overflow-hidden rounded-xl border border-line bg-surface"
              >
                <table className="w-full border-collapse text-left text-xs">
                  <thead className="bg-subtle/80 text-[11px] font-semibold text-fg-muted">
                    <tr>
                      <th className="px-3.5 py-2">成员</th>
                      <th className="px-3.5 py-2">账号标识</th>
                      <th className="px-3.5 py-2">角色</th>
                      <th className="px-3.5 py-2 text-right">加入时间</th>
                      {isAdmin && <th className="px-3.5 py-2 text-right">操作</th>}
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-line">
                    {liveMembers.map((m) => {
                      const isSelf = meId === m.userId;
                      const canManageTarget =
                        isAdmin && !isSelf && (isOwner || m.role !== 'owner');
                      const name = m.displayName || '成员';
                      return (
                        <tr
                          key={m.userId}
                          data-testid={`admin-member-row-${m.userId}`}
                          className="transition-colors hover:bg-subtle/50"
                        >
                          <td className="px-3.5 py-2.5">
                            <div className="flex items-center gap-2">
                              <Avatar name={name} src={m.avatarUrl || undefined} size="sm" />
                              <span className="font-medium text-fg">
                                {name}
                                {isSelf && (
                                  <span className="ml-1.5 text-[10.5px] font-normal text-fg-muted">(我)</span>
                                )}
                              </span>
                            </div>
                          </td>
                          <td className="px-3.5 py-2.5 text-fg-secondary">
                            {formatDisplayEmail(m.emailDisplay)}
                          </td>
                          <td className="px-3.5 py-2.5">
                            {canManageTarget ? (
                              <Select
                                aria-label={`${name} 的角色`}
                                data-testid={`admin-member-role-${m.userId}`}
                                size="xs"
                                variant="ghost"
                                minMenuWidth={118}
                                wrapperClassName="w-[106px]"
                                disabled={memberBusyId === m.userId}
                                value={m.role}
                                options={assignableRoleOptions.map((o) => ({
                                  value: o.value,
                                  label: o.label,
                                }))}
                                onValueChange={(next) => {
                                  if (next) void handleChangeMemberRole(m, next as WorkspaceRole);
                                }}
                              />
                            ) : (
                              <Badge size="sm" tone={roleTone(m.role)}>
                                {roleLabel(m.role)}
                              </Badge>
                            )}
                          </td>
                          <td className="px-3.5 py-2.5 text-right text-[11px] text-fg-muted">
                            {formatDateTime(m.joinedAtMs)}
                          </td>
                          {isAdmin && (
                            <td className="px-3.5 py-2.5 text-right">
                              {canManageTarget && (
                                <button
                                  type="button"
                                  title="移除成员"
                                  aria-label={`移除 ${name}`}
                                  data-testid={`admin-member-remove-${m.userId}`}
                                  onClick={() => setConfirmAction({ kind: 'remove', member: m })}
                                  className="inline-flex h-6 w-6 cursor-pointer items-center justify-center rounded-md text-fg-muted transition-colors hover:bg-rose-500/15 hover:text-rose-600 dark:hover:text-rose-400"
                                >
                                  <Trash2 className="h-3.5 w-3.5" />
                                </button>
                              )}
                            </td>
                          )}
                        </tr>
                      );
                    })}
                    {liveMembers.length === 0 && (
                      <tr>
                        <td colSpan={isAdmin ? 5 : 4} className="px-3.5 py-6 text-center text-fg-muted">
                          暂无团队成员记录
                        </td>
                      </tr>
                    )}
                  </tbody>
                </table>
              </div>
            )}
          </div>

          {/* Atomic Team-Only Offboarding Handover */}
          {isAdmin && liveMembers.length >= 2 && (
            <div className="rounded-xl border border-line bg-subtle/60 p-3.5">
              <div className="mb-2 flex items-center gap-1.5 text-xs font-semibold text-fg">
                <UserCheck className="h-3.5 w-3.5 text-brand" />
                <span>成员离职工作交接</span>
                <span className="text-[11px] font-normal text-fg-muted">
                  一键将离职成员名下的团队任务与计划移交给接替人，不触碰个人空间
                </span>
              </div>
              <div className="flex flex-wrap items-center gap-2">
                <Select
                  size="sm"
                  aria-label="选择离职成员"
                  placeholder="选择离职成员..."
                  wrapperClassName="w-[164px]"
                  value={departingId || null}
                  options={liveMembers.map((m) => ({ value: m.userId, label: m.displayName }))}
                  onValueChange={(v) => setDepartingId(v || '')}
                />
                <span className="text-xs text-fg-muted">交接给</span>
                <Select
                  size="sm"
                  aria-label="选择接替成员"
                  placeholder="选择接替成员..."
                  wrapperClassName="w-[164px]"
                  value={targetId || null}
                  options={liveMembers.map((m) => ({ value: m.userId, label: m.displayName }))}
                  onValueChange={(v) => setTargetId(v || '')}
                />
                <Button
                  variant="secondary"
                  size="sm"
                  loading={handingOver}
                  leadingIcon={<UserCheck size={13} />}
                  onClick={() => {
                    if (!departingId || !targetId || departingId === targetId) {
                      onToast?.('请选择不同的离职成员与交接负责人', 'info');
                      return;
                    }
                    setConfirmAction({ kind: 'offboard' });
                  }}
                >
                  执行工作交接
                </Button>
              </div>
            </div>
          )}
        </div>
      )}

      {/* Workspace Basic Settings */}
      <div className="rounded-xl border border-line bg-surface p-4">
        <h3 className="mb-3 text-[13.5px] font-bold text-fg">
          {isTeam ? '团队名称与专注容量设置' : '个人空间与专注容量设置'}
        </h3>
        <div className="flex flex-wrap items-end gap-3">
          <div className="min-w-[200px] flex-1">
            <Input
              size="sm"
              label={isTeam ? '团队名称' : '空间名称'}
              value={wsName}
              onChange={(e) => setWsName(e.target.value)}
              disabled={!isAdmin}
            />
          </div>
          <div className="w-[170px]">
            <Input
              size="sm"
              label="每日健康专注上限（分钟）"
              type="number"
              min={60}
              max={720}
              step={30}
              value={String(dailyCap)}
              onChange={(e) => setDailyCap(Number(e.target.value) || 360)}
              disabled={!isAdmin}
            />
          </div>
          {isAdmin && (
            <Button
              variant="primary"
              size="sm"
              loading={savingWs}
              leadingIcon={<Save size={13} />}
              onClick={handleSaveWorkspace}
            >
              保存设置
            </Button>
          )}
        </div>
      </div>

      {/* Self-hosted BYOK AI settings */}
      {showByok && isAdmin && (
        <div className="rounded-xl border border-line bg-surface p-4">
          <h3 className="mb-1.5 text-[13.5px] font-bold text-fg">私有部署自定义模型接口</h3>
          <p className="mb-3 text-xs text-fg-muted">
            私有部署模式下可接入兼容 OpenAI 格式的内部模型服务；未配置时自动使用内置智能拆解规则。
          </p>
          <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
            <Input
              size="sm"
              value={aiBaseUrl}
              onChange={(e) => setAiBaseUrl(e.target.value)}
              placeholder="接口地址，如 https://api.example.com/v1"
            />
            <Input
              size="sm"
              value={aiModel}
              onChange={(e) => setAiModel(e.target.value)}
              placeholder="模型名称，如 qwen-max"
            />
            <Input
              size="sm"
              type="password"
              value={aiApiKey}
              onChange={(e) => setAiApiKey(e.target.value)}
              placeholder={aiKeyLast4 ? `已保存密钥（尾号 ${aiKeyLast4}），留空则保持不变` : '输入模型访问密钥'}
            />
            <div className="flex items-center justify-between gap-2">
              <Checkbox size="sm" checked={aiEnabled} onChange={setAiEnabled} label="启用自定义模型" />
              <Button variant="primary" size="sm" onClick={handleSaveAI}>
                保存配置
              </Button>
            </div>
          </div>
        </div>
      )}

      {/* Audit logs */}
      {isAdmin && (
        <div className="rounded-xl border border-line bg-surface p-4">
          <div className="mb-2.5 flex items-center justify-between">
            <div className="flex items-center gap-2">
              <ShieldCheck size={15} className="text-brand" />
              <h3 className="m-0 text-[13.5px] font-bold text-fg">安全操作记录</h3>
            </div>
            <Badge size="sm" tone={chainIntact ? 'success' : 'danger'} icon={<CheckCircle2 size={11} />}>
              {chainIntact ? '日志校验完整' : '发现异常变动'}
            </Badge>
          </div>
          {logs.length === 0 ? (
            <div className="text-[12.5px] text-fg-muted">暂无关键治理操作记录。</div>
          ) : (
            <div className="tk-scrollbar flex max-h-[190px] flex-col gap-1.5 overflow-y-auto">
              {logs.slice(0, 20).map((log) => (
                <div
                  key={log.id}
                  className="flex items-center justify-between gap-2.5 rounded-lg bg-subtle px-2.5 py-1.5 text-xs text-fg-secondary"
                >
                  <span>
                    <strong className="text-fg">#{log.seqNo}</strong> · {actionLabels[log.action] || '空间安全操作'} ·{' '}
                    {targetLabels[log.targetType] || '业务对象'}
                  </span>
                  <span className="shrink-0 text-fg-dim">{new Date(log.createdAtMs).toLocaleString()}</span>
                </div>
              ))}
            </div>
          )}
        </div>
      )}

      {/* Personal Private Space Cleanup */}
      {!isTeam && (
        <div className="flex items-center justify-between gap-3 rounded-xl border border-red-500/30 bg-red-500/8 p-3.5">
          <div>
            <div className="flex items-center gap-1.5 text-[13.5px] font-bold text-red-600 dark:text-red-400">
              <Lock size={14} />
              <span>清空个人空间数据</span>
            </div>
            <div className="mt-0.5 text-xs text-fg-secondary">
              彻底清除个人空间下的全部任务、步骤与时间块（不影响您所在的任何团队空间）。
            </div>
          </div>
          <Button
            variant="danger"
            size="sm"
            leadingIcon={<Trash2 size={13} />}
            onClick={() => setConfirmPurge(true)}
          >
            清空个人数据
          </Button>
        </div>
      )}

      {confirmAction && (
        <ConfirmDialog
          open
          danger={confirmAction.kind !== 'offboard'}
          title={
            confirmAction.kind === 'remove'
              ? `移除成员「${confirmAction.member.displayName}」？`
              : confirmAction.kind === 'leave'
                ? `确认退出团队「${workspace.name}」？`
                : '确认执行成员离职交接'
          }
          message={
            confirmAction.kind === 'remove'
              ? `移除后，「${confirmAction.member.displayName}」将无法再访问「${workspace.name}」中的团队任务与计划，其在该团队下的访问密钥将立即失效。`
              : confirmAction.kind === 'leave'
                ? '退出后您将无法再访问该团队的计划与任务，需要管理员重新添加或通过邀请链接才能再次加入。'
                : '该操作仅移交离职成员名下的团队共享任务与计划，不会触碰或泄露其个人私密空间内容。'
          }
          confirmLabel={
            confirmAction.kind === 'remove'
              ? '确认移除'
              : confirmAction.kind === 'leave'
                ? '确认退出'
                : '确认交接'
          }
          onClose={() => setConfirmAction(null)}
          onConfirm={() => {
            const act = confirmAction;
            setConfirmAction(null);
            if (act.kind === 'remove') {
              void handleRemoveMember(act.member);
            } else if (act.kind === 'leave') {
              void handleLeaveWorkspace();
            } else {
              void executeOffboard();
            }
          }}
        />
      )}

      <PromptDialog
        open={confirmPurge}
        title="清空个人私密空间数据"
        label="该操作不可恢复，请输入 PURGE-PRIVATE 以确认清空："
        placeholder="PURGE-PRIVATE"
        confirmLabel="确认清空"
        onClose={() => setConfirmPurge(false)}
        onSubmit={executePurgePrivate}
      />
    </div>
  );
};
