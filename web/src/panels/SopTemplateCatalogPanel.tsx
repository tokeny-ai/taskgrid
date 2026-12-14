import React, { useEffect, useMemo, useState } from 'react';
import { Badge, Button, CheckableTag } from '@tokeny/ui';
import { CheckCircle2, Layers, Lock, Plus, Users } from 'lucide-react';
import { api, ApiError } from '../api';
import type { SOPTemplate, Visibility } from '../types';

interface Props {
  workspaceId: string;
  spaceKind?: 'personal' | 'team';
  onInstantiated?: (listId: string, createdCount: number) => void;
  onToast?: (msg: string, tone?: 'info' | 'success' | 'error') => void;
}

export const SopTemplateCatalogPanel: React.FC<Props> = ({ workspaceId, spaceKind = 'personal', onInstantiated, onToast }) => {
  const [templates, setTemplates] = useState<SOPTemplate[]>([]);
  const [loading, setLoading] = useState(true);
  const [activeCategory, setActiveCategory] = useState('全部');
  const [busyId, setBusyId] = useState<string | null>(null);

  useEffect(() => {
    let alive = true;
    setLoading(true);
    api
      .listTemplates(workspaceId)
      .then((res) => {
        if (alive) setTemplates(res.templates || []);
      })
      .catch(() => {
        if (alive) setTemplates([]);
      })
      .finally(() => {
        if (alive) setLoading(false);
      });
    return () => {
      alive = false;
    };
  }, [workspaceId]);

  const categories = useMemo(() => {
    const set = new Set<string>(['全部']);
    templates.forEach((t) => set.add(t.category));
    return Array.from(set);
  }, [templates]);

  const targetVis: Visibility = spaceKind === 'team' ? 'team' : 'private';

  const filtered = useMemo(() => {
    const base = activeCategory === '全部' ? templates : templates.filter((t) => t.category === activeCategory);
    return [...base].sort((a, b) => Number(b.targetScope === targetVis) - Number(a.targetScope === targetVis));
  }, [templates, activeCategory, targetVis]);

  const handleUseTemplate = async (tpl: SOPTemplate) => {
    setBusyId(tpl.id);
    try {
      const todayYmd = Number(new Date().toISOString().slice(0, 10).replace(/-/g, ''));
      const res = await api.instantiateTemplate(workspaceId, tpl.id, {
        visibility: targetVis,
        listName: tpl.title,
        planDayYmd: spaceKind === 'team' ? 0 : todayYmd,
      });
      onToast?.(`已从模板「${tpl.title}」创建 ${res.createdCount} 项行动任务`, 'success');
      onInstantiated?.(res.list.id, res.createdCount);
    } catch (e) {
      onToast?.(e instanceof ApiError ? e.message : '模板套用失败', 'error');
    } finally {
      setBusyId(null);
    }
  };

  return (
    <div className="flex flex-col gap-3.5">
      <div>
        <h3 className="m-0 text-[15px] font-bold text-fg">高频场景与标准化行动模板库</h3>
        <p className="mt-1 text-[12.5px] text-fg-muted">
          内置 16 套跨行业实战清单，一键生成带微步骤与工时估算的个人或团队行动清单。
        </p>
      </div>

      <div className="flex flex-wrap items-center gap-1.5">
        {categories.map((cat) => (
          <CheckableTag
            key={cat}
            size="md"
            checked={activeCategory === cat}
            onChange={() => setActiveCategory(cat)}
          >
            {cat}
          </CheckableTag>
        ))}
      </div>

      {loading ? (
        <div className="p-6 text-center text-[13px] text-fg-muted">正在加载模板库...</div>
      ) : (
        <div className="grid grid-cols-[repeat(auto-fill,minmax(250px,1fr))] gap-3">
          {filtered.map((tpl) => (
            <div
              key={tpl.id}
              className="flex flex-col justify-between gap-2.5 rounded-xl border border-line bg-surface p-3.5 transition-colors hover:border-brand/40"
            >
              <div>
                <div className="flex items-center justify-between gap-1.5">
                  <Badge size="sm" tone="brand">
                    {tpl.category}
                  </Badge>
                  <span className="inline-flex items-center gap-1 text-[11px] text-fg-muted">
                    {tpl.targetScope === 'team' ? <Users size={11} /> : <Lock size={11} />}
                    {tpl.roleTag}
                  </span>
                </div>
                <div className="mt-2 text-[13.5px] font-bold text-fg">{tpl.title}</div>
                <div className="mt-1 text-xs leading-relaxed text-fg-muted">{tpl.summary}</div>
                <div className="mt-2 flex flex-col gap-1">
                  {(tpl.itemsPreview || []).slice(0, 3).map((it, idx) => (
                    <div
                      key={idx}
                      className="flex items-center gap-1.5 truncate text-[11.5px] text-fg-secondary"
                    >
                      <CheckCircle2 size={11} className="shrink-0 text-brand" />
                      <span className="truncate">{it.title}</span>
                    </div>
                  ))}
                </div>
              </div>

              <div className="flex items-center justify-between border-t border-line pt-2.5">
                <span className="inline-flex items-center gap-1 text-[11px] text-fg-dim">
                  <Layers size={11} />
                  共 {(tpl.itemsPreview || []).length} 项任务
                </span>
                <Button
                  variant="soft"
                  size="sm"
                  loading={busyId === tpl.id}
                  leadingIcon={<Plus size={12} />}
                  onClick={() => handleUseTemplate(tpl)}
                >
                  一键套用
                </Button>
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
};
