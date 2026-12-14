import React, { useMemo, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { Badge, Button, Card, IconButton, Input, type ThemeMode } from '@tokeny/ui';
import {
  ArrowRight,
  CalendarClock,
  CheckCircle2,
  Columns3,
  Layers,
  Link2,
  Lock,
  Moon,
  Sparkles,
  Sun,
  Users,
} from 'lucide-react';
import { MATRIX_APPS, TokenyAppSwitcher, TokenyLogoMark } from '../components/TokenyShell';
import { parseQuickInputPreview } from '../interaction/quickLexer';
import type { BootstrapResponse } from '../types';

const HERO_PRESETS = [
  '明天下午3点 完成支付网关灰度切流验证 ~90m !p0 #核心交付 @林致远',
  '周五16:00 评审新版官网落地页文案 ~45m !p1 #增长',
  '每个法定工作日 早上9点15 梳理今日三件要事 ~15m #晨间聚焦',
];

const LANDING_TEMPLATES = [
  { slug: 'daily-deep-focus', title: '高效人士每日三件事与番茄专注', cat: '个人效能', desc: '晨间聚焦 3 件高价值行动，搭配 15 分钟时间块与晚间复盘', scope: '个人私密' },
  { slug: 'sprint-release-check', title: '研发版本上线前核查与灰度发布', cat: '研发交付', desc: '覆盖配置检查、回归验证、灰度观察与回滚预案的标准化发布清单', scope: '团队共享' },
  { slug: 'prd-review-kickoff', title: '新功能需求评审与排期立项准备', cat: '产品设计', desc: '从需求背景、交互原型到研发估时与序格主排期同步', scope: '团队共享' },
  { slug: 'customer-ticket-triage', title: '客户工单每日分诊与升级闭环', cat: '客户服务', desc: '早间清理团队分诊池高优紧急工单并回访沉淀文档', scope: '团队共享' },
  { slug: 'weekly-gtd-review', title: '周末 GTD 清空收件箱与下周规划', cat: '个人效能', desc: '每周系统整理零散灵感、核对阻塞项并锁定下周关键时间块', scope: '个人私密' },
  { slug: 'marketing-launch', title: '新品发布全渠道营销上线清单', cat: '市场运营', desc: '落地页、社区首发素材与上线后转化复盘一站对齐', scope: '团队共享' },
];

export const LandingPage: React.FC<{
  boot: BootstrapResponse | null;
  theme?: ThemeMode;
  onToggleTheme?: () => void;
}> = ({ boot, theme = 'light', onToggleTheme }) => {
  const navigate = useNavigate();
  const [quickDemo, setQuickDemo] = useState(HERO_PRESETS[0]);
  const parsed = useMemo(() => parseQuickInputPreview(quickDemo), [quickDemo]);

  const enterPath = '/app';
  const isCloudOrSso = Boolean(boot?.ssoEnabled || boot?.mode === 'cloud');
  const showOpenSourceBadge = Boolean(boot && boot.mode !== 'cloud');

  return (
    <div className="flex min-h-screen flex-col bg-canvas text-fg">
      {/* Pixel-Locked 64px Header powered by @tokeny/ui */}
      <header className="tk-lp-header">
        <div className="tk-lp-header-inner">
          <div className="flex items-center gap-2.5">
            {isCloudOrSso && (
              <>
                <TokenyAppSwitcher align="start" />
                <span className="h-4 w-px bg-line" aria-hidden="true" />
              </>
            )}
            <Link to="/" className="inline-flex items-center gap-2.5 no-underline">
              <TokenyLogoMark size={28} />
              <span className="text-[15.5px] font-bold tracking-tight text-fg">事格 TaskGrid</span>
              {isCloudOrSso && (
                <Badge size="sm" tone="brand">
                  Tokeny 云服务
                </Badge>
              )}
            </Link>
          </div>

          <nav className="tk-lp-nav" aria-label="主导航">
            <a href="#features">核心能力</a>
            <a href="#templates">行业模板</a>
            {isCloudOrSso && <a href="#ecosystem">生态服务</a>}
          </nav>

          <div className="tk-lp-actions">
            {onToggleTheme && (
              <IconButton
                size="sm"
                label={theme === 'dark' ? '切换浅色主题' : '切换深色主题'}
                onClick={onToggleTheme}
              >
                {theme === 'dark' ? <Sun size={16} className="text-amber-400" /> : <Moon size={16} />}
              </IconButton>
            )}
            {isCloudOrSso && (
              <Button
                variant="secondary"
                size="sm"
                onClick={() =>
                  window.open(boot?.rechargeUrl || 'https://tokeny-ai.com/membership', '_blank', 'noopener,noreferrer')
                }
              >
                了解积分权益
              </Button>
            )}
            <Button
              variant="primary"
              size="sm"
              trailingIcon={<ArrowRight size={14} />}
              onClick={() => navigate(enterPath)}
            >
              {boot?.authenticated ? '打开事格' : '免费使用'}
            </Button>
          </div>
        </div>
      </header>

      {/* Hero Section */}
      <section className="tk-brand-glow bg-surface px-6 py-14">
        <div className="mx-auto grid max-w-[1180px] items-center gap-11 lg:grid-cols-[1.05fr_0.95fr]">
          <div>
            <Badge size="md" tone="brand" icon={<Sparkles size={13} />} className="mb-4">
              个人待办 × 团队计划，一个应用全搞定
            </Badge>

            <h1 className="mb-4 text-4xl font-extrabold leading-[1.2] tracking-tight text-fg">
              简单好用的任务清单，
              <br />
              个人和团队都在这里
            </h1>
            <p className="mb-7 max-w-[540px] text-[15.5px] leading-relaxed text-fg-secondary">
              事格 TaskGrid 融合今天/最近7天/收集箱智能清单、#标签、农历月/周/日时间块日历、四象限、番茄专注与习惯打卡；切换至团队空间即可开启团队看板，并与「序格 PhaseGrid」项目任务双向同步。
            </p>

            <div className="flex flex-wrap items-center gap-3">
              <Button
                variant="primary"
                size="lg"
                trailingIcon={<ArrowRight size={15} />}
                onClick={() => navigate('/app')}
              >
                开始管理我的任务
              </Button>
              <Button
                variant="secondary"
                size="lg"
                onClick={() => document.getElementById('templates')?.scrollIntoView({ behavior: 'smooth' })}
              >
                从模板开始
              </Button>
            </div>

            <div className="mt-6 flex flex-wrap gap-5 text-[12.5px] text-fg-muted">
              <span className="inline-flex items-center gap-1.5">
                <CheckCircle2 size={14} className="text-brand" />
                个人清单永久免费
              </span>
              <span className="inline-flex items-center gap-1.5">
                <Lock size={14} className="text-brand" />
                个人任务团队不可见
              </span>
              <span className="inline-flex items-center gap-1.5">
                <Link2 size={14} className="text-brand" />
                序格项目任务双向同步
              </span>
            </div>
          </div>

          {/* Interactive Live Preview Card (Flat Precision Studio) */}
          <Card variant="elevated" className="overflow-hidden">
            <div className="flex items-center justify-between border-b border-line bg-subtle px-4 py-3">
              <span className="text-[12.5px] font-bold text-fg">试一试 · 一句话添加任务</span>
              <span className="text-[11px] text-fg-muted">自动识别日期、时长、优先级与标签</span>
            </div>

            <div className="flex flex-col gap-3 p-4">
              <Input
                size="md"
                clearable
                wrapperClassName="w-full"
                value={quickDemo}
                onChange={(e) => setQuickDemo(e.target.value)}
                onClear={() => setQuickDemo('')}
                aria-label="试玩自然语言任务快录"
              />

              <div className="flex flex-wrap gap-1.5">
                {HERO_PRESETS.map((p, idx) => (
                  <button
                    key={idx}
                    type="button"
                    onClick={() => setQuickDemo(p)}
                    className={`tg-preset-chip h-[26px] text-[11.5px]${quickDemo === p ? ' active' : ''}`}
                  >
                    示例 {idx + 1}
                  </button>
                ))}
              </div>

              <div className="flex flex-col gap-2 rounded-xl border border-line bg-subtle p-3">
                <div className="text-[13.5px] font-bold text-fg">{parsed.cleanTitle || '输入任务标题...'}</div>
                <div className="flex flex-wrap gap-1.5">
                  {parsed.dateTimeLabel && <span className="tk-cap tk-cap-dt">{parsed.dateTimeLabel}</span>}
                  {parsed.recurrenceHint && <span className="tk-cap tk-cap-rec">{parsed.recurrenceHint}</span>}
                  {parsed.estimateMin && <span className="tk-cap tk-cap-dur">预估 {parsed.estimateMin} 分钟</span>}
                  {parsed.priority && <span className="tk-cap tk-cap-prio">{parsed.priority.toUpperCase()}</span>}
                  {parsed.assigneeHint && <span className="tk-cap tk-cap-user">@{parsed.assigneeHint}</span>}
                  {parsed.tags.map((tg) => (
                    <span key={tg} className="tk-cap tk-cap-tag">
                      #{tg}
                    </span>
                  ))}
                </div>
              </div>

              <div className="flex flex-col gap-1.5">
                <div className="text-[11.5px] font-semibold text-fg-muted">今天 · 待办预览</div>
                {[
                  { time: '今天 18:00', title: '完成支付网关灰度切流与回滚验证', tag: '产品研发冲刺', cls: 'text-brand-text' },
                  { time: '步骤 2/4', title: '评审新版本官网落地页文案', tag: '市场增长', cls: 'text-amber-600 dark:text-amber-400' },
                  { time: '周五', title: '整理本周复盘笔记', tag: '个人事务', cls: 'text-emerald-600 dark:text-emerald-400' },
                ].map((slot) => (
                  <div
                    key={slot.time}
                    className="flex items-center justify-between rounded-lg border border-line bg-surface px-2.5 py-2 text-xs"
                  >
                    <div className="flex min-w-0 items-center gap-2.5">
                      <span className="h-4 w-4 shrink-0 rounded-full border-[1.5px] border-line-strong" />
                      <span className="flex min-w-0 flex-col">
                        <span className="truncate font-semibold text-fg">{slot.title}</span>
                        <span className={`text-[11px] ${slot.cls}`}>{slot.time}</span>
                      </span>
                    </div>
                    <span className="ml-2 shrink-0 text-[11px] text-fg-muted">{slot.tag}</span>
                  </div>
                ))}
              </div>
            </div>
          </Card>
        </div>
      </section>

      {/* #features */}
      <section id="features" className="border-t border-line bg-surface px-6 py-14">
        <div className="mx-auto max-w-[1180px]">
          <div className="mb-9 text-center">
            <h2 className="mb-2 text-[26px] font-extrabold text-fg">熟悉的用法，更懂团队协作</h2>
            <p className="text-sm text-fg-muted">打开就会用，没有多余的概念和步骤</p>
          </div>
          <div className="grid gap-4 md:grid-cols-3">
            {[
              {
                icon: <Sun size={18} className="text-brand" />,
                title: '今天 / 最近 7 天 / 收集箱与标签',
                desc: '自动汇总今日与已过期任务防漏事，配合收集箱与 #标签 跨清单快速检索。',
              },
              {
                icon: <Columns3 size={18} className="text-brand" />,
                title: '团队计划看板',
                desc: '按进度、优先级或负责人分组，拖动卡片即可推进和指派，成员修改实时同步。',
              },
              {
                icon: <Link2 size={18} className="text-brand" />,
                title: '序格 PhaseGrid 原生双向联通',
                desc: '认领序格项目的关键路径任务并自动同步进度与状态，专注番茄时长一键推送为序格工时草稿。',
              },
              {
                icon: <Lock size={18} className="text-brand" />,
                title: '个人与团队天然隔离',
                desc: '个人列表只有自己可见，绝不混入团队视图和周报；需要协作时一键共享到团队计划。',
              },
              {
                icon: <Sparkles size={18} className="text-brand" />,
                title: '随叫随到的 AI 助手',
                desc: '粘贴群聊纪要或白板截图，一键整理成任务；大任务自动拆成小步骤，每一项都由你确认后才生效。',
              },
              {
                icon: <CalendarClock size={18} className="text-brand" />,
                title: '农历日历 · 四象限 · 番茄与打卡',
                desc: '月/周/日时间轴合一排期，四象限拖拽定优先级，内置番茄钟、习惯打卡与一键周报摘要。',
              },
            ].map((f) => (
              <div
                key={f.title}
                className="flex flex-col gap-2.5 rounded-2xl border border-line bg-subtle p-5"
              >
                <div className="flex h-9 w-9 items-center justify-center rounded-xl bg-brand-soft">
                  {f.icon}
                </div>
                <div className="text-[15px] font-bold text-fg">{f.title}</div>
                <div className="text-[13px] leading-relaxed text-fg-secondary">{f.desc}</div>
              </div>
            ))}
          </div>
        </div>
      </section>

      {/* #templates */}
      <section id="templates" className="border-t border-line bg-canvas px-6 py-14">
        <div className="mx-auto max-w-[1180px]">
          <div className="mb-6 flex flex-wrap items-end justify-between gap-3">
            <div>
              <h2 className="mb-1.5 text-2xl font-extrabold text-fg">开箱即用的场景模板库</h2>
              <p className="text-[13.5px] text-fg-muted">内置 16 套常用清单，点击即可生成列表和任务</p>
            </div>
            <Button variant="secondary" size="sm" leadingIcon={<Layers size={14} />} onClick={() => navigate('/app')}>
              查看全部 16 套模板
            </Button>
          </div>
          <div className="grid gap-3.5 md:grid-cols-3">
            {LANDING_TEMPLATES.map((tpl) => (
              <Card
                key={tpl.slug}
                interactive
                onClick={() => navigate(`/app?tpl=${encodeURIComponent(tpl.slug)}`)}
                className="flex flex-col justify-between gap-2.5 p-4"
              >
                <div>
                  <div className="flex items-center justify-between">
                    <Badge size="sm" tone="brand">
                      {tpl.cat}
                    </Badge>
                    <span className="inline-flex items-center gap-1 text-[11.5px] text-fg-muted">
                      {tpl.scope === '团队共享' ? <Users size={11} /> : <Lock size={11} />}
                      {tpl.scope}
                    </span>
                  </div>
                  <div className="mt-2.5 text-[14.5px] font-bold text-fg">{tpl.title}</div>
                  <div className="mt-1 text-[12.5px] leading-relaxed text-fg-muted">{tpl.desc}</div>
                </div>
                <div className="inline-flex items-center gap-1 text-xs font-semibold text-brand-text">
                  <span>使用此模板</span>
                  <ArrowRight size={12} />
                </div>
              </Card>
            ))}
          </div>
        </div>
      </section>

      {/* #ecosystem (SaaS Cloud only) */}
      {isCloudOrSso && (
        <section id="ecosystem" className="border-t border-line bg-surface px-6 py-14">
          <div className="mx-auto max-w-[1180px]">
            <div className="mb-7 text-center">
              <h2 className="mb-1.5 text-2xl font-extrabold text-fg">Tokeny 云服务矩阵协同</h2>
              <p className="text-[13.5px] text-fg-muted">
                一个账号畅享多款轻量专业工具，事格 TaskGrid 专注个人与团队日常行动，与序格 PhaseGrid 宏观排期相辅相成
              </p>
            </div>
            <div className="grid gap-3.5 md:grid-cols-3">
              {MATRIX_APPS.map((app) => (
                <a
                  key={app.id}
                  href={app.current ? '/app' : app.href}
                  target={app.current ? undefined : '_blank'}
                  rel={app.current ? undefined : 'noopener noreferrer'}
                  className={`flex flex-col gap-1.5 rounded-xl border p-4 no-underline transition hover:border-brand/50 ${
                    app.current
                      ? 'border-brand-border bg-brand-soft/60 dark:bg-brand/15'
                      : 'border-line bg-subtle hover:bg-muted/60'
                  }`}
                >
                  <div className="flex items-center justify-between">
                    <span className="text-sm font-bold text-fg">{app.displayName}</span>
                    {app.current && (
                      <Badge size="sm" tone="brand" variant="solid">
                        当前产品
                      </Badge>
                    )}
                  </div>
                  <span className="text-[12.5px] text-fg-muted">{app.desc}</span>
                </a>
              ))}
            </div>
          </div>
        </section>
      )}

      {/* Pixel-Locked Dark 4-Column Footer (#090d16) */}
      <footer className="tk-lp-footer">
        <div className="tk-lp-footer-grid">
          <div className="tk-lp-footer-col">
            <div className="mb-2.5 flex items-center gap-2">
              <TokenyLogoMark size={24} />
              <span className="text-[15px] font-bold text-white">事格 TaskGrid</span>
            </div>
            <p className="m-0 text-[12.5px] leading-relaxed text-slate-400">
              简单好用的个人与团队任务管理，与序格 PhaseGrid 原生互联。
            </p>
            {showOpenSourceBadge && (
              <div className="mt-2.5 text-[11.5px] text-slate-400">
                开源协议：Apache-2.0（附加商业托管限制条款）
              </div>
            )}
          </div>

          <div className="tk-lp-footer-col">
            <h4>产品能力</h4>
            <ul>
              <li><a href="#features">智能清单与 #标签体系</a></li>
              <li><a href="#features">团队计划看板</a></li>
              <li><a href="#features">序格双向同步与工时</a></li>
              <li><a href="#templates">16 套行业场景模板</a></li>
            </ul>
          </div>

          {isCloudOrSso ? (
            <div className="tk-lp-footer-col">
              <h4>Tokeny 云服务</h4>
              <ul>
                <li><a href="https://phasegrid.tokeny-ai.com" target="_blank" rel="noopener noreferrer">序格 PhaseGrid · 项目排期</a></li>
                <li><a href="https://inkgrid.tokeny-ai.com" target="_blank" rel="noopener noreferrer">墨格 InkGrid · 智能报表</a></li>
                <li><a href="https://lumagrid.tokeny-ai.com" target="_blank" rel="noopener noreferrer">光格 LumaGrid · 影像修图</a></li>
                <li><a href="https://diagram.tokeny-ai.com" target="_blank" rel="noopener noreferrer">绘界 DiagramForge · 协作白板</a></li>
              </ul>
            </div>
          ) : (
            <div className="tk-lp-footer-col">
              <h4>部署与开放能力</h4>
              <ul>
                <li><a href="#features">单二进制零依赖自托管</a></li>
                <li><a href="#features">SQLite / MySQL 8.0 双引擎</a></li>
                <li><a href="#features">只读 .ics 日历订阅与 PDF 导出</a></li>
                <li><a href="#features">MCP 协议与 BYOK 自定义模型</a></li>
              </ul>
            </div>
          )}

          <div className="tk-lp-footer-col">
            <h4>快速入口</h4>
            <ul>
              {isCloudOrSso && (
                <li><a href={boot?.rechargeUrl || 'https://tokeny-ai.com/membership'} target="_blank" rel="noopener noreferrer">Tokeny 会员与积分中心</a></li>
              )}
              <li><Link to="/app">打开事格</Link></li>
              <li><Link to="/app?view=today">今日待办</Link></li>
            </ul>
          </div>
        </div>
        <div className="tk-lp-footer-bottom">
          <span>© {new Date().getFullYear()} {isCloudOrSso ? 'Tokeny Cloud · ' : ''}事格 TaskGrid</span>
          <span>个人清单 · 团队计划 · 序格互联</span>
        </div>
      </footer>
    </div>
  );
};
