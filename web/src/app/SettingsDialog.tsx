// Settings center powered by @tokeny/ui Dialog & semantic dual-theme tokens
import React, { useState } from 'react';
import { Button, Select, Textarea } from '@tokeny/ui';
import { CalendarDays, Download, FileSpreadsheet, FileText, LayoutTemplate, Link2, Lock, Upload, Users } from 'lucide-react';
import { api, ApiError } from '../api';
import { TokenyModal } from '../components/TokenyShell';
import { IcalAndApiKeyPanel } from '../panels/IcalAndApiKeyPanel';
import { PhaseGridBridgePanel } from '../panels/PhaseGridBridgePanel';
import { SopTemplateCatalogPanel } from '../panels/SopTemplateCatalogPanel';
import { WorkspaceGovernancePanel } from '../panels/WorkspaceGovernancePanel';
import type { BootstrapResponse, ListItem, TaskItem, WorkspaceMember, WorkspaceSummary } from '../types';

export type SettingsTab = 'workspace' | 'phasegrid' | 'calendar' | 'templates' | 'data';

const TABS: { key: SettingsTab; label: string; icon: React.ReactNode; desc: string }[] = [
  { key: 'workspace', label: '空间与成员', icon: <Users size={15} />, desc: '管理工作空间名称、成员与交接、操作记录。' },
  { key: 'phasegrid', label: '序格联通', icon: <Link2 size={15} />, desc: '连接序格项目管理，导入分配给你的项目任务，进度自动双向同步。' },
  { key: 'calendar', label: '日历与接口', icon: <CalendarDays size={15} />, desc: '把日程订阅到系统日历，或为自动化工具创建访问密钥。' },
  { key: 'templates', label: '模板库', icon: <LayoutTemplate size={15} />, desc: '从常用工作模板一键创建列表和任务。' },
  { key: 'data', label: '导入导出', icon: <Download size={15} />, desc: '导出日程与周报，或从表格批量导入任务。' },
];

interface Props {
  open: boolean;
  tab: SettingsTab;
  onTabChange: (t: SettingsTab) => void;
  onClose: () => void;
  boot: BootstrapResponse;
  workspace: WorkspaceSummary;
  members: WorkspaceMember[];
  lists: ListItem[];
  tasks: TaskItem[];
  todayYmd: number;
  onDataChanged: () => void;
  onTeamCreated?: (ws: WorkspaceSummary) => Promise<void> | void;
  onWorkspaceLeft?: (leftName: string) => Promise<void> | void;
  onTemplateCreated: (listId: string) => void;
  onToast: (msg: string, tone?: 'info' | 'success' | 'error') => void;
}

export const SettingsDialog: React.FC<Props> = ({
  open,
  tab,
  onTabChange,
  onClose,
  boot,
  workspace,
  members,
  lists,
  tasks,
  todayYmd,
  onDataChanged,
  onTeamCreated,
  onWorkspaceLeft,
  onTemplateCreated,
  onToast,
}) => {
  const [csv, setCsv] = useState('');
  const [csvList, setCsvList] = useState('');
  const [importing, setImporting] = useState(false);
  const isTeam = workspace.kind === 'team';
  const tabs: { key: SettingsTab; label: string; icon: React.ReactNode; desc: string }[] = [
    isTeam
      ? { key: 'workspace', label: '团队与成员', icon: <Users size={15} />, desc: '管理团队名称、邀请或交接团队成员、查看操作记录。' }
      : { key: 'workspace', label: '个人空间', icon: <Lock size={15} />, desc: '管理个人空间名称、每日专注上限与安全记录。' },
    ...TABS.slice(1),
  ];
  const current = tabs.find((t) => t.key === tab) || tabs[0];
  const wsId = workspace.id;
  const scopedLists = lists.filter((l) => l.visibility === (isTeam ? 'team' : 'private'));

  const doImport = async () => {
    const defaultList = isTeam
      ? scopedLists.find((l) => l.kind !== 'triage') || scopedLists[0]
      : lists.find((l) => l.kind === 'inbox');
    const listId = csvList || defaultList?.id || '';
    if (!csv.trim() || !listId) return;
    setImporting(true);
    try {
      const res = await api.importCSV(wsId, csv, listId);
      onToast(`已导入 ${res.importedCount} 项任务`, 'success');
      setCsv('');
      onDataChanged();
    } catch (e) {
      onToast(e instanceof ApiError ? e.message : '导入失败，请检查表格格式', 'error');
    } finally {
      setImporting(false);
    }
  };

  return (
    <TokenyModal
      open={open}
      title={isTeam ? `团队成员与空间设置 · ${workspace.name}` : '个人空间设置与安全'}
      width={1000}
      onClose={onClose}
      bodyClassName="overflow-hidden py-4"
      testId="settings-dialog"
    >
      <div className="tg-settings">
        <nav className="tg-settings-nav">
          {tabs.map((t) => (
            <button key={t.key} type="button" className={tab === t.key ? 'active' : ''} onClick={() => onTabChange(t.key)}>
              {t.icon} {t.label}
            </button>
          ))}
        </nav>
        <div className="tg-settings-body tk-scrollbar">
          <h3>{current.label}</h3>
          <p className="tg-settings-desc">{current.desc}</p>
          {tab === 'workspace' && (
            <WorkspaceGovernancePanel
              key={wsId}
              boot={boot}
              workspace={workspace}
              members={members}
              onDataChanged={onDataChanged}
              onTeamCreated={onTeamCreated}
              onWorkspaceLeft={onWorkspaceLeft}
              onToast={onToast}
            />
          )}
          {tab === 'phasegrid' && (
            <PhaseGridBridgePanel key={wsId} workspaceId={wsId} tasks={tasks} onDataChanged={onDataChanged} onToast={onToast} />
          )}
          {tab === 'calendar' && <IcalAndApiKeyPanel key={wsId} workspaceId={wsId} onToast={onToast} />}
          {tab === 'templates' && (
            <SopTemplateCatalogPanel
              key={wsId}
              workspaceId={wsId}
              spaceKind={workspace.kind}
              onToast={onToast}
              onInstantiated={(listId, count) => {
                onToast(`已从模板创建 ${count} 项任务`, 'success');
                onTemplateCreated(listId);
              }}
            />
          )}
          {tab === 'data' && (
            <div>
              <div className="tg-export-grid">
                <a
                  className="tg-export-card"
                  href={`/api/v1/workspaces/${wsId}/export/pdf/daily-planner?dayYmd=${todayYmd}`}
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  <FileText size={20} className="shrink-0 text-brand" />
                  <span>
                    今日计划 PDF<small>我的一天与日程安排</small>
                  </span>
                </a>
                <a
                  className="tg-export-card"
                  href={`/api/v1/workspaces/${wsId}/export/pdf/weekly-report`}
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  <FileText size={20} className="shrink-0 text-teal-500" />
                  <span>
                    本周周报 PDF<small>本周完成与进行中的任务</small>
                  </span>
                </a>
                <a className="tg-export-card" href={`/api/v1/workspaces/${wsId}/export/csv`} target="_blank" rel="noopener noreferrer">
                  <FileSpreadsheet size={20} className="shrink-0 text-emerald-500" />
                  <span>
                    全部任务表格<small>可用 Excel 打开</small>
                  </span>
                </a>
              </div>
              <h4 className="mb-2 text-sm font-semibold text-fg">从表格导入</h4>
              <p className="tg-settings-desc mb-2.5">
                第一行为表头，至少包含「标题」列，可选「优先级」「预计分钟」「计划日」「备注」。导出的任务表格可直接再导入。
              </p>
              <div className="tg-field max-w-[320px]">
                <span>{isTeam ? '导入到团队计划' : '导入到列表'}</span>
                <Select
                  size="sm"
                  wrapperClassName="w-full"
                  aria-label={isTeam ? '导入到团队计划' : '导入到列表'}
                  value={csvList || '__default'}
                  options={[
                    ...(!isTeam ? [{ value: '__default', label: '收集箱（默认）' }] : []),
                    ...scopedLists
                      .filter((l) => l.kind !== 'inbox')
                      .map((l) => ({ value: l.id, label: l.name })),
                  ]}
                  onValueChange={(next) => setCsvList(!next || next === '__default' ? '' : next)}
                />
              </div>
              <Textarea
                size="sm"
                rows={6}
                wrapperClassName="w-full"
                className="font-mono text-[12.5px]"
                placeholder={'标题,优先级,预计分钟,备注\n整理季度复盘材料,p1,60,周五前发给主管'}
                value={csv}
                onChange={(e) => setCsv(e.target.value)}
              />
              <div className="mt-2.5">
                <Button
                  variant="primary"
                  size="sm"
                  loading={importing}
                  disabled={!csv.trim()}
                  leadingIcon={<Upload size={14} />}
                  onClick={() => void doImport()}
                >
                  开始导入
                </Button>
              </div>
            </div>
          )}
        </div>
      </div>
    </TokenyModal>
  );
};
