package task

import "encoding/json"

// BuiltinSOPTemplate defines one of the 16 zero-jargon localized SOP templates (D02 §4.3 & D07).
type BuiltinSOPTemplate struct {
	ID           string            `json:"id"`
	Slug         string            `json:"slug"`
	Title        string            `json:"title"`
	Category     string            `json:"category"`
	RoleTag      string            `json:"roleTag"`
	Summary      string            `json:"summary"`
	TargetScope  string            `json:"targetScope"` // "private" | "team"
	IsBuiltin    bool              `json:"isBuiltin"`
	UsageCount   int               `json:"usageCount"`
	ItemsPreview []SOPTemplateItem `json:"itemsPreview"`
}

type SOPTemplateItem struct {
	Title       string   `json:"title"`
	EstimateMin int      `json:"estimateMin"`
	Priority    string   `json:"priority"`
	Checklists  []string `json:"checklists,omitempty"`
}

// BuiltinSOPTemplates holds the 16 zero-jargon Chinese enterprise & personal SOP templates (tpl_00000000000000000001..16).
var BuiltinSOPTemplates = []BuiltinSOPTemplate{
	{
		ID: "tpl_00000000000000000001", Slug: "daily-deep-focus", Title: "高效人士每日三件事与番茄专注",
		Category: "个人效能", RoleTag: "个人通用", Summary: "晨间聚焦 3 件高价值行动，搭配 15 分钟时间块与晚间 5 分钟复盘。",
		TargetScope: "private", IsBuiltin: true, UsageCount: 412,
		ItemsPreview: []SOPTemplateItem{
			{Title: "完成今日头号核心产出（90 分钟免打扰）", EstimateMin: 90, Priority: "p0", Checklists: []string{"关闭即时通讯弹窗", "完成初稿或关键决策", "保存成果并同步进展"}},
			{Title: "集中清空邮件与群聊待办", EstimateMin: 30, Priority: "p2", Checklists: []string{"2 分钟内能回的立刻处理", "复杂请求转入行动清单排期"}},
			{Title: "晚间 5 分钟进度复盘与明日占位", EstimateMin: 15, Priority: "p1", Checklists: []string{"核对今日完成项", "顺延未完事项至明日上午"}},
		},
	},
	{
		ID: "tpl_00000000000000000002", Slug: "weekly-gtd-review", Title: "周末 GTD 清空收件箱与下周规划",
		Category: "个人效能", RoleTag: "知识工作者", Summary: "每周五下午系统整理零散灵感、核对阻塞项并锁定下周关键时间块。",
		TargetScope: "private", IsBuiltin: true, UsageCount: 298,
		ItemsPreview: []SOPTemplateItem{
			{Title: "清空个人收件箱与备忘录零散条目", EstimateMin: 30, Priority: "p1", Checklists: []string{"合并重复待办", "清理已过期事项"}},
			{Title: "回顾本周项目交付与关键里程碑", EstimateMin: 45, Priority: "p1", Checklists: []string{"核对跨团队等待反馈项", "整理下周必保交付清单"}},
			{Title: "预排下周 3 个深度工作时间段", EstimateMin: 30, Priority: "p2"},
		},
	},
	{
		ID: "tpl_00000000000000000003", Slug: "exam-study-sprint", Title: "考证备考与系统学习冲刺清单",
		Category: "个人成长", RoleTag: "自学者/职场提升", Summary: "将大纲拆解为每日可执行的阅读、刷题与错题回顾微步骤。",
		TargetScope: "private", IsBuiltin: true, UsageCount: 215,
		ItemsPreview: []SOPTemplateItem{
			{Title: "精读核心章节并整理一页思维笔记", EstimateMin: 60, Priority: "p1", Checklists: []string{"通读重点概念", "提炼 5 个高频考点"}},
			{Title: "完成套题计时演练与错题归因", EstimateMin: 45, Priority: "p0", Checklists: []string{"限时作答", "复盘错误原因并记录卡片"}},
		},
	},
	{
		ID: "tpl_00000000000000000004", Slug: "personal-finance-bill", Title: "月度个人账单核对与报销清单",
		Category: "生活财务", RoleTag: "个人通用", Summary: "月末集中核对差旅票据、订阅扣费与信用卡账单，避免遗漏逾期。",
		TargetScope: "private", IsBuiltin: true, UsageCount: 184,
		ItemsPreview: []SOPTemplateItem{
			{Title: "归集本月电子发票与差旅报销凭证", EstimateMin: 30, Priority: "p1", Checklists: []string{"下载交通与住宿发票", "提交报销审批单"}},
			{Title: "复核自动续费订阅与信用卡账单", EstimateMin: 30, Priority: "p2", Checklists: []string{"关闭闲置会员订阅", "确认还款日余额充足"}},
		},
	},
	{
		ID: "tpl_00000000000000000005", Slug: "sprint-release-check", Title: "研发版本上线前核查与灰度发布",
		Category: "研发交付", RoleTag: "技术团队", Summary: "覆盖配置检查、回归验证、灰度观察与回滚预案的标准化发布清单。",
		TargetScope: "team", IsBuiltin: true, UsageCount: 530,
		ItemsPreview: []SOPTemplateItem{
			{Title: "核对生产环境配置变更与数据库脚本", EstimateMin: 45, Priority: "p0", Checklists: []string{"复核环境变量与密钥有效期", "确认数据变更可安全回滚"}},
			{Title: "执行核心业务冒烟测试与灰度放量", EstimateMin: 60, Priority: "p0", Checklists: []string{"10% 流量观察 15 分钟错误率", "核心交易链路巡检无异常", "全量切换并通知业务方"}},
			{Title: "发布后 24 小时指标复盘归档", EstimateMin: 30, Priority: "p2"},
		},
	},
	{
		ID: "tpl_00000000000000000006", Slug: "incident-triage-sop", Title: "线上故障应急响应与根因复盘",
		Category: "研发运维", RoleTag: "SRE/运维", Summary: "以止血恢复为最高优先级，随后按时间线推进根因定位与改进闭环。",
		TargetScope: "team", IsBuiltin: true, UsageCount: 319,
		ItemsPreview: []SOPTemplateItem{
			{Title: "确认影响面并执行快速降级或回滚止血", EstimateMin: 30, Priority: "p0", Checklists: []string{"同步故障通告至内部群", "执行回滚或限流恢复服务"}},
			{Title: "拉取现场日志与指标定位根本原因", EstimateMin: 60, Priority: "p0"},
			{Title: "输出无指责复盘报告与防再发改进项", EstimateMin: 45, Priority: "p1", Checklists: []string{"补充监控告警阈值", "落地自动化回归用例"}},
		},
	},
	{
		ID: "tpl_00000000000000000007", Slug: "prd-review-kickoff", Title: "新功能需求评审与排期立项准备",
		Category: "产品设计", RoleTag: "产品经理", Summary: "从需求背景、交互原型到研发估时与风险同步的一站式立项前清单。",
		TargetScope: "team", IsBuiltin: true, UsageCount: 406,
		ItemsPreview: []SOPTemplateItem{
			{Title: "完善需求目标、核心指标与边界说明", EstimateMin: 60, Priority: "p1", Checklists: []string{"明确首期交付范围与不做清单", "补齐异常态与空状态文案"}},
			{Title: "组织设计、研发、测试三方评审会", EstimateMin: 60, Priority: "p0", Checklists: []string{"确认关键接口依赖", "记录排期风险与负责人"}},
			{Title: "将评审结论同步至序格项目主排期", EstimateMin: 30, Priority: "p1"},
		},
	},
	{
		ID: "tpl_00000000000000000008", Slug: "design-handoff", Title: "UI 视觉定稿与前端走查交付",
		Category: "产品设计", RoleTag: "设计师", Summary: "确保交互态、切图规范与上线前像素级走查无遗漏。",
		TargetScope: "team", IsBuiltin: true, UsageCount: 192,
		ItemsPreview: []SOPTemplateItem{
			{Title: "核对多分辨率适配与交互状态标注", EstimateMin: 45, Priority: "p1", Checklists: []string{"补充悬停/禁用/加载态", "确认中英文超长文本省略规则"}},
			{Title: "提测环境视觉走查并登记缺陷清单", EstimateMin: 60, Priority: "p1"},
		},
	},
	{
		ID: "tpl_00000000000000000009", Slug: "new-hire-onboarding", Title: "新成员首周入职融入与权限开通",
		Category: "人力行政", RoleTag: "团队主管/HR", Summary: "让新同事第一周清晰知道该办什么手续、对接谁以及完成首个小目标。",
		TargetScope: "team", IsBuiltin: true, UsageCount: 344,
		ItemsPreview: []SOPTemplateItem{
			{Title: "开通企业账号、代码库与协同空间权限", EstimateMin: 30, Priority: "p0", Checklists: []string{"开通办公邮箱与文档权限", "拉入核心项目群与团队分诊池"}},
			{Title: "安排导师 1 对 1 业务全景介绍", EstimateMin: 60, Priority: "p1"},
			{Title: "认领并交付首个新人练手任务", EstimateMin: 90, Priority: "p2"},
		},
	},
	{
		ID: "tpl_00000000000000000010", Slug: "enterprise-sales-poc", Title: "大客户商机推进与方案验证（POC）",
		Category: "商务售前", RoleTag: "客户经理/售前", Summary: "紧盯决策链、验证指标与报价审批节点，缩短大单成交周期。",
		TargetScope: "team", IsBuiltin: true, UsageCount: 277,
		ItemsPreview: []SOPTemplateItem{
			{Title: "确认客户核心痛点与成功验收标准", EstimateMin: 60, Priority: "p0", Checklists: []string{"对齐技术与业务双负责人", "书面确认验证场景清单"}},
			{Title: "搭建定制演示环境并组织现场演练", EstimateMin: 90, Priority: "p0"},
			{Title: "提交正式报价单与法务合同条款评审", EstimateMin: 45, Priority: "p1"},
		},
	},
	{
		ID: "tpl_00000000000000000011", Slug: "marketing-launch", Title: "新品发布全渠道营销上线清单",
		Category: "市场运营", RoleTag: "市场团队", Summary: "协同文案、海报、官网落地页、社媒宣发与线索承接全流程。",
		TargetScope: "team", IsBuiltin: true, UsageCount: 263,
		ItemsPreview: []SOPTemplateItem{
			{Title: "定稿官网落地页文案与核心卖点图", EstimateMin: 90, Priority: "p0", Checklists: []string{"完成多端排版预览", "配置咨询表单与统计埋点"}},
			{Title: "准备公众号、社区与视频号首发素材", EstimateMin: 60, Priority: "p1"},
			{Title: "上线后 48 小时转化复盘与线索跟进", EstimateMin: 45, Priority: "p1"},
		},
	},
	{
		ID: "tpl_00000000000000000012", Slug: "customer-ticket-triage", Title: "客户工单每日分诊与升级闭环",
		Category: "客户成功", RoleTag: "客服/支持团队", Summary: "规范每日客户问题接收、分级分诊、研发协同与满意度回访。",
		TargetScope: "team", IsBuiltin: true, UsageCount: 229,
		ItemsPreview: []SOPTemplateItem{
			{Title: "早间清理团队分诊池高优紧急工单", EstimateMin: 45, Priority: "p0", Checklists: []string{"15 分钟内响应 P0 客户", "补充复现步骤后指派研发"}},
			{Title: "回访已解决工单并沉淀帮助中心文档", EstimateMin: 30, Priority: "p2"},
		},
	},
	{
		ID: "tpl_00000000000000000013", Slug: "monthly-finance-close", Title: "财务月末结账与纳税申报清表",
		Category: "财务法务", RoleTag: "财务团队", Summary: "按法定工作日顺延提醒，确保对账、开票、薪资与申报零差错。",
		TargetScope: "team", IsBuiltin: true, UsageCount: 311,
		ItemsPreview: []SOPTemplateItem{
			{Title: "核对银行流水与应收应付往来账目", EstimateMin: 90, Priority: "p0", Checklists: []string{"核验全部回款单据", "催收超期未开票项目"}},
			{Title: "复核员工考勤薪资表与社保公积金", EstimateMin: 60, Priority: "p0"},
			{Title: "完成月度报表出具与纳税申报", EstimateMin: 60, Priority: "p0"},
		},
	},
	{
		ID: "tpl_00000000000000000014", Slug: "contract-compliance-review", Title: "商业合同法务审核与用印归档",
		Category: "财务法务", RoleTag: "法务/商务", Summary: "标准化合同关键条款审查、修订谈判、用印审批与扫描归档。",
		TargetScope: "team", IsBuiltin: true, UsageCount: 176,
		ItemsPreview: []SOPTemplateItem{
			{Title: "审查交付验收、付款节点与违约责任条款", EstimateMin: 45, Priority: "p1", Checklists: []string{"核对主体资质与盖章名称", "标出需商务谈判修订条款"}},
			{Title: "走完内部用印审批并归档双签扫描件", EstimateMin: 30, Priority: "p2"},
		},
	},
	{
		ID: "tpl_00000000000000000015", Slug: "content-editorial-pipeline", Title: "深度行业文章与专栏内容选题发布",
		Category: "内容创作", RoleTag: "自媒体/内容团队", Summary: "从选题调研、大纲撰写、配图校对到多平台排期发布的创作流水线。",
		TargetScope: "private", IsBuiltin: true, UsageCount: 245,
		ItemsPreview: []SOPTemplateItem{
			{Title: "完成选题资料搜集与核心论点大纲", EstimateMin: 45, Priority: "p1"},
			{Title: "一气呵成完成正文初稿与案例配图", EstimateMin: 90, Priority: "p0", Checklists: []string{"插入真实场景截图", "通读精简冗长段落"}},
			{Title: "三审校对错别字并定时推送", EstimateMin: 30, Priority: "p2"},
		},
	},
	{
		ID: "tpl_00000000000000000016", Slug: "offsite-event-checklist", Title: "线下客户沙龙与团队活动筹备清单",
		Category: "活动会务", RoleTag: "市场/行政", Summary: "统筹场地物料、嘉宾议程、签到彩排与会后照片回访全链路。",
		TargetScope: "team", IsBuiltin: true, UsageCount: 168,
		ItemsPreview: []SOPTemplateItem{
			{Title: "敲定活动场地、设备清单与议程嘉宾", EstimateMin: 60, Priority: "p0", Checklists: []string{"现场测试投影与麦克风", "确认茶歇与签到物料清单"}},
			{Title: "发送参会提醒并完成现场签到彩排", EstimateMin: 45, Priority: "p1"},
			{Title: "会后 24 小时整理精彩回顾与参会感谢信", EstimateMin: 30, Priority: "p2"},
		},
	},
}

func (t BuiltinSOPTemplate) ItemsJSON() string {
	b, _ := json.Marshal(t.ItemsPreview)
	return string(b)
}
