// Bottom-left personal / team space switcher powered by @tokeny/ui SpaceSwitcher (aligned with 绘界 DiagramForge)
import React, { useMemo } from 'react';
import { SpaceSwitcher as UiSpaceSwitcher, type WorkspaceSpaceItem } from '@tokeny/ui';
import type { WorkspaceSummary } from '../types';

const ROLE_LABEL: Record<string, string> = {
  owner: '所有者',
  admin: '管理员',
  member: '成员',
  viewer: '只读成员',
};

interface Props {
  workspaces: WorkspaceSummary[];
  active: WorkspaceSummary;
  memberCount: number;
  compact?: boolean;
  embedded?: boolean;
  onSelect: (id: string) => void;
  onCreateTeam: () => void;
}

export const SpaceSwitcher: React.FC<Props> = ({
  workspaces,
  active,
  memberCount,
  compact = false,
  embedded = false,
  onSelect,
  onCreateTeam,
}) => {
  const spaces = useMemo<WorkspaceSpaceItem[]>(
    () =>
      workspaces.map((w) => {
        const isPersonal = w.kind === 'personal';
        const count =
          w.id === active.id && memberCount > 0 ? memberCount : w.memberCount && w.memberCount > 0 ? w.memberCount : undefined;
        return {
          id: w.id,
          name: w.name,
          kind: isPersonal ? 'personal' : 'team',
          roleLabel: !isPersonal ? ROLE_LABEL[w.role] || '成员' : undefined,
          memberCount: !isPersonal ? count : undefined,
        };
      }),
    [workspaces, active.id, memberCount],
  );

  return (
    <div
      data-testid="space-switcher"
      className={
        compact
          ? embedded
            ? 'flex w-full justify-center'
            : 'flex w-full justify-center border-t border-line bg-surface px-1.5 py-2'
          : embedded
            ? 'bg-surface p-2.5'
            : 'border-t border-line bg-surface p-2.5'
      }
    >
      <UiSpaceSwitcher
        spaces={spaces}
        activeId={active.id}
        compact={compact}
        onSelect={onSelect}
        onCreateTeam={onCreateTeam}
      />
    </div>
  );
};
