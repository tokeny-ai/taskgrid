// TaskGrid Frontend Domain & API Types (Aligned 1:1 with D01-D08 v1.1.0)

export type AppMode = 'standalone' | 'cloud' | 'enterprise';
export type Visibility = 'private' | 'team';
export type ListKind = 'inbox' | 'triage' | 'personal' | 'team';
export type TaskStatus = 'triage' | 'todo' | 'doing' | 'blocked' | 'done' | 'cancelled';
export type TaskPriority = 'p0' | 'p1' | 'p2' | 'p3';
export type BlockKind = 'task_exec' | 'fixed_event' | 'focus_buffer';
export type EditorViewMode = 'timebox' | 'list' | 'matrix' | 'board';

export interface AuthUserDTO {
  id: string;
  tenantId: string;
  displayName: string;
  emailDisplay: string;
  avatarUrl: string;
  rechargeUrl: string;
}

export interface WorkspaceSummary {
  id: string;
  slug: string;
  name: string;
  kind: 'personal' | 'team';
  role: 'owner' | 'admin' | 'member' | 'viewer';
  memberCount?: number;
  timezone: string;
  dailyCapacityMin: number;
  workdayStartTick: number;
  workdayEndTick: number;
  breakStartTick: number;
  breakEndTick: number;
  isDefault: boolean;
  rev: number;
  aclRev: number;
}

export interface BootstrapResponse {
  mode: AppMode;
  ssoEnabled: boolean;
  managedAiOnly: boolean;
  authenticated: boolean;
  csrfToken: string;
  ssoLoginUrl: string;
  rechargeUrl: string;
  user: AuthUserDTO | null;
  workspaces: WorkspaceSummary[];
}

export type WorkspaceRole = 'owner' | 'admin' | 'member' | 'viewer';

export interface WorkspaceMember {
  userId: string;
  displayName: string;
  emailDisplay: string;
  avatarUrl: string;
  role: WorkspaceRole;
  status?: string;
  joinedAtMs?: number;
}

export interface UserSearchItem {
  id: string;
  displayName: string;
  emailDisplay: string;
  avatarUrl: string;
  avatarInitial: string;
  memberRole?: WorkspaceRole | '';
}

export interface InviteLinkItem {
  id: string;
  workspaceId: string;
  role: 'member' | 'viewer';
  createdByUserId: string;
  maxUses: number;
  useCount: number;
  expiresAtMs: number | null;
  revoked: boolean;
  createdAtMs: number;
  token?: string;
}

export interface InviteLinkPreview {
  workspaceId: string;
  workspaceName: string;
  inviterName: string;
  role: 'member' | 'viewer';
  expiresAtMs: number | null;
  alreadyMember: boolean;
}

export interface JoinInviteLinkResult {
  workspaceId: string;
  workspaceName: string;
  role: WorkspaceRole;
  alreadyMember: boolean;
}

export interface ListItem {
  id: string;
  workspaceId: string;
  ownerUserId: string;
  name: string;
  kind: ListKind;
  visibility: Visibility;
  colorHex: string;
  iconName: string;
  sortKey: string;
  isSystemAnchor: boolean;
  isArchived: boolean;
}

export interface ChecklistItem {
  id: string;
  taskId: string;
  visibility: Visibility;
  title: string;
  isChecked: boolean;
  estimateMin: number;
  sortKey: string;
  hlcStr: string;
}

export interface PhaseGridBadge {
  linkId: string;
  connectionId: string;
  remoteProjectId: string;
  remoteProjectCode: string;
  remoteProjectName: string;
  remoteTaskId: string;
  remoteBreadcrumb: string;
  remoteStatus: string;
  remoteProgressPct: number;
  remoteIsCritical: boolean;
  syncState: string;
}

export interface TaskItem {
  id: string;
  workspaceId: string;
  listId: string;
  ownerUserId: string;
  assigneeUserId: string | null;
  visibility: Visibility;
  title: string;
  notesMd: string;
  status: TaskStatus;
  priority: TaskPriority;
  progressPct: number;
  driveProgressByChecklist: boolean;
  estimateMin: number;
  minChunkMin: number;
  actualFocusMin: number;
  planDayYmd: number;
  dueAtMs: number | null;
  dueTick: number;
  completedAtMs: number | null;
  blockedReason: string;
  tags: string[];
  sortKey: string;
  hlcStr: string;
  remoteReadonlyState: string;
  checklists?: ChecklistItem[];
  recurrenceExpr?: string;
  workdayPolicy?: string;
  phasegridBadge?: PhaseGridBadge | null;
}

export interface TimeblockItem {
  id: string;
  workspaceId: string;
  ownerUserId: string;
  taskId: string | null;
  blockKind: BlockKind;
  visibility: Visibility;
  title: string;
  dayYmd: number;
  startTick: number;
  endTick: number;
  colorHex: string;
  isLocked: boolean;
  hlcStr: string;
}

// Columnar Workbench Snapshot (D04 §5.1.2 & D07 §5.2.2 v1.1.0)
export interface ColumnarSnapshot {
  schemaVer: number;
  workspaceId: string;
  teamRev: number;
  serverHlc: string;
  baseEpochSec: number;
  dailyCapacityMin: number;
  todayYmd: number;
  strings: string[];
  lists: ListItem[];
  members: WorkspaceMember[];
  pgBadges: PhaseGridBadge[];
  tasks: {
    columns: string[];
    rows: any[][];
  };
  timeblocks: {
    columns: string[];
    rows: any[][];
  };
}

export interface SOPTemplate {
  id: string;
  slug: string;
  title: string;
  category: string;
  roleTag: string;
  summary: string;
  targetScope: Visibility;
  isBuiltin: boolean;
  usageCount: number;
  itemsPreview: {
    title: string;
    estimateMin: number;
    priority: TaskPriority;
    checklists?: string[];
  }[];
}

export interface AIModelInfo {
  id: string;
  ownedBy?: string;
  vision?: boolean;
  thinking?: boolean;
  contextWindow?: number;
}

export interface AIQuotaSnapshot {
  engineMode: 'managed' | 'byok_llm' | 'deterministic_local';
  authenticated: boolean;
  availablePoints: number | null;
  totalAvailablePoints?: number | null;
  pointsBalance?: number | null;
  subscriptionAvailablePoints?: number | null;
  pointsPerCredit: number;
  models: string[];
  modelCatalog?: AIModelInfo[];
  defaultModel: string;
  rechargeUrl: string;
}

export interface AgentChatRequest {
  prompt: string;
  history?: { role: 'user' | 'assistant'; content: string }[];
  images?: string[];
  model?: string;
  modelVision?: boolean;
  contextWindow?: number;
  visibilityScope?: Visibility;
  selectedTaskId?: string;
  currentView?: string;
}

export type AIWorkflowKind = 'chaos_extract' | 'auto_timebox' | 'micro_breakdown' | 'eod_reconcile';

export type AIProposalActionType =
  | 'create_task'
  | 'update_task'
  | 'add_checklists'
  | 'create_timeblock'
  | 'create_list'
  | 'create_sticky_note'
  | 'update_linked_progress';

export interface AIProposalItem {
  itemIndex: number;
  actionType?: AIProposalActionType;
  title: string;
  priority: TaskPriority;
  estimateMin: number;
  status?: TaskStatus;
  progressPct?: number | null;
  blockedReason?: string;
  notesMd?: string;
  planDayYmd?: number;
  tags?: string[];
  dueAtMs?: number | null;
  assigneeUserId?: string | null;
  visibility?: Visibility;
  targetListId?: string | null;
  linkedTaskId?: string | null;
  checklists?: string[];
  dayYmd?: number;
  startTick?: number;
  endTick?: number;
  listKind?: 'personal' | 'team';
  colorHex?: string;
  content?: string;
  defaultChecked?: boolean;
}

export interface AIProposal {
  id: string;
  workspaceId: string;
  kind: AIWorkflowKind | 'mcp_batch_mutation';
  visibilityScope: Visibility;
  status: 'pending' | 'applied' | 'rejected' | 'expired';
  summaryTitle: string;
  modelUsed: string;
  consumedPoints: number;
  proposalPayload: {
    items?: AIProposalItem[];
    standupMarkdown?: string;
    spilloverTasks?: { taskId: string; title: string; unscheduledMin: number; politeNote: string }[];
    timesheetDrafts?: { localTaskId: string; remoteTaskId: string; title: string; workDate: string; minutes: number }[];
  };
  createdAtMs: number;
}

export interface PhaseGridConnection {
  id: string;
  name: string;
  scopeVisibility: Visibility;
  baseUrl: string;
  remoteWorkspaceId: string;
  remoteWorkspaceName: string;
  apiKeyPrefix: string;
  syncMode: 'polling_active' | 'webhook_active' | 'disabled';
  connStatus: 'active' | 'auth_error' | 'disabled';
  linkedTasksCount: number;
  lastSyncAtMs: number | null;
  lastErrorMsg: string;
}

export interface PhaseGridDiscoveredTask {
  remoteProjectId: string;
  remoteProjectCode: string;
  remoteProjectName: string;
  remoteTaskId: string;
  title: string;
  breadcrumb: string;
  status: string;
  progressPct: number;
  isCritical: boolean;
  dueAtMs: number;
  alreadyLinked: boolean;
}

export interface ICalFeed {
  id: string;
  name: string;
  tokenPrefix: string;
  includePrivate: boolean;
  privateMaskMode: 'busy_placeholder' | 'full_title' | 'exclude';
  feedStatus: 'active' | 'revoked';
  createdAtMs: number;
  plainFeedUrl?: string;
}

export interface APIKeyItem {
  id: string;
  workspaceId: string | null;
  name: string;
  keyPrefix: string;
  scopes: string[];
  allowPrivateVault: boolean;
  lastUsedAtMs: number | null;
  createdAtMs: number;
  plainTextKey?: string;
}

export interface AuditLogEntry {
  id: string;
  seqNo: number;
  action: string;
  actorUserId: string | null;
  targetType: string;
  targetId: string;
  clientIp: string;
  detailJson: string;
  entryHash: string;
  createdAtMs: number;
}

export interface FocusLogItem {
  id: string;
  taskId: string | null;
  taskTitle: string;
  mode: 'pomodoro' | 'stopwatch';
  actualMin: number;
  workDayYmd: number;
  startedAtMs: number;
  endedAtMs: number;
  noteText: string;
}

export interface FocusOverview {
  todayYmd: number;
  todayFocusMin: number;
  todaySessions: number;
  weekFocusMin: number;
  totalFocusMin: number;
  logs: FocusLogItem[];
}

export interface HabitItem {
  id: string;
  title: string;
  icon: string;
  colorHex: string;
  freqMask: number;
  goalPerDay: number;
  unitLabel: string;
  logs: Record<number, number>;
  currentStreak: number;
  bestStreak: number;
  totalDays: number;
}

export type StickyNoteStyle =
  | 'classic'
  | 'washi'
  | 'pushpin'
  | 'polaroid'
  | 'kraft'
  | 'glass'
  | 'illustrated';

export type StickyNoteShape =
  | 'square'
  | 'torn'
  | 'ticket'
  | 'cloud'
  | 'heart'
  | 'arch'
  | 'speech';

export type StickyNoteFont = 'hand' | 'sans' | 'serif' | 'mono';

export interface StickyNoteItem {
  id: string;
  workspaceId: string;
  ownerUserId: string;
  visibility: Visibility;
  title: string;
  content: string;
  styleKind: StickyNoteStyle;
  shapeKind: StickyNoteShape;
  colorKey: string;
  bgImageUrl: string;
  fontStyle: StickyNoteFont;
  posX: number;
  posY: number;
  width: number;
  height: number;
  rotation: number;
  zIndex: number;
  pinned: boolean;
  tornAtMs: number | null;
  createdAtMs: number;
  updatedAtMs: number;
}
