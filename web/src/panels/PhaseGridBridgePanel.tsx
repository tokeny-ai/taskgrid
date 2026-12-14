import React, { useEffect, useState } from 'react';
import { Badge, Button, Checkbox, ConfirmDialog, IconButton, Select } from '@tokeny/ui';
import {
  AlertTriangle,
  CheckCircle2,
  Link2,
  Plus,
  RefreshCw,
  Search,
  Send,
  Trash2,
} from 'lucide-react';
import { api, ApiError } from '../api';
import type { PhaseGridConnection, PhaseGridDiscoveredTask, TaskItem, Visibility } from '../types';

interface Props {
  workspaceId: string;
  tasks?: TaskItem[];
  onDataChanged?: () => void;
  onToast?: (msg: string, tone?: 'info' | 'success' | 'error') => void;
}

export const PhaseGridBridgePanel: React.FC<Props> = ({ workspaceId, tasks = [], onDataChanged, onToast }) => {
  const [connections, setConnections] = useState<PhaseGridConnection[]>([]);
  const [loading, setLoading] = useState(true);
  const [showAdd, setShowAdd] = useState(false);

  const [baseUrl, setBaseUrl] = useState('');
  const [apiKey, setApiKey] = useState('');
  const [name, setName] = useState('');
  const [scopeVisibility, setScopeVisibility] = useState<Visibility>('team');
  const [probedWorkspaces, setProbedWorkspaces] = useState<{ id: string; name: string }[]>([]);
  const [selectedRemoteWsId, setSelectedRemoteWsId] = useState('');
  const [probing, setProbing] = useState(false);
  const [creating, setCreating] = useState(false);

  const [activeConnId, setActiveConnId] = useState<string | null>(null);
  const [discovered, setDiscovered] = useState<PhaseGridDiscoveredTask[]>([]);
  const [discovering, setDiscovering] = useState(false);
  const [selectedImportKeys, setSelectedImportKeys] = useState<Record<string, boolean>>({});
  const [syncingId, setSyncingId] = useState<string | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<PhaseGridConnection | null>(null);

  const [tsTaskId, setTsTaskId] = useState('');
  const [tsMinutes, setTsMinutes] = useState(60);
  const [tsNote, setTsNote] = useState('');
  const [pushingTs, setPushingTs] = useState(false);

  const [errMsg, setErrMsg] = useState('');

  const loadConnections = async () => {
    setLoading(true);
    try {
      const res = await api.listPhaseGridConnections(workspaceId);
      setConnections(res.connections || []);
    } catch (e) {
      setErrMsg(e instanceof ApiError ? e.message : '加载序格连接失败');
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void loadConnections();
  }, [workspaceId]);

  const linkedTasks = tasks.filter((t) => Boolean(t.phasegridBadge));

  const handleProbe = async () => {
    setErrMsg('');
    if (!baseUrl.trim() || !apiKey.trim()) {
      setErrMsg('请先填写序格服务地址与序格访问密钥');
      return;
    }
    setProbing(true);
    try {
      const res = await api.probePhaseGridWorkspaces(workspaceId, baseUrl.trim(), apiKey.trim());
      const list = res.remoteWorkspaces || [];
      setProbedWorkspaces(list);
      if (list.length > 0) {
        setSelectedRemoteWsId(list[0].id);
        if (!name.trim()) setName(`序格 · ${list[0].name}`);
      }
      onToast?.(`已发现 ${list.length} 个可连通的序格空间`, 'success');
    } catch (e) {
      setErrMsg(e instanceof ApiError ? e.message : '连接探测失败，请检查服务地址和密钥');
    } finally {
      setProbing(false);
    }
  };

  const handleCreate = async () => {
    setErrMsg('');
    setCreating(true);
    try {
      const targetWs = probedWorkspaces.find((w) => w.id === selectedRemoteWsId);
      await api.createPhaseGridConnection(workspaceId, {
        name: name.trim() || (targetWs ? `序格 · ${targetWs.name}` : '序格项目同步'),
        baseUrl: baseUrl.trim(),
        remoteWorkspaceId: selectedRemoteWsId,
        remoteWorkspaceName: targetWs?.name || '',
        apiKey: apiKey.trim(),
        scopeVisibility,
      });
      setApiKey('');
      setName('');
      setProbedWorkspaces([]);
      setShowAdd(false);
      await loadConnections();
      onToast?.('序格双向连接已建立', 'success');
    } catch (e) {
      setErrMsg(e instanceof ApiError ? e.message : '建立连接失败');
    } finally {
      setCreating(false);
    }
  };

  const handleDiscover = async (connId: string) => {
    setErrMsg('');
    setActiveConnId(connId);
    setDiscovering(true);
    try {
      const res = await api.discoverPhaseGridTasks(workspaceId, connId);
      const list = res.tasks || [];
      setDiscovered(list);
      const initSel: Record<string, boolean> = {};
      list.forEach((t) => {
        if (!t.alreadyLinked) initSel[`${t.remoteProjectId}:${t.remoteTaskId}`] = true;
      });
      setSelectedImportKeys(initSel);
    } catch (e) {
      setErrMsg(e instanceof ApiError ? e.message : '拉取序格待办任务失败');
    } finally {
      setDiscovering(false);
    }
  };

  const handleImport = async () => {
    if (!activeConnId) return;
    const items = discovered
      .filter((t) => selectedImportKeys[`${t.remoteProjectId}:${t.remoteTaskId}`] && !t.alreadyLinked)
      .map((t) => ({ remoteProjectId: t.remoteProjectId, remoteTaskId: t.remoteTaskId }));
    if (items.length === 0) {
      onToast?.('请至少勾选一条未导入的序格任务', 'info');
      return;
    }
    try {
      const res = await api.importPhaseGridTasks(workspaceId, activeConnId, { items });
      onToast?.(`已导入 ${res.importedCount} 条序格项目任务`, 'success');
      setActiveConnId(null);
      await loadConnections();
      onDataChanged?.();
    } catch (e) {
      setErrMsg(e instanceof ApiError ? e.message : '导入任务失败');
    }
  };

  const handleSyncNow = async (connId: string) => {
    setSyncingId(connId);
    setErrMsg('');
    try {
      const res = await api.syncPhaseGridNow(workspaceId, connId);
      onToast?.(`同步完成：拉取更新 ${res.pulledUpdated} 项，回写序格 ${res.pushedUpdated} 项`, 'success');
      await loadConnections();
      onDataChanged?.();
    } catch (e) {
      setErrMsg(e instanceof ApiError ? e.message : '立即同步失败');
    } finally {
      setSyncingId(null);
    }
  };

  const confirmDelete = async (conn: PhaseGridConnection) => {
    try {
      const cfm = await api.mintConfirmToken('bridge.delete_connection', workspaceId, conn.id, {
        connectionId: conn.id,
      });
      await api.deletePhaseGridConnection(workspaceId, conn.id, cfm.confirmToken);
      onToast?.('已解除序格连接', 'info');
      await loadConnections();
      onDataChanged?.();
    } catch (e) {
      setErrMsg(e instanceof ApiError ? e.message : '解除连接失败');
    }
  };

  const handlePushTimesheet = async () => {
    if (!tsTaskId) {
      onToast?.('请先选择一条已关联序格的任务', 'info');
      return;
    }
    setPushingTs(true);
    setErrMsg('');
    try {
      const today = new Date().toISOString().slice(0, 10);
      const res = await api.pushPhaseGridTimesheetDraft(workspaceId, {
        localTaskId: tsTaskId,
        workDate: today,
        minutes: tsMinutes,
        description: tsNote.trim() || '事格专注执行同步工时',
      });
      onToast?.(`工时草稿已推送至序格（今日累计 ${res.totalDayTaskMinutes} 分钟）`, 'success');
      setTsNote('');
    } catch (e) {
      setErrMsg(e instanceof ApiError ? e.message : '推送工时草稿失败');
    } finally {
      setPushingTs(false);
    }
  };

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h3 className="m-0 text-[15px] font-bold text-fg">序格 PhaseGrid 双向联通</h3>
          <p className="mt-1 text-[12.5px] text-fg-muted">
            将序格项目里的关键路径任务拉入今日时间块，状态与微步骤进度自动双向同步，专注时长可一键回填工时草稿。
          </p>
        </div>
        <Button
          variant="primary"
          size="sm"
          leadingIcon={<Plus size={14} />}
          onClick={() => {
            setErrMsg('');
            setShowAdd((v) => !v);
          }}
        >
          {showAdd ? '收起表单' : '连接序格空间'}
        </Button>
      </div>

      {errMsg && (
        <div className="flex items-center gap-2 rounded-xl border border-red-500/30 bg-red-500/10 px-3 py-2.5 text-[12.5px] text-red-600 dark:text-red-400">
          <AlertTriangle size={14} className="shrink-0" />
          <span>{errMsg}</span>
        </div>
      )}

      {showAdd && (
        <div className="flex flex-col gap-3 rounded-xl border border-line bg-subtle p-4">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="flex flex-col gap-1 text-xs font-medium text-fg-secondary">
              <span>序格服务地址</span>
              <input
                className="tk-input"
                value={baseUrl}
                onChange={(e) => setBaseUrl(e.target.value)}
                placeholder="https://phasegrid.tokeny-ai.com"
              />
            </label>
            <label className="flex flex-col gap-1 text-xs font-medium text-fg-secondary">
              <span>序格访问密钥</span>
              <input
                className="tk-input"
                type="password"
                value={apiKey}
                onChange={(e) => setApiKey(e.target.value)}
                placeholder="输入序格个人或空间密钥"
              />
            </label>
          </div>

          <div className="flex flex-wrap items-center gap-2.5">
            <Button variant="secondary" size="sm" loading={probing} leadingIcon={<Search size={13} />} onClick={handleProbe}>
              检测可用序格空间
            </Button>
            {probedWorkspaces.length > 0 && (
              <div className="min-w-[200px]">
                <Select
                  size="sm"
                  aria-label="选择目标序格空间"
                  value={selectedRemoteWsId}
                  options={probedWorkspaces.map((w) => ({ value: w.id, label: w.name }))}
                  onValueChange={(next) => setSelectedRemoteWsId(next ?? '')}
                />
              </div>
            )}
            <Select
              size="sm"
              aria-label="导入可见范围"
              value={scopeVisibility}
              options={[
                { value: 'team', label: '导入至团队共享空间' },
                { value: 'private', label: '仅导入个人私密空间' },
              ]}
              onValueChange={(next) => setScopeVisibility(next as Visibility)}
            />
          </div>

          <div className="flex items-center justify-between gap-2.5">
            <input
              className="tk-input max-w-[280px]"
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="连接备注名称（可选）"
            />
            <Button variant="primary" size="sm" loading={creating} leadingIcon={<CheckCircle2 size={14} />} onClick={handleCreate}>
              保存并启用同步
            </Button>
          </div>
        </div>
      )}

      {loading ? (
        <div className="p-6 text-center text-[13px] text-fg-muted">正在加载序格连接...</div>
      ) : connections.length === 0 ? (
        <div className="rounded-xl border border-dashed border-line-strong bg-subtle p-7 text-center">
          <Link2 size={24} className="mx-auto mb-2 text-brand" />
          <div className="text-[13.5px] font-semibold text-fg">暂未连接序格空间</div>
          <div className="mt-1 text-[12.5px] text-fg-muted">
            点击右上角「连接序格空间」，即可自动发现你在序格中的项目任务并一键拉入今日日程。
          </div>
        </div>
      ) : (
        <div className="flex flex-col gap-2.5">
          {connections.map((conn) => (
            <div
              key={conn.id}
              className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-line bg-surface p-3.5"
            >
              <div className="min-w-[200px]">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-[13.5px] font-bold text-fg">{conn.name}</span>
                  <Badge size="sm" tone="brand">
                    {conn.scopeVisibility === 'team' ? '团队共享' : '个人私密'}
                  </Badge>
                  <Badge size="sm" tone="success">
                    {conn.syncMode === 'webhook_active' ? '实时推送' : '定时同步'}
                  </Badge>
                </div>
                <div className="mt-1 text-xs text-fg-muted">
                  {conn.baseUrl} · 已关联 {conn.linkedTasksCount} 条项目任务
                  {conn.lastSyncAtMs ? ` · 上次同步 ${new Date(conn.lastSyncAtMs).toLocaleTimeString()}` : ''}
                </div>
              </div>
              <div className="flex items-center gap-2">
                <Button variant="secondary" size="sm" leadingIcon={<Search size={13} />} onClick={() => handleDiscover(conn.id)}>
                  发现并导入任务
                </Button>
                <Button
                  variant="secondary"
                  size="sm"
                  loading={syncingId === conn.id}
                  leadingIcon={<RefreshCw size={13} />}
                  onClick={() => handleSyncNow(conn.id)}
                >
                  立即同步
                </Button>
                <IconButton
                  size="sm"
                  label="解除连接"
                  className="text-red-500 hover:bg-red-500/10 hover:text-red-600"
                  onClick={() => setDeleteTarget(conn)}
                >
                  <Trash2 size={14} />
                </IconButton>
              </div>
            </div>
          ))}
        </div>
      )}

      {activeConnId && (
        <div className="flex flex-col gap-2.5 rounded-xl border border-brand-border bg-brand-soft/60 p-3.5 dark:bg-brand/15">
          <div className="flex items-center justify-between">
            <span className="text-[13px] font-bold text-fg">从序格选择要拉入今日执行的任务</span>
            <div className="flex gap-2">
              <Button variant="secondary" size="sm" onClick={() => setActiveConnId(null)}>
                取消
              </Button>
              <Button variant="primary" size="sm" onClick={handleImport}>
                导入选中任务
              </Button>
            </div>
          </div>
          {discovering ? (
            <div className="text-[12.5px] text-brand">正在读取我在序格负责的项目任务...</div>
          ) : discovered.length === 0 ? (
            <div className="text-[12.5px] text-fg-muted">当前序格空间暂无指派给您的活跃任务。</div>
          ) : (
            <div className="tk-scrollbar flex max-h-[220px] flex-col gap-1.5 overflow-y-auto">
              {discovered.map((t) => {
                const key = `${t.remoteProjectId}:${t.remoteTaskId}`;
                return (
                  <label
                    key={key}
                    className={`flex items-center justify-between rounded-lg border border-line bg-surface px-2.5 py-2 text-[12.5px] ${
                      t.alreadyLinked ? 'cursor-default opacity-65' : 'cursor-pointer'
                    }`}
                  >
                    <div className="flex min-w-0 items-center gap-2">
                      <Checkbox
                        size="sm"
                        disabled={t.alreadyLinked}
                        checked={Boolean(selectedImportKeys[key])}
                        onChange={(checked) => setSelectedImportKeys((prev) => ({ ...prev, [key]: checked }))}
                      />
                      <span className="font-semibold text-fg">{t.title}</span>
                      <span className="text-[11.5px] text-fg-muted">
                        [{t.remoteProjectName}] {t.breadcrumb}
                      </span>
                    </div>
                    <span className={`shrink-0 text-[11px] ${t.isCritical ? 'font-semibold text-red-500' : 'text-fg-muted'}`}>
                      {t.alreadyLinked ? '已关联' : t.isCritical ? '关键路径' : `${t.progressPct}%`}
                    </span>
                  </label>
                );
              })}
            </div>
          )}
        </div>
      )}

      {linkedTasks.length > 0 && (
        <div className="flex flex-col gap-2.5 rounded-xl border border-line bg-subtle p-3.5">
          <div className="text-[13px] font-bold text-fg">回填专注工时至序格工时草稿</div>
          <div className="flex flex-wrap items-center gap-2">
            <div className="min-w-[200px] flex-1">
              <Select
                size="sm"
                aria-label="选择已关联序格的任务"
                value={tsTaskId}
                placeholder="选择已关联序格的任务..."
                options={[
                  { value: '', label: '选择已关联序格的任务...' },
                  ...linkedTasks.map((t) => ({ value: t.id, label: `${t.title}（已专注 ${t.actualFocusMin}m）` })),
                ]}
                onValueChange={(next) => setTsTaskId(next ?? '')}
              />
            </div>
            <input
              className="tk-input w-24"
              type="number"
              min={5}
              max={720}
              value={tsMinutes}
              onChange={(e) => setTsMinutes(Number(e.target.value) || 30)}
            />
            <span className="text-xs text-fg-muted">分钟</span>
            <input
              className="tk-input min-w-[160px] flex-1"
              value={tsNote}
              onChange={(e) => setTsNote(e.target.value)}
              placeholder="工作内容简述"
            />
            <Button variant="primary" size="sm" loading={pushingTs} leadingIcon={<Send size={13} />} onClick={handlePushTimesheet}>
              推送工时草稿
            </Button>
          </div>
        </div>
      )}

      {deleteTarget && (
        <ConfirmDialog
          open
          danger
          title="解除序格连接"
          message={`确定解除与「${deleteTarget.name}」的序格连接吗？本地已导入任务将保留，不再双向同步。`}
          confirmLabel="确认解除"
          onClose={() => setDeleteTarget(null)}
          onConfirm={() => confirmDelete(deleteTarget)}
        />
      )}
    </div>
  );
};
