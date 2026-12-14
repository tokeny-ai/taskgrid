import type { Tone } from '@tokeny/ui';
import type { WorkspaceRole } from '../../types';

export const WORKSPACE_ROLE_LABEL: Record<WorkspaceRole, string> = {
  owner: '所有者',
  admin: '管理员',
  member: '协同成员',
  viewer: '只读访客',
};

export function roleLabel(role: string | undefined): string {
  const key = (role || '').toLowerCase() as WorkspaceRole;
  return WORKSPACE_ROLE_LABEL[key] ?? '协同成员';
}

export function roleTone(role: string | undefined): Tone {
  switch ((role || '').toLowerCase()) {
    case 'owner':
      return 'brand';
    case 'admin':
      return 'info';
    case 'viewer':
      return 'warning';
    default:
      return 'neutral';
  }
}

export function getAssignableRoleOptions(callerRole: WorkspaceRole): { value: WorkspaceRole; label: string }[] {
  const base: { value: WorkspaceRole; label: string }[] = [
    { value: 'admin', label: '管理员' },
    { value: 'member', label: '协同成员' },
    { value: 'viewer', label: '只读访客' },
  ];
  if (callerRole === 'owner') {
    return [{ value: 'owner', label: '所有者' }, ...base];
  }
  return base;
}

export const INVITE_ROLE_OPTIONS: { value: 'member' | 'viewer'; label: string }[] = [
  { value: 'member', label: '协同成员' },
  { value: 'viewer', label: '只读访客' },
];

export const INVITE_EXPIRY_OPTIONS = [
  { value: '24', label: '1 天' },
  { value: '168', label: '7 天' },
  { value: '720', label: '30 天' },
  { value: '0', label: '永不过期' },
] as const;

export const INVITE_MAX_USES_OPTIONS = [
  { value: '0', label: '不限次数' },
  { value: '1', label: '1 次' },
  { value: '10', label: '10 次' },
  { value: '50', label: '50 次' },
] as const;

export function buildJoinUrl(origin: string, token: string): string {
  return `${origin.replace(/\/+$/, '')}/join/${encodeURIComponent(token)}`;
}

export function formatInviteExpiry(expiresAtMs: number | null | undefined, now = Date.now()): string {
  if (!expiresAtMs) return '永久有效';
  if (expiresAtMs <= now) return '已过期';
  const hours = Math.ceil((expiresAtMs - now) / 3_600_000);
  return hours >= 24 ? `${Math.ceil(hours / 24)} 天后过期` : `${hours} 小时后过期`;
}

export function formatDateTime(ms: number | undefined | null): string {
  if (!ms) return '—';
  const d = new Date(ms);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}
