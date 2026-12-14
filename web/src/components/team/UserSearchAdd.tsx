import React, { useEffect, useState } from 'react';
import { Avatar, Badge, Button, Input, Select } from '@tokeny/ui';
import { Check, Loader2, Search, UserPlus } from 'lucide-react';
import { api, formatDisplayEmail } from '../../api';
import type { UserSearchItem, WorkspaceRole } from '../../types';

const SEARCH_DEBOUNCE_MS = 250;

export interface UserSearchAddProps {
  workspaceId: string;
  roleOptions: ReadonlyArray<{ value: WorkspaceRole; label: string }>;
  defaultRole?: WorkspaceRole;
  membershipLabel: (user: UserSearchItem) => string | null;
  onAdd: (user: UserSearchItem, role: WorkspaceRole) => Promise<void>;
  placeholder?: string;
  testId?: string;
}

export const UserSearchAdd: React.FC<UserSearchAddProps> = ({
  workspaceId,
  roleOptions,
  defaultRole = 'member',
  membershipLabel,
  onAdd,
  placeholder = '搜索姓名或邮箱，直接添加同组织成员',
  testId = 'admin-member-search',
}) => {
  const [query, setQuery] = useState('');
  const [role, setRole] = useState<WorkspaceRole>(defaultRole);
  const [results, setResults] = useState<UserSearchItem[]>([]);
  const [searching, setSearching] = useState(false);
  const [searchError, setSearchError] = useState('');
  const [addingId, setAddingId] = useState<string | null>(null);
  const [addedIds, setAddedIds] = useState<string[]>([]);

  useEffect(() => {
    setAddedIds([]);
    setQuery('');
    setResults([]);
    setSearchError('');
  }, [workspaceId]);

  const q = query.trim();
  useEffect(() => {
    if (!q) {
      setResults([]);
      setSearching(false);
      setSearchError('');
      return;
    }
    const ctrl = new AbortController();
    setSearching(true);
    const timer = window.setTimeout(() => {
      api
        .searchUsers(q, { workspaceId, signal: ctrl.signal })
        .then((list) => {
          setResults(list);
          setSearchError('');
        })
        .catch((err: unknown) => {
          if (ctrl.signal.aborted) return;
          setResults([]);
          setSearchError(err instanceof Error ? err.message : '搜索失败，请稍后重试');
        })
        .finally(() => {
          if (!ctrl.signal.aborted) setSearching(false);
        });
    }, SEARCH_DEBOUNCE_MS);
    return () => {
      window.clearTimeout(timer);
      ctrl.abort();
    };
  }, [q, workspaceId]);

  const handleAdd = async (u: UserSearchItem) => {
    if (addingId) return;
    setAddingId(u.id);
    try {
      await onAdd(u, role);
      setAddedIds((prev) => (prev.includes(u.id) ? prev : [...prev, u.id]));
    } catch {
      // caller reports toast
    } finally {
      setAddingId(null);
    }
  };

  return (
    <div data-testid={testId} className="space-y-2">
      <div className="flex flex-wrap items-center gap-2">
        <Input
          size="sm"
          clearable
          wrapperClassName="min-w-[200px] flex-1"
          leadingIcon={<Search className="h-3.5 w-3.5" />}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          onClear={() => setQuery('')}
          placeholder={placeholder}
          aria-label="搜索成员"
          data-testid="admin-member-search-input"
        />
        <Select
          aria-label="授予角色"
          data-testid="admin-member-search-role"
          size="sm"
          align="end"
          minMenuWidth={128}
          wrapperClassName="w-[124px] shrink-0"
          value={role}
          options={roleOptions.map((o) => ({ value: o.value, label: o.label }))}
          onValueChange={(next) => {
            if (next) setRole(next as WorkspaceRole);
          }}
        />
      </div>

      {q && (
        <div
          data-testid="admin-member-search-results"
          className="tk-scrollbar max-h-56 overflow-y-auto rounded-xl border border-line bg-surface"
        >
          {searching && results.length === 0 ? (
            <div className="flex items-center justify-center gap-2 py-4 text-[11.5px] text-fg-muted">
              <Loader2 className="h-3.5 w-3.5 animate-spin text-brand" />
              正在搜索...
            </div>
          ) : searchError ? (
            <div className="py-4 text-center text-[11.5px] text-rose-500">{searchError}</div>
          ) : results.length === 0 ? (
            <div className="py-4 text-center text-[11.5px] text-fg-muted">未找到匹配的组织成员</div>
          ) : (
            <ul className="m-0 list-none divide-y divide-line p-0">
              {results.map((u) => {
                const existing = addedIds.includes(u.id) ? '已添加' : membershipLabel(u);
                const emailText = formatDisplayEmail(u.emailDisplay);
                return (
                  <li key={u.id} className="flex items-center gap-2.5 px-3 py-2 transition-colors hover:bg-subtle/60">
                    <Avatar
                      name={u.displayName || emailText || u.avatarInitial}
                      src={u.avatarUrl || undefined}
                      size="sm"
                    />
                    <div className="min-w-0 flex-1">
                      <div className="truncate text-xs font-semibold text-fg">
                        {u.displayName || emailText}
                      </div>
                      {emailText && (
                        <div className="truncate text-[11px] text-fg-muted">{emailText}</div>
                      )}
                    </div>
                    {existing ? (
                      <Badge size="sm" tone="neutral" icon={<Check className="h-3 w-3" />}>
                        {existing}
                      </Badge>
                    ) : (
                      <Button
                        variant="primary"
                        size="sm"
                        data-testid={`admin-member-add-${u.id}`}
                        loading={addingId === u.id}
                        disabled={addingId !== null}
                        leadingIcon={<UserPlus className="h-3 w-3" />}
                        onClick={() => void handleAdd(u)}
                      >
                        添加
                      </Button>
                    )}
                  </li>
                );
              })}
            </ul>
          )}
        </div>
      )}
    </div>
  );
};
