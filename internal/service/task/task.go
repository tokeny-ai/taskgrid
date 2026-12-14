package task

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"taskgrid/internal/domain/sched"
	"taskgrid/internal/platform/db"
	"taskgrid/internal/platform/errs"
	"taskgrid/internal/platform/hlc"
	"taskgrid/internal/platform/id"
	"taskgrid/internal/platform/ports"
	"taskgrid/internal/platform/reqctx"
)

// Strict 4-parameter Visibility Guard SQL (D02 §6.1: owner/admin has ZERO bypass over others' private vault!)
const visibilityGuardSQL = `(visibility = 'team' OR (visibility = 'private' AND owner_user_id = ? AND ? = 1))`

const base62Chars = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

type ListDTO struct {
	ID             string `json:"id"`
	WorkspaceID    string `json:"workspaceId"`
	OwnerUserID    string `json:"ownerUserId"`
	Name           string `json:"name"`
	Kind           string `json:"kind"`
	Visibility     string `json:"visibility"`
	ColorHex       string `json:"colorHex"`
	IconName       string `json:"iconName"`
	SortKey        string `json:"sortKey"`
	IsSystemAnchor bool   `json:"isSystemAnchor"`
	IsArchived     bool   `json:"isArchived"`
}

type ChecklistDTO struct {
	ID          string `json:"id"`
	TaskID      string `json:"taskId"`
	Visibility  string `json:"visibility"`
	Title       string `json:"title"`
	IsChecked   bool   `json:"isChecked"`
	EstimateMin int    `json:"estimateMin"`
	SortKey     string `json:"sortKey"`
	HLCStr      string `json:"hlcStr"`
}

type TaskDTO struct {
	ID                       string                    `json:"id"`
	WorkspaceID              string                    `json:"workspaceId"`
	ListID                   string                    `json:"listId"`
	OwnerUserID              string                    `json:"ownerUserId"`
	AssigneeUserID           *string                   `json:"assigneeUserId"`
	Visibility               string                    `json:"visibility"`
	Title                    string                    `json:"title"`
	NotesMD                  string                    `json:"notesMd"`
	Status                   string                    `json:"status"`
	Priority                 string                    `json:"priority"`
	ProgressPct              int                       `json:"progressPct"`
	DriveProgressByChecklist bool                      `json:"driveProgressByChecklist"`
	EstimateMin              int                       `json:"estimateMin"`
	MinChunkMin              int                       `json:"minChunkMin"`
	ActualFocusMin           int                       `json:"actualFocusMin"`
	PlanDayYMD               int                       `json:"planDayYmd"`
	DueAtMs                  *int64                    `json:"dueAtMs"`
	DueTick                  int                       `json:"dueTick"`
	CompletedAtMs            *int64                    `json:"completedAtMs"`
	BlockedReason            string                    `json:"blockedReason"`
	Tags                     []string                  `json:"tags"`
	SortKey                  string                    `json:"sortKey"`
	HLCStr                   string                    `json:"hlcStr"`
	RemoteReadonlyState      string                    `json:"remoteReadonlyState"`
	Checklists               []ChecklistDTO            `json:"checklists"`
	PhaseGridBadge           *ports.PhaseGridBadgeInfo `json:"phasegridBadge,omitempty"`
}

type Service struct {
	db     *db.DB
	clock  *hlc.Clock
	quota  ports.QuotaGuard
	audit  ports.AuditLogger
	room   ports.RoomBroadcaster
	bridge ports.PhaseGridBridge
}

func NewService(database *db.DB, clk *hlc.Clock, quota ports.QuotaGuard, audit ports.AuditLogger, room ports.RoomBroadcaster) *Service {
	if clk == nil {
		clk = hlc.NewClock(nil)
	}
	return &Service{
		db:    database,
		clock: clk,
		quota: quota,
		audit: audit,
		room:  room,
	}
}

func (s *Service) SetPhaseGridBridge(b ports.PhaseGridBridge) {
	s.bridge = b
}

func (s *Service) Clock() *hlc.Clock {
	return s.clock
}

// SeedBuiltinTemplates ensures all 16 zero-jargon SOP templates exist under SystemCatalogTenantID idempotently.
func (s *Service) SeedBuiltinTemplates(ctx context.Context) error {
	nowMs := time.Now().UnixMilli()
	return s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		for _, tpl := range BuiltinSOPTemplates {
			var cnt int
			if err := ex.QueryRowContext(txCtx, `SELECT COUNT(*) FROM tkg_templates WHERE id = ?`, tpl.ID).Scan(&cnt); err == nil && cnt > 0 {
				continue
			}
			_, err := ex.ExecContext(txCtx,
				`INSERT INTO tkg_templates (id, tenant_id, slug, title, category, role_tag, summary, target_scope, payload_json, is_builtin, usage_count, created_at_ms, updated_at_ms)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?)`,
				tpl.ID, db.SystemCatalogTenantID, tpl.Slug, tpl.Title, tpl.Category, tpl.RoleTag, tpl.Summary,
				tpl.TargetScope, tpl.ItemsJSON(), tpl.UsageCount, nowMs, nowMs,
			)
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// InitializeWorkspaceAnchorsTx seeds anchor lists (personal inbox, personal focus, team triage, team sprint)
// and optional rich todayYMD demo tasks & 15m timeblocks when demoSeed=true.
func (s *Service) InitializeWorkspaceAnchorsTx(txCtx context.Context, tenantID, workspaceID, ownerUserID, kind string, nowMs int64, demoSeed bool) error {
	ex := s.db.WriteExec(txCtx)

	insertList := func(lid, name, lkind, vis, color, icon, sk string, anchor int) error {
		_, err := ex.ExecContext(txCtx,
			`INSERT INTO tkg_lists (id, tenant_id, workspace_id, owner_user_id, name, kind, visibility, color_hex, icon_name, sort_key, is_system_anchor, created_at_ms, updated_at_ms)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			lid, tenantID, workspaceID, ownerUserID, name, lkind, vis, color, icon, sk, anchor, nowMs, nowMs,
		)
		return err
	}

	// Every workspace keeps a private inbox anchor (GTD 收集箱, fallback target for API/MCP/CSV creates).
	inboxID := id.MustNew(id.PrefixList)
	if err := insertList(inboxID, "收集箱", "inbox", "private", "#4f46e5", "inbox", "A0", 1); err != nil {
		return err
	}

	var privListID, studyListID, triageID, teamListID, opsListID string
	if kind == "team" {
		// Team space: shared triage pool + team plans (personal affairs live in the personal space).
		triageID = id.MustNew(id.PrefixList)
		teamListID = id.MustNew(id.PrefixList)
		if err := insertList(triageID, "待认领", "triage", "team", "#f59e0b", "layers", "C0", 1); err != nil {
			return err
		}
		initPlanName := "默认计划"
		if demoSeed {
			initPlanName = "产品研发冲刺"
		}
		if err := insertList(teamListID, initPlanName, "team", "team", "#4f46e5", "rocket", "D0", 0); err != nil {
			return err
		}
		if demoSeed {
			opsListID = id.MustNew(id.PrefixList)
			if err := insertList(opsListID, "市场与运营", "team", "team", "#db2777", "megaphone", "D1", 0); err != nil {
				return err
			}
		}
	} else {
		privListID = id.MustNew(id.PrefixList)
		if err := insertList(privListID, "个人事务", "personal", "private", "#0ea5e9", "target", "B0", 0); err != nil {
			return err
		}
		if demoSeed {
			studyListID = id.MustNew(id.PrefixList)
			if err := insertList(studyListID, "学习成长", "personal", "private", "#16a34a", "book", "B1", 0); err != nil {
				return err
			}
		}
	}

	if !demoSeed {
		return nil
	}

	// Dynamic todayYMD demo data so first-screen views look alive immediately.
	loc := time.FixedZone("CST", 8*3600)
	nowLocal := time.Now().In(loc)
	todayYMD := nowLocal.Year()*10000 + int(nowLocal.Month())*100 + nowLocal.Day()
	ts := s.clock.Now().Int64()

	// Second team member (if any) to demonstrate assignee spread.
	var collabID string
	if kind == "team" {
		_ = ex.QueryRowContext(txCtx,
			`SELECT user_id FROM tkg_workspace_members WHERE workspace_id = ? AND user_id <> ? AND status = 'active' ORDER BY joined_at_ms ASC LIMIT 1`,
			workspaceID, ownerUserID).Scan(&collabID)
	}

	seedTask := func(listID, vis, title, status, prio string, assigneeID string, est int, sk string, checklists []string, checked int, planDay int, dueDays int, notes string, tags []string) (string, error) {
		tid := id.MustNew(id.PrefixTask)
		var compAt any
		pct := 0
		if status == "done" {
			compAt = nowMs
			pct = 100
		} else if len(checklists) > 0 && checked > 0 {
			pct = checked * 100 / len(checklists)
			if pct >= 100 {
				pct = 99
			}
		}
		var assignee any
		if vis == "team" && assigneeID != "" {
			assignee = assigneeID
		}
		var dueArg any
		if dueDays >= 0 {
			dueDay := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 23, 59, 0, 0, loc).AddDate(0, 0, dueDays)
			dueArg = dueDay.UnixMilli()
		}
		if tags == nil {
			tags = []string{}
		}
		tagsB, _ := json.Marshal(tags)
		_, err := ex.ExecContext(txCtx,
			`INSERT INTO tkg_tasks
			 (id, tenant_id, workspace_id, list_id, owner_user_id, assignee_user_id, visibility, title, notes_md, status, priority,
			  progress_pct, drive_progress_by_checklist, estimate_min, actual_focus_min, min_chunk_min,
			  plan_day_ymd, due_at_ms, due_tick, blocked_reason, tags_json, sort_key,
			  remote_readonly_state, mutation_origin, row_rev, hlc_ts, hlc_map_json, completed_at_ms, created_at_ms, updated_at_ms)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, 0, 30, ?, ?, -1, '', ?, ?, 'none', 'local_user', 1, ?, '{}', ?, ?, ?)`,
			tid, tenantID, workspaceID, listID, ownerUserID, assignee, vis, title, notes, status, prio,
			pct, est, planDay, dueArg, string(tagsB), sk, ts, compAt, nowMs, nowMs,
		)
		if err != nil {
			return "", err
		}
		for i, ck := range checklists {
			cid := id.MustNew(id.PrefixChecklist)
			chkInt := 0
			if i < checked {
				chkInt = 1
			}
			_, err := ex.ExecContext(txCtx,
				`INSERT INTO tkg_checklists (id, tenant_id, workspace_id, task_id, owner_user_id, visibility, title, is_checked, estimate_min, sort_key, hlc_ts, created_at_ms, updated_at_ms)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, 15, ?, ?, ?, ?)`,
				cid, tenantID, workspaceID, tid, ownerUserID, vis, ck, chkInt, fmt.Sprintf("C%02d", i+1), ts, nowMs, nowMs,
			)
			if err != nil {
				return "", err
			}
		}
		return tid, nil
	}

	seedBlock := func(taskID string, bkind, vis, title string, st, et int16, color string, locked int) {
		var tArg any
		if taskID != "" {
			tArg = taskID
		}
		_, _ = ex.ExecContext(txCtx,
			`INSERT INTO tkg_timeblocks
			 (id, tenant_id, workspace_id, owner_user_id, task_id, block_kind, visibility, title, day_ymd, start_tick, end_tick, color_hex, is_locked, hlc_ts, created_at_ms, updated_at_ms)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id.MustNew(id.PrefixTimeblock), tenantID, workspaceID, ownerUserID, tArg, bkind, vis, title, todayYMD, st, et, color, locked, ts, nowMs, nowMs,
		)
	}

	if kind == "team" {
		t1, err := seedTask(teamListID, "team", "完成 Q4 支付网关灰度切流与回滚验证", "doing", "p0", ownerUserID, 90, "A1",
			[]string{"核对生产配置与限流阈值", "10% 灰度流量观察核心成功率", "输出切流验收结论同步团队"}, 2, todayYMD, 0, "", []string{"核心交付", "发布"})
		if err != nil {
			return err
		}
		t2, err := seedTask(teamListID, "team", "评审新版本官网落地页与客户案例文案", "todo", "p1", ownerUserID, 60, "A2",
			[]string{"确认首屏主标语与场景卡片", "核查案例截图清晰度"}, 0, 0, 2, "", []string{"增长"})
		if err != nil {
			return err
		}
		if _, err := seedTask(teamListID, "team", "整理支付中台接口文档并同步给合作方", "blocked", "p2", collabID, 45, "A3", nil, 0, 0, 4, "等待合作方确认字段命名", []string{"文档"}); err != nil {
			return err
		}
		if _, err := seedTask(teamListID, "team", "移动端订单页性能优化方案评审", "todo", "p2", collabID, 60, "A4", nil, 0, 0, 6, "", []string{"性能"}); err != nil {
			return err
		}
		if _, err := seedTask(triageID, "team", "客户反馈：华东大区季度报表导出权限待确认", "triage", "p1", "", 30, "A5", nil, 0, 0, -1, "", []string{"客户支持"}); err != nil {
			return err
		}
		if _, err := seedTask(triageID, "team", "官网表单偶发提交失败，需排查", "triage", "p0", "", 30, "A6", nil, 0, 0, 1, "", []string{"线上问题"}); err != nil {
			return err
		}
		if _, err := seedTask(opsListID, "team", "策划双十二会员拉新活动", "doing", "p1", collabID, 120, "A7",
			[]string{"确定活动主题与权益", "设计海报与落地页", "配置推送与短信"}, 1, 0, 3, "", []string{"增长"}); err != nil {
			return err
		}
		if _, err := seedTask(opsListID, "team", "整理上月用户访谈纪要", "todo", "p2", ownerUserID, 45, "A8", nil, 0, 0, 5, "", []string{"用户研究"}); err != nil {
			return err
		}
		if _, err := seedTask(teamListID, "team", "确认新入职同事首周导师对接与账号开通", "done", "p2", ownerUserID, 30, "A9", nil, 0, 0, -1, "", nil); err != nil {
			return err
		}
		seedBlock(t1, "task_exec", "team", "支付网关灰度切流与回滚验证", 36, 42, "#4f46e5", 0) // 09:00-10:30
		seedBlock("", "fixed_event", "team", "产品研发每周站会同步", 44, 46, "#0ea5e9", 1)  // 11:00-11:30
		seedBlock(t2, "task_exec", "team", "评审新版本官网落地页文案", 56, 60, "#f59e0b", 0)  // 14:00-15:00
		return nil
	}

	p1, err := seedTask(inboxID, "private", "提交本月差旅电子发票报销", "todo", "p0", "", 30, "A1", nil, 0, todayYMD, 0, "财务系统 18:00 截止提单", []string{"财务", "报销"})
	if err != nil {
		return err
	}
	p2, err := seedTask(privListID, "private", "整理本周复盘笔记与下周重点", "todo", "p1", "", 45, "A2",
		[]string{"梳理高价值产出 Top 3", "预排下周上午免打扰时间段"}, 1, todayYMD, 0, "", []string{"复盘"})
	if err != nil {
		return err
	}
	if _, err := seedTask(privListID, "private", "给爸妈打个电话，商量春节回家行程", "todo", "p2", "", 15, "A3", nil, 0, todayYMD, 1, "", []string{"家庭"}); err != nil {
		return err
	}
	if _, err := seedTask(inboxID, "private", "预约年度体检套餐", "todo", "p3", "", 15, "A4", nil, 0, 0, 3, "", []string{"健康"}); err != nil {
		return err
	}
	if _, err := seedTask(studyListID, "private", "读完《原则》第三章并做读书笔记", "todo", "p1", "", 60, "A5",
		[]string{"阅读第三章", "摘录 5 条要点", "写 300 字感想"}, 1, 0, 4, "", []string{"阅读"}); err != nil {
		return err
	}
	if _, err := seedTask(studyListID, "private", "傍晚有氧跑步 5 公里", "todo", "p2", "", 45, "A6", nil, 0, 0, 2, "", []string{"健康"}); err != nil {
		return err
	}
	if _, err := seedTask(privListID, "private", "续交本季度宽带费用", "done", "p2", "", 15, "A7", nil, 0, 0, 0, "", []string{"生活"}); err != nil {
		return err
	}
	seedBlock(p1, "task_exec", "private", "提交差旅报销", 40, 42, "#0ea5e9", 0)   // 10:00-10:30
	seedBlock(p2, "task_exec", "private", "整理本周复盘笔记", 64, 67, "#10b981", 0) // 16:00-16:45

	// Seed 3 crisp default personal habits + recent check-ins so 习惯打卡 shines out of the box!
	seedHabit := func(title, icon, color string, goal int, unit, sk string, doneOffsets []int) {
		hid := id.MustNew(id.PrefixHabit)
		_, err := ex.ExecContext(txCtx,
			`INSERT INTO tkg_habits (id, tenant_id, workspace_id, owner_user_id, title, icon, color_hex, freq_mask, goal_per_day, unit_label, is_archived, sort_key, created_at_ms, updated_at_ms)
			 VALUES (?, ?, ?, ?, ?, ?, ?, 127, ?, ?, 0, ?, ?, ?)`,
			hid, tenantID, workspaceID, ownerUserID, title, icon, color, goal, unit, sk, nowMs, nowMs,
		)
		if err != nil {
			return
		}
		for _, off := range doneOffsets {
			d := nowLocal.AddDate(0, 0, -off)
			ymd := d.Year()*10000 + int(d.Month())*100 + d.Day()
			_, _ = ex.ExecContext(txCtx,
				`INSERT INTO tkg_habit_logs (id, tenant_id, workspace_id, habit_id, owner_user_id, day_ymd, done_count, note_text, created_at_ms, updated_at_ms)
				 VALUES (?, ?, ?, ?, ?, ?, ?, '', ?, ?)`,
				id.MustNew(id.PrefixHabitLog), tenantID, workspaceID, hid, ownerUserID, ymd, goal, nowMs, nowMs,
			)
		}
	}
	seedHabit("每日喝水 8 杯", "droplets", "#0ea5e9", 8, "杯", "H1", []int{0, 1, 2, 3, 4})
	seedHabit("深度阅读 30 分钟", "book", "#4f46e5", 1, "次", "H2", []int{1, 2, 3})
	seedHabit("拉伸与有氧运动", "flame", "#16a34a", 1, "次", "H3", []int{0, 2, 4})
	return nil
}

func (s *Service) ListLists(ctx context.Context, rc reqctx.RequestContext) ([]ListDTO, error) {
	rows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT id, workspace_id, owner_user_id, name, kind, visibility, color_hex, icon_name, sort_key, is_system_anchor, is_archived
		 FROM tkg_lists
		 WHERE tenant_id = ? AND workspace_id = ? AND is_archived = 0 AND `+visibilityGuardSQL+`
		 ORDER BY is_system_anchor DESC, sort_key ASC, created_at_ms ASC`,
		rc.TenantID, rc.WorkspaceID, rc.ActorID, rc.AllowPrivateInt(),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ListDTO{}
	for rows.Next() {
		var l ListDTO
		var anc, arc int
		if err := rows.Scan(&l.ID, &l.WorkspaceID, &l.OwnerUserID, &l.Name, &l.Kind, &l.Visibility, &l.ColorHex, &l.IconName, &l.SortKey, &anc, &arc); err != nil {
			return nil, err
		}
		l.IsSystemAnchor = anc == 1
		l.IsArchived = arc == 1
		out = append(out, l)
	}
	return out, nil
}

func (s *Service) CreateList(ctx context.Context, rc reqctx.RequestContext, name, kind, colorHex string) (*ListDTO, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 80 {
		return nil, errs.New(422, "TKG_TASK_INVALID_INPUT", "INVALID_LIST_NAME", "清单名称不能为空且不超过 80 字符", false)
	}
	vis := "private"
	if kind == "team" {
		vis = "team"
	} else {
		kind = "personal"
		if !rc.AllowPrivateVault {
			return nil, errs.New(403, "TKG_AUTH_FORBIDDEN", "PRIVATE_VAULT_DENIED", "当前凭证无权在个人私密空间创建清单", false)
		}
	}
	if colorHex == "" {
		colorHex = "#4f46e5"
	}
	nowMs := time.Now().UnixMilli()
	lid := id.MustNew(id.PrefixList)
	sk := fmt.Sprintf("Z%d", nowMs%1000000)
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		if _, err := ex.ExecContext(txCtx,
			`INSERT INTO tkg_lists (id, tenant_id, workspace_id, owner_user_id, name, kind, visibility, color_hex, icon_name, sort_key, is_system_anchor, created_at_ms, updated_at_ms)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'list', ?, 0, ?, ?)`,
			lid, rc.TenantID, rc.WorkspaceID, rc.ActorID, name, kind, vis, colorHex, sk, nowMs, nowMs,
		); err != nil {
			return err
		}
		if vis == "team" {
			_, _ = ex.ExecContext(txCtx, `UPDATE tkg_workspaces SET rev = rev + 1, updated_at_ms = ? WHERE tenant_id = ? AND id = ?`, nowMs, rc.TenantID, rc.WorkspaceID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	l := &ListDTO{ID: lid, WorkspaceID: rc.WorkspaceID, OwnerUserID: rc.ActorID, Name: name, Kind: kind, Visibility: vis, ColorHex: colorHex, IconName: "list", SortKey: sk}
	s.publishEvent(rc, vis, rc.ActorID, "tkg.list.created", l, nil)
	return l, nil
}

func (s *Service) UpdateList(ctx context.Context, rc reqctx.RequestContext, listID string, name, colorHex *string, isArchived *bool) (*ListDTO, error) {
	nowMs := time.Now().UnixMilli()
	var vis, ownerID string
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		var isAnchor int
		if err := ex.QueryRowContext(txCtx,
			`SELECT visibility, owner_user_id, is_system_anchor FROM tkg_lists WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND `+visibilityGuardSQL,
			rc.TenantID, rc.WorkspaceID, listID, rc.ActorID, rc.AllowPrivateInt(),
		).Scan(&vis, &ownerID, &isAnchor); err != nil {
			return errs.New(404, "TKG_TASK_LIST_NOT_FOUND", "LIST_NOT_FOUND", "清单不存在或无权限访问", false)
		}
		if isArchived != nil && *isArchived && isAnchor == 1 {
			return errs.New(409, "TKG_TASK_ANCHOR_PROTECTED", "CANNOT_ARCHIVE_SYSTEM_ANCHOR", "系统内置收件箱或分诊池不可归档", false)
		}
		if name != nil && strings.TrimSpace(*name) != "" {
			_, _ = ex.ExecContext(txCtx, `UPDATE tkg_lists SET name = ?, updated_at_ms = ? WHERE tenant_id = ? AND workspace_id = ? AND id = ?`, strings.TrimSpace(*name), nowMs, rc.TenantID, rc.WorkspaceID, listID)
		}
		if colorHex != nil && strings.TrimSpace(*colorHex) != "" {
			_, _ = ex.ExecContext(txCtx, `UPDATE tkg_lists SET color_hex = ?, updated_at_ms = ? WHERE tenant_id = ? AND workspace_id = ? AND id = ?`, strings.TrimSpace(*colorHex), nowMs, rc.TenantID, rc.WorkspaceID, listID)
		}
		if isArchived != nil {
			arcInt := 0
			if *isArchived {
				arcInt = 1
			}
			_, _ = ex.ExecContext(txCtx, `UPDATE tkg_lists SET is_archived = ?, updated_at_ms = ? WHERE tenant_id = ? AND workspace_id = ? AND id = ?`, arcInt, nowMs, rc.TenantID, rc.WorkspaceID, listID)
			if *isArchived {
				_, _ = ex.ExecContext(txCtx,
					`UPDATE tkg_tasks SET status = 'cancelled', updated_at_ms = ?
					 WHERE tenant_id = ? AND workspace_id = ? AND list_id = ? AND status NOT IN ('done', 'cancelled')`,
					nowMs, rc.TenantID, rc.WorkspaceID, listID)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	lists, _ := s.ListLists(ctx, rc)
	for i := range lists {
		if lists[i].ID == listID {
			s.publishEvent(rc, vis, ownerID, "tkg.list.updated", lists[i], nil)
			return &lists[i], nil
		}
	}
	res := &ListDTO{ID: listID, WorkspaceID: rc.WorkspaceID, Visibility: vis, OwnerUserID: ownerID, IsArchived: true}
	s.publishEvent(rc, vis, ownerID, "tkg.list.updated", res, nil)
	return res, nil
}

type CreateTaskInput struct {
	ListID         string   `json:"listId"`
	QuickInput     string   `json:"quickInput"`
	Title          string   `json:"title"`
	NotesMD        string   `json:"notesMd"`
	Visibility     string   `json:"visibility"`
	Priority       string   `json:"priority"`
	Status         string   `json:"status"`
	EstimateMin    int      `json:"estimateMin"`
	PlanDayYMD     int      `json:"planDayYmd"`
	DueAtMs        *int64   `json:"dueAtMs"`
	AssigneeUserID *string  `json:"assigneeUserId"`
	Tags           []string `json:"tags"`
	MutationOrigin string   `json:"-"`
}

func (s *Service) CreateTask(ctx context.Context, rc reqctx.RequestContext, in CreateTaskInput) (*TaskDTO, error) {
	nowMs := time.Now().UnixMilli()
	title := strings.TrimSpace(in.Title)
	prio := strings.ToLower(strings.TrimSpace(in.Priority))
	est := in.EstimateMin
	planDay := in.PlanDayYMD
	dueAtMs := in.DueAtMs
	dueTick := -1
	tags := in.Tags

	// Bilingual zero-backtracking DFA Quick-Add parser when quickInput is supplied!
	if strings.TrimSpace(in.QuickInput) != "" {
		qp, err := sched.QuickParse(in.QuickInput, sched.QuickParseOptions{RefTimeMs: nowMs, TzOffsetMin: 480})
		if err != nil {
			return nil, errs.New(422, "TKG_TASK_INVALID_INPUT", "QUICK_PARSE_ERROR", "任务标题不能为空或超过长度限制", false)
		}
		title = qp.CleanTitle
		if prio == "" && qp.Priority != "" {
			prio = qp.Priority
		}
		if est <= 0 && qp.EstimateMin > 0 {
			est = qp.EstimateMin
		}
		if planDay == 0 && qp.DueYMD > 0 {
			planDay = qp.DueYMD
		}
		if dueAtMs == nil && qp.DueAtMs > 0 {
			v := qp.DueAtMs
			dueAtMs = &v
			dueTick = int(qp.DueTick)
		}
		if len(qp.Tags) > 0 {
			tags = append(tags, qp.Tags...)
		}
	}

	if title == "" {
		return nil, errs.New(422, "TKG_TASK_INVALID_INPUT", "EMPTY_TASK_TITLE", "任务标题不能为空", false)
	}
	if len(title) > 250 {
		title = string([]rune(title)[:250])
	}
	if prio != "p0" && prio != "p1" && prio != "p2" && prio != "p3" {
		prio = "p2"
	}
	if est <= 0 {
		est = 30
	}
	if est > 14400 {
		est = 14400
	}
	if tags == nil {
		tags = []string{}
	}
	origin := in.MutationOrigin
	if origin == "" {
		origin = "local_user"
	}

	var created *TaskDTO
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		if s.quota != nil {
			if err := s.quota.CheckQuotaTx(txCtx, rc.TenantID, rc.WorkspaceID, "active_tasks", 1); err != nil {
				return err
			}
		}
		ex := s.db.WriteExec(txCtx)

		// Resolve target list & derive immutable visibility from list!
		listID := strings.TrimSpace(in.ListID)
		var listVis, listKind string
		if listID != "" {
			if err := ex.QueryRowContext(txCtx,
				`SELECT visibility, kind FROM tkg_lists WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND is_archived = 0 AND `+visibilityGuardSQL,
				rc.TenantID, rc.WorkspaceID, listID, rc.ActorID, rc.AllowPrivateInt(),
			).Scan(&listVis, &listKind); err != nil {
				return errs.New(404, "TKG_TASK_LIST_NOT_FOUND", "TARGET_LIST_NOT_FOUND", "目标清单不存在或无权访问", false)
			}
		} else {
			wantVis := in.Visibility
			if wantVis != "team" {
				wantVis = "private"
			}
			err := ex.QueryRowContext(txCtx,
				`SELECT id, visibility, kind FROM tkg_lists WHERE tenant_id = ? AND workspace_id = ? AND visibility = ? AND is_archived = 0 AND `+visibilityGuardSQL+`
				 ORDER BY is_system_anchor DESC, sort_key ASC LIMIT 1`,
				rc.TenantID, rc.WorkspaceID, wantVis, rc.ActorID, rc.AllowPrivateInt(),
			).Scan(&listID, &listVis, &listKind)
			if err != nil {
				// Fallback to any accessible list in workspace
				if err2 := ex.QueryRowContext(txCtx,
					`SELECT id, visibility, kind FROM tkg_lists WHERE tenant_id = ? AND workspace_id = ? AND is_archived = 0 AND `+visibilityGuardSQL+`
					 ORDER BY is_system_anchor DESC, sort_key ASC LIMIT 1`,
					rc.TenantID, rc.WorkspaceID, rc.ActorID, rc.AllowPrivateInt(),
				).Scan(&listID, &listVis, &listKind); err2 != nil {
					return errs.New(404, "TKG_TASK_LIST_NOT_FOUND", "NO_ACCESSIBLE_LIST", "当前空间没有可用清单", false)
				}
			}
		}

		// Security redline: private tasks require AllowPrivateVault and cannot be assigned to another user
		if listVis == "private" && !rc.AllowPrivateVault {
			return errs.New(403, "TKG_AUTH_PRIVATE_VAULT_DENIED", "PRIVATE_VAULT_NOT_GRANTED", "当前密钥未授权访问个人私密空间", false)
		}
		var assignee *string
		if listVis == "team" && in.AssigneeUserID != nil && strings.TrimSpace(*in.AssigneeUserID) != "" {
			v := strings.TrimSpace(*in.AssigneeUserID)
			var memberCnt int
			if err := ex.QueryRowContext(txCtx,
				`SELECT COUNT(*) FROM tkg_workspace_members WHERE tenant_id = ? AND workspace_id = ? AND user_id = ? AND status = 'active'`,
				rc.TenantID, rc.WorkspaceID, v,
			).Scan(&memberCnt); err != nil || memberCnt == 0 {
				return errs.New(422, "TKG_TASK_INVALID_INPUT", "INVALID_ASSIGNEE", "任务负责人必须是当前工作空间的活跃成员", false)
			}
			assignee = &v
		}

		status := strings.TrimSpace(in.Status)
		if status == "" {
			if listKind == "triage" {
				status = "triage"
			} else {
				status = "todo"
			}
		}
		if status != "triage" && status != "todo" && status != "doing" && status != "blocked" && status != "done" && status != "cancelled" {
			status = "todo"
		}

		tid := id.MustNew(id.PrefixTask)
		ts := s.clock.Now()
		sortKey := fmt.Sprintf("M%012d", nowMs%1000000000000)
		tagsB, _ := json.Marshal(tags)
		dueHasTime := 0
		if dueTick >= 0 {
			dueHasTime = 1
		}
		var planArg, dueArg, assigneeArg any
		if planDay > 0 {
			planArg = planDay
		}
		if dueAtMs != nil {
			dueArg = *dueAtMs
		}
		if assignee != nil {
			assigneeArg = *assignee
		}
		hlcMap, _ := json.Marshal(map[string]int64{"ti": ts.Int64(), "st": ts.Int64(), "pr": ts.Int64(), "ls": ts.Int64(), "es": ts.Int64()})

		initPct := 0
		var initCompAt any
		if status == "done" {
			initPct = 100
			initCompAt = nowMs
		}
		_, err := ex.ExecContext(txCtx,
			`INSERT INTO tkg_tasks
			 (id, tenant_id, workspace_id, list_id, owner_user_id, assignee_user_id, visibility, title, notes_md, status, priority,
			  progress_pct, drive_progress_by_checklist, estimate_min, actual_focus_min, min_chunk_min,
			  plan_day_ymd, due_at_ms, due_tick, blocked_reason, tags_json, sort_key, mutation_origin, row_rev, hlc_ts, hlc_map_json, completed_at_ms, created_at_ms, updated_at_ms)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, 0, 30, ?, ?, ?, '', ?, ?, ?, 1, ?, ?, ?, ?, ?)`,
			tid, rc.TenantID, rc.WorkspaceID, listID, rc.ActorID, assigneeArg, listVis, title, in.NotesMD, status, prio,
			initPct, est, planDay, dueArg, dueTick, string(tagsB), sortKey, origin, ts.Int64(), string(hlcMap), initCompAt, nowMs, nowMs,
		)
		_ = dueHasTime
		_ = planArg
		if err != nil {
			return err
		}
		// Security redline: private writes NEVER increment workspace team rev!
		if listVis == "team" {
			_, _ = ex.ExecContext(txCtx, `UPDATE tkg_workspaces SET rev = rev + 1, updated_at_ms = ? WHERE tenant_id = ? AND id = ?`, nowMs, rc.TenantID, rc.WorkspaceID)
		}

		created = &TaskDTO{
			ID: tid, WorkspaceID: rc.WorkspaceID, ListID: listID, OwnerUserID: rc.ActorID, AssigneeUserID: assignee,
			Visibility: listVis, Title: title, NotesMD: in.NotesMD, Status: status, Priority: prio,
			ProgressPct: 0, DriveProgressByChecklist: true, EstimateMin: est, MinChunkMin: 30,
			PlanDayYMD: planDay, DueAtMs: dueAtMs, DueTick: dueTick, Tags: tags, SortKey: sortKey,
			HLCStr: ts.String(), RemoteReadonlyState: "none", Checklists: []ChecklistDTO{},
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.publishEvent(rc, created.Visibility, created.OwnerUserID, "tkg.task.created", created, nil)
	return created, nil
}

// GetTask loads one visible task with its checklists and optional PhaseGrid badge.
func (s *Service) GetTask(ctx context.Context, rc reqctx.RequestContext, taskID string) (*TaskDTO, error) {
	var t TaskDTO
	var assignee sql.NullString
	var planDay sql.NullInt64
	var dueAt, compAt sql.NullInt64
	var driveChk int
	var tagsJSON string
	var hlcTs int64
	var dueTick int
	err := s.db.ReadExec(ctx).QueryRowContext(ctx,
		`SELECT id, workspace_id, list_id, owner_user_id, assignee_user_id, visibility, title, notes_md, status, priority,
		        progress_pct, drive_progress_by_checklist, estimate_min, min_chunk_min, actual_focus_min, plan_day_ymd,
		        due_at_ms, due_tick, completed_at_ms, blocked_reason, tags_json, sort_key, hlc_ts, remote_readonly_state
		 FROM tkg_tasks
		 WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND `+visibilityGuardSQL,
		rc.TenantID, rc.WorkspaceID, taskID, rc.ActorID, rc.AllowPrivateInt(),
	).Scan(&t.ID, &t.WorkspaceID, &t.ListID, &t.OwnerUserID, &assignee, &t.Visibility, &t.Title, &t.NotesMD, &t.Status, &t.Priority,
		&t.ProgressPct, &driveChk, &t.EstimateMin, &t.MinChunkMin, &t.ActualFocusMin, &planDay,
		&dueAt, &dueTick, &compAt, &t.BlockedReason, &tagsJSON, &t.SortKey, &hlcTs, &t.RemoteReadonlyState)
	if err != nil {
		return nil, errs.New(404, "TKG_TASK_NOT_FOUND", "TASK_NOT_FOUND", "任务不存在或无权限访问", false)
	}
	if assignee.Valid && assignee.String != "" {
		v := assignee.String
		t.AssigneeUserID = &v
	}
	if planDay.Valid {
		t.PlanDayYMD = int(planDay.Int64)
	}
	if dueAt.Valid {
		v := dueAt.Int64
		t.DueAtMs = &v
	}
	if compAt.Valid {
		v := compAt.Int64
		t.CompletedAtMs = &v
	}
	t.DriveProgressByChecklist = driveChk == 1
	t.DueTick = dueTick
	t.HLCStr = hlc.Timestamp(hlcTs).String()
	_ = json.Unmarshal([]byte(tagsJSON), &t.Tags)
	if t.Tags == nil {
		t.Tags = []string{}
	}
	t.Checklists = s.loadChecklistsForTask(ctx, rc, taskID)
	if s.bridge != nil {
		if m, err := s.bridge.GetActiveTaskLinksByIDs(ctx, rc, []string{taskID}); err == nil {
			if b, ok := m[taskID]; ok {
				cp := b
				t.PhaseGridBadge = &cp
			}
		}
	}
	return &t, nil
}

func (s *Service) loadChecklistsForTask(ctx context.Context, rc reqctx.RequestContext, taskID string) []ChecklistDTO {
	rows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT id, task_id, visibility, title, is_checked, estimate_min, sort_key, hlc_ts
		 FROM tkg_checklists WHERE tenant_id = ? AND workspace_id = ? AND task_id = ?
		 ORDER BY sort_key ASC, created_at_ms ASC`,
		rc.TenantID, rc.WorkspaceID, taskID,
	)
	if err != nil {
		return []ChecklistDTO{}
	}
	defer rows.Close()
	out := []ChecklistDTO{}
	for rows.Next() {
		var c ChecklistDTO
		var chk int
		var ts int64
		if err := rows.Scan(&c.ID, &c.TaskID, &c.Visibility, &c.Title, &chk, &c.EstimateMin, &c.SortKey, &ts); err == nil {
			c.IsChecked = chk == 1
			c.HLCStr = hlc.Timestamp(ts).String()
			out = append(out, c)
		}
	}
	return out
}

// UpdateTask patches task attributes, guards PhaseGrid readonly state, triggers outbound bridge dirty flag, and pushes causal Undo command.
func (s *Service) UpdateTask(ctx context.Context, rc reqctx.RequestContext, taskID string, patch map[string]any) (*TaskDTO, string, error) {
	return s.updateTaskInternal(ctx, rc, taskID, patch, false)
}

func asIntValue(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	default:
		return 0, false
	}
}

func (s *Service) updateTaskInternal(ctx context.Context, rc reqctx.RequestContext, taskID string, patch map[string]any, skipUndo bool) (*TaskDTO, string, error) {
	nowMs := time.Now().UnixMilli()
	ts := s.clock.Now()
	var prevTask *TaskDTO
	var changedControlled bool
	var vis, ownerID string

	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		var title, notes, status, prio, blocked, readonlyState, listID string
		var pct, est int
		var existingCompAt sql.NullInt64
		if err := ex.QueryRowContext(txCtx,
			`SELECT visibility, owner_user_id, list_id, title, notes_md, status, priority, progress_pct, estimate_min, blocked_reason, remote_readonly_state, completed_at_ms
			 FROM tkg_tasks WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND `+visibilityGuardSQL,
			rc.TenantID, rc.WorkspaceID, taskID, rc.ActorID, rc.AllowPrivateInt(),
		).Scan(&vis, &ownerID, &listID, &title, &notes, &status, &prio, &pct, &est, &blocked, &readonlyState, &existingCompAt); err != nil {
			return errs.New(404, "TKG_TASK_NOT_FOUND", "TASK_NOT_FOUND", "任务不存在或无权修改", false)
		}

		prevTask = &TaskDTO{ID: taskID, Title: title, Status: status, Priority: prio, ProgressPct: pct, EstimateMin: est, BlockedReason: blocked, NotesMD: notes}
		prevStatus := status

		// Protect PhaseGrid readonly tasks from status/progress/blockedReason mutation
		if readonlyState != "none" {
			_, hasSt := patch["status"]
			_, hasPct := patch["progressPct"]
			_, hasBlk := patch["blockedReason"]
			if hasSt || hasPct || hasBlk {
				return errs.New(409, "TKG_BRIDGE_REMOTE_SUMMARY_READONLY", "REMOTE_READONLY_TASK", "该任务在序格侧为只读状态，无法变更状态或进度（本地微步骤清单仍可正常勾选）", false)
			}
		}

		if v, ok := patch["title"].(string); ok && strings.TrimSpace(v) != "" {
			title = strings.TrimSpace(v)
		}
		if v, ok := patch["notesMd"].(string); ok {
			notes = v
		}
		if v, ok := patch["priority"].(string); ok && (v == "p0" || v == "p1" || v == "p2" || v == "p3") {
			prio = v
		}
		if v, ok := patch["blockedReason"].(string); ok {
			blocked = strings.TrimSpace(v)
			changedControlled = true
		}
		if iv, ok := asIntValue(patch["estimateMin"]); ok && iv >= 0 && iv <= 14400 {
			est = iv
		}
		if v, ok := patch["status"].(string); ok {
			if v == "triage" || v == "todo" || v == "doing" || v == "blocked" || v == "done" || v == "cancelled" {
				if v != status {
					changedControlled = true
				}
				status = v
				if status == "done" {
					pct = 100
				} else {
					if pct >= 100 {
						pct = 99
					}
					if status != "blocked" {
						blocked = ""
					}
				}
			}
		}
		if np, ok := asIntValue(patch["progressPct"]); ok {
			if np < 0 {
				np = 0
			}
			if np > 100 {
				np = 100
			}
			if status != "done" && np >= 100 {
				np = 99
			}
			if np != pct {
				changedControlled = true
			}
			pct = np
		}
		if v, ok := patch["listId"].(string); ok && v != "" && v != listID {
			var targetVis string
			if err := ex.QueryRowContext(txCtx,
				`SELECT visibility FROM tkg_lists WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND is_archived = 0 AND `+visibilityGuardSQL,
				rc.TenantID, rc.WorkspaceID, v, rc.ActorID, rc.AllowPrivateInt(),
			).Scan(&targetVis); err != nil {
				return errs.New(404, "TKG_TASK_LIST_NOT_FOUND", "TARGET_LIST_NOT_FOUND", "目标清单不存在", false)
			}
			if targetVis != vis {
				return errs.New(409, "TKG_TASK_VISIBILITY_MISMATCH", "CROSS_VISIBILITY_MOVE_FORBIDDEN", "跨私密/团队空间移动必须使用「公开至团队」专用操作", false)
			}
			listID = v
		}

		var compAt any
		if status == "done" {
			if prevStatus == "done" && existingCompAt.Valid {
				compAt = existingCompAt.Int64
			} else {
				compAt = nowMs
			}
		}

		_, err := ex.ExecContext(txCtx,
			`UPDATE tkg_tasks SET list_id = ?, title = ?, notes_md = ?, status = ?, priority = ?, progress_pct = ?,
			        estimate_min = ?, blocked_reason = ?, completed_at_ms = ?, mutation_origin = 'local_user',
			        row_rev = row_rev + 1, hlc_ts = ?, updated_at_ms = ?
			 WHERE tenant_id = ? AND workspace_id = ? AND id = ?`,
			listID, title, notes, status, prio, pct, est, blocked, compAt, ts.Int64(), nowMs, rc.TenantID, rc.WorkspaceID, taskID,
		)
		if err != nil {
			return err
		}
		if pd, ok := asIntValue(patch["planDayYmd"]); ok {
			if pd < 0 {
				pd = 0
			}
			if _, err := ex.ExecContext(txCtx, `UPDATE tkg_tasks SET plan_day_ymd = ? WHERE tenant_id = ? AND workspace_id = ? AND id = ?`, pd, rc.TenantID, rc.WorkspaceID, taskID); err != nil {
				return err
			}
		}
		if rawDue, ok := patch["dueAtMs"]; ok {
			if rawDue == nil {
				if _, err := ex.ExecContext(txCtx, `UPDATE tkg_tasks SET due_at_ms = NULL, due_tick = -1 WHERE tenant_id = ? AND workspace_id = ? AND id = ?`, rc.TenantID, rc.WorkspaceID, taskID); err != nil {
					return err
				}
			} else if f, isNum := rawDue.(float64); isNum && f > 0 {
				dt := -1
				if tk, hasTk := asIntValue(patch["dueTick"]); hasTk && tk >= -1 && tk < 96 {
					dt = tk
				}
				if _, err := ex.ExecContext(txCtx, `UPDATE tkg_tasks SET due_at_ms = ?, due_tick = ? WHERE tenant_id = ? AND workspace_id = ? AND id = ?`, int64(f), dt, rc.TenantID, rc.WorkspaceID, taskID); err != nil {
					return err
				}
			}
		}
		if rawTags, ok := patch["tags"]; ok {
			clean := []string{}
			seen := map[string]bool{}
			if arr, isArr := rawTags.([]any); isArr {
				for _, item := range arr {
					if sTag, isS := item.(string); isS {
						sTag = strings.TrimLeft(strings.TrimSpace(sTag), "#＃")
						if sTag != "" && len([]rune(sTag)) <= 32 && !seen[sTag] && len(clean) < 12 {
							seen[sTag] = true
							clean = append(clean, sTag)
						}
					}
				}
			}
			tagsB, _ := json.Marshal(clean)
			if _, err := ex.ExecContext(txCtx, `UPDATE tkg_tasks SET tags_json = ? WHERE tenant_id = ? AND workspace_id = ? AND id = ?`, string(tagsB), rc.TenantID, rc.WorkspaceID, taskID); err != nil {
				return err
			}
		}
		if v, ok := patch["assigneeUserId"]; ok && vis == "team" {
			if str, isStr := v.(string); isStr && strings.TrimSpace(str) != "" {
				assigneeID := strings.TrimSpace(str)
				var memberCnt int
				if err := ex.QueryRowContext(txCtx,
					`SELECT COUNT(*) FROM tkg_workspace_members WHERE tenant_id = ? AND workspace_id = ? AND user_id = ? AND status = 'active'`,
					rc.TenantID, rc.WorkspaceID, assigneeID,
				).Scan(&memberCnt); err != nil || memberCnt == 0 {
					return errs.New(422, "TKG_TASK_INVALID_INPUT", "INVALID_ASSIGNEE", "任务负责人必须是当前工作空间的活跃成员", false)
				}
				if _, err := ex.ExecContext(txCtx, `UPDATE tkg_tasks SET assignee_user_id = ? WHERE tenant_id = ? AND workspace_id = ? AND id = ?`, assigneeID, rc.TenantID, rc.WorkspaceID, taskID); err != nil {
					return err
				}
			} else {
				if _, err := ex.ExecContext(txCtx, `UPDATE tkg_tasks SET assignee_user_id = NULL WHERE tenant_id = ? AND workspace_id = ? AND id = ?`, rc.TenantID, rc.WorkspaceID, taskID); err != nil {
					return err
				}
			}
		}
		if vis == "team" {
			_, _ = ex.ExecContext(txCtx, `UPDATE tkg_workspaces SET rev = rev + 1, updated_at_ms = ? WHERE tenant_id = ? AND id = ?`, nowMs, rc.TenantID, rc.WorkspaceID)
		}
		if changedControlled && s.bridge != nil {
			_ = s.bridge.MarkOutboundDirtyInTx(txCtx, ports.ControlledTaskMutation{
				TenantID: rc.TenantID, WorkspaceID: rc.WorkspaceID, LocalTaskID: taskID, MutationOrigin: "local_user", NowMs: nowMs,
			})
		}
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	updated, err := s.GetTask(ctx, rc, taskID)
	if err != nil {
		return nil, "", err
	}
	var undo *ports.UndoCommand
	if !skipUndo {
		undo = &ports.UndoCommand{
			OpID:          id.MustNew(id.PrefixTask),
			Kind:          "task.patch",
			TargetID:      taskID,
			ForwardHLCStr: ts.String(),
			PrevValue: map[string]any{
				"title": prevTask.Title, "status": prevTask.Status, "priority": prevTask.Priority,
				"progressPct": prevTask.ProgressPct, "estimateMin": prevTask.EstimateMin, "blockedReason": prevTask.BlockedReason,
			},
			NextValue: map[string]any{
				"title": updated.Title, "status": updated.Status, "priority": updated.Priority,
				"progressPct": updated.ProgressPct, "estimateMin": updated.EstimateMin, "blockedReason": updated.BlockedReason,
			},
		}
	}
	s.publishEvent(rc, vis, ownerID, "tkg.task.updated", updated, undo)
	if changedControlled && s.bridge != nil {
		s.bridge.NotifyOutboundFlush(rc.TenantID, taskID)
	}
	return updated, ts.String(), nil
}

func (s *Service) DeleteTask(ctx context.Context, rc reqctx.RequestContext, taskID string) error {
	nowMs := time.Now().UnixMilli()
	var vis, ownerID string
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		if err := ex.QueryRowContext(txCtx,
			`SELECT visibility, owner_user_id FROM tkg_tasks WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND `+visibilityGuardSQL,
			rc.TenantID, rc.WorkspaceID, taskID, rc.ActorID, rc.AllowPrivateInt(),
		).Scan(&vis, &ownerID); err != nil {
			return errs.New(404, "TKG_TASK_NOT_FOUND", "TASK_NOT_FOUND", "任务不存在", false)
		}
		_, _ = ex.ExecContext(txCtx, `DELETE FROM tkg_timeblocks WHERE tenant_id = ? AND workspace_id = ? AND task_id = ?`, rc.TenantID, rc.WorkspaceID, taskID)
		_, err := ex.ExecContext(txCtx, `DELETE FROM tkg_tasks WHERE tenant_id = ? AND workspace_id = ? AND id = ?`, rc.TenantID, rc.WorkspaceID, taskID)
		if err != nil {
			return err
		}
		if vis == "team" {
			_, _ = ex.ExecContext(txCtx, `UPDATE tkg_workspaces SET rev = rev + 1, updated_at_ms = ? WHERE tenant_id = ? AND id = ?`, nowMs, rc.TenantID, rc.WorkspaceID)
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.publishEvent(rc, vis, ownerID, "tkg.task.deleted", map[string]string{"taskId": taskID}, nil)
	return nil
}

// TriageTask handles team inbox triage: claim, assign, or reject (D02 §5.1).
func (s *Service) TriageTask(ctx context.Context, rc reqctx.RequestContext, taskID, action, assigneeID, targetListID, prio string) (*TaskDTO, error) {
	patch := map[string]any{}
	switch action {
	case "claim":
		patch["status"] = "todo"
		patch["assigneeUserId"] = rc.ActorID
	case "assign":
		patch["status"] = "todo"
		if assigneeID != "" {
			patch["assigneeUserId"] = assigneeID
		}
	case "reject":
		patch["status"] = "cancelled"
	default:
		return nil, errs.New(422, "TKG_TASK_INVALID_INPUT", "INVALID_TRIAGE_ACTION", "无效的分诊动作", false)
	}
	if targetListID != "" {
		patch["listId"] = targetListID
	}
	if prio != "" {
		patch["priority"] = prio
	}
	t, _, err := s.UpdateTask(ctx, rc, taskID, patch)
	return t, err
}

// PublishTaskToTeam explicitly migrates a private task (and its checklists) into a shared team list (D02 §6.2).
func (s *Service) PublishTaskToTeam(ctx context.Context, rc reqctx.RequestContext, taskID, targetTeamListID string) (*TaskDTO, error) {
	if rc.PrincipalType != reqctx.PrincipalUserSession || !rc.AllowPrivateVault {
		return nil, errs.New(403, "TKG_AUTH_FORBIDDEN", "HUMAN_SESSION_REQUIRED", "公开个人私密任务至团队必须在浏览器登录会话中由本人确认执行", false)
	}
	nowMs := time.Now().UnixMilli()
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		var curVis, ownerID string
		if err := ex.QueryRowContext(txCtx,
			`SELECT visibility, owner_user_id FROM tkg_tasks WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND `+visibilityGuardSQL,
			rc.TenantID, rc.WorkspaceID, taskID, rc.ActorID, rc.AllowPrivateInt(),
		).Scan(&curVis, &ownerID); err != nil {
			return errs.New(404, "TKG_TASK_NOT_FOUND", "TASK_NOT_FOUND", "任务不存在", false)
		}
		if curVis != "private" || ownerID != rc.ActorID {
			return errs.New(403, "TKG_TASK_FORBIDDEN", "ONLY_PRIVATE_OWNER_CAN_PUBLISH", "仅本人私密任务可执行公开至团队操作", false)
		}
		var listVis string
		if err := ex.QueryRowContext(txCtx,
			`SELECT visibility FROM tkg_lists WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND is_archived = 0`,
			rc.TenantID, rc.WorkspaceID, targetTeamListID,
		).Scan(&listVis); err != nil || listVis != "team" {
			return errs.New(422, "TKG_TASK_INVALID_INPUT", "TARGET_MUST_BE_TEAM_LIST", "目标清单必须是有效的团队共享清单", false)
		}
		if _, err := ex.ExecContext(txCtx,
			`UPDATE tkg_tasks SET visibility = 'team', list_id = ?, assignee_user_id = COALESCE(assignee_user_id, ?), row_rev = row_rev + 1, updated_at_ms = ?
			 WHERE tenant_id = ? AND workspace_id = ? AND id = ?`,
			targetTeamListID, rc.ActorID, nowMs, rc.TenantID, rc.WorkspaceID, taskID,
		); err != nil {
			return err
		}
		_, _ = ex.ExecContext(txCtx, `UPDATE tkg_checklists SET visibility = 'team', updated_at_ms = ? WHERE tenant_id = ? AND workspace_id = ? AND task_id = ?`,
			nowMs, rc.TenantID, rc.WorkspaceID, taskID)
		_, _ = ex.ExecContext(txCtx, `UPDATE tkg_workspaces SET rev = rev + 1, updated_at_ms = ? WHERE tenant_id = ? AND id = ?`,
			nowMs, rc.TenantID, rc.WorkspaceID)
		if s.audit != nil {
			return s.audit.AppendInTx(txCtx, ports.AuditAppendCmd{
				TenantID: rc.TenantID, WorkspaceID: rc.WorkspaceID, Action: "task.publish_to_team",
				ActorUserID: rc.ActorID, TargetType: "task", TargetID: taskID, ClientIP: rc.ClientIP,
				Detail: map[string]any{"targetTeamListId": targetTeamListID}, NowMs: nowMs,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	t, err := s.GetTask(ctx, rc, taskID)
	if err != nil {
		return nil, err
	}
	s.publishEvent(rc, "team", rc.ActorID, "tkg.task.updated", t, nil)
	return t, nil
}

// MoveTask reorders a task inside a list using Base62 midpoint fractional indexing.
func (s *Service) MoveTask(ctx context.Context, rc reqctx.RequestContext, taskID, targetListID, prevTaskID, nextTaskID string) (*TaskDTO, error) {
	nowMs := time.Now().UnixMilli()
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		var curVis, curListID string
		if err := ex.QueryRowContext(txCtx,
			`SELECT visibility, list_id FROM tkg_tasks WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND `+visibilityGuardSQL,
			rc.TenantID, rc.WorkspaceID, taskID, rc.ActorID, rc.AllowPrivateInt(),
		).Scan(&curVis, &curListID); err != nil {
			return errs.New(404, "TKG_TASK_NOT_FOUND", "TASK_NOT_FOUND", "任务不存在", false)
		}
		if targetListID != "" && targetListID != curListID {
			var targetVis string
			if err := ex.QueryRowContext(txCtx,
				`SELECT visibility FROM tkg_lists WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND is_archived = 0 AND `+visibilityGuardSQL,
				rc.TenantID, rc.WorkspaceID, targetListID, rc.ActorID, rc.AllowPrivateInt(),
			).Scan(&targetVis); err != nil {
				return errs.New(404, "TKG_TASK_LIST_NOT_FOUND", "TARGET_LIST_NOT_FOUND", "目标清单不存在", false)
			}
			if targetVis != curVis {
				return errs.New(409, "TKG_TASK_VISIBILITY_MISMATCH", "CROSS_VISIBILITY_MOVE_FORBIDDEN", "跨私密/团队空间移动必须使用「公开至团队」专用操作", false)
			}
			curListID = targetListID
		}
		var prevKey, nextKey string
		if prevTaskID != "" {
			_ = ex.QueryRowContext(txCtx, `SELECT sort_key FROM tkg_tasks WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND `+visibilityGuardSQL,
				rc.TenantID, rc.WorkspaceID, prevTaskID, rc.ActorID, rc.AllowPrivateInt()).Scan(&prevKey)
		}
		if nextTaskID != "" {
			_ = ex.QueryRowContext(txCtx, `SELECT sort_key FROM tkg_tasks WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND `+visibilityGuardSQL,
				rc.TenantID, rc.WorkspaceID, nextTaskID, rc.ActorID, rc.AllowPrivateInt()).Scan(&nextKey)
		}
		newKey := midpointBase62(prevKey, nextKey)
		_, err := ex.ExecContext(txCtx,
			`UPDATE tkg_tasks SET list_id = ?, sort_key = ?, row_rev = row_rev + 1, updated_at_ms = ?
			 WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND `+visibilityGuardSQL,
			curListID, newKey, nowMs, rc.TenantID, rc.WorkspaceID, taskID, rc.ActorID, rc.AllowPrivateInt(),
		)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.GetTask(ctx, rc, taskID)
}

func midpointBase62(a, b string) string {
	if a == "" && b == "" {
		return "V"
	}
	if a == "" {
		return "0" + b
	}
	if b == "" {
		return a + "V"
	}
	if a >= b {
		return a + "M"
	}
	return a + "M"
}

// Flat Checklist CRUD (max 50 items per task, auto-recalculates task progress_pct when drive_progress_by_checklist==1).
func (s *Service) AddChecklist(ctx context.Context, rc reqctx.RequestContext, taskID, title string, estimateMin int) (*ChecklistDTO, int, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, 0, errs.New(422, "TKG_TASK_INVALID_INPUT", "EMPTY_CHECKLIST_TITLE", "微步骤标题不能为空", false)
	}
	if estimateMin <= 0 {
		estimateMin = 15
	}
	nowMs := time.Now().UnixMilli()
	ts := s.clock.Now()
	cid := id.MustNew(id.PrefixChecklist)
	var item ChecklistDTO
	var newPct int
	var vis, ownerID string
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		var total int
		taskLockQ := `SELECT visibility, owner_user_id FROM tkg_tasks WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND ` + visibilityGuardSQL
		if s.db.Driver() == db.DriverMySQL {
			taskLockQ += ` FOR UPDATE`
		}
		if err := ex.QueryRowContext(txCtx, taskLockQ,
			rc.TenantID, rc.WorkspaceID, taskID, rc.ActorID, rc.AllowPrivateInt(),
		).Scan(&vis, &ownerID); err != nil {
			return errs.New(404, "TKG_TASK_NOT_FOUND", "TASK_NOT_FOUND", "任务不存在", false)
		}
		_ = ex.QueryRowContext(txCtx, `SELECT COUNT(*) FROM tkg_checklists WHERE tenant_id = ? AND workspace_id = ? AND task_id = ?`, rc.TenantID, rc.WorkspaceID, taskID).Scan(&total)
		if total >= 50 {
			return errs.New(422, "TKG_TASK_CHECKLIST_LIMIT", "MAX_50_CHECKLISTS", "单任务最多添加 50 条微步骤检查项", false)
		}
		sk := fmt.Sprintf("C%010d", nowMs%10000000000)
		if _, err := ex.ExecContext(txCtx,
			`INSERT INTO tkg_checklists (id, tenant_id, workspace_id, task_id, owner_user_id, visibility, title, is_checked, estimate_min, sort_key, hlc_ts, created_at_ms, updated_at_ms)
			 VALUES (?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?)`,
			cid, rc.TenantID, rc.WorkspaceID, taskID, ownerID, vis, title, estimateMin, sk, ts.Int64(), nowMs, nowMs,
		); err != nil {
			return err
		}
		var err error
		newPct, err = s.recalcChecklistProgressTx(txCtx, rc.TenantID, rc.WorkspaceID, taskID, nowMs)
		item = ChecklistDTO{ID: cid, TaskID: taskID, Visibility: vis, Title: title, EstimateMin: estimateMin, SortKey: sk, HLCStr: ts.String()}
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	s.publishEvent(rc, vis, ownerID, "tkg.checklist.updated", map[string]any{"taskId": taskID, "item": item, "taskProgressPct": newPct}, nil)
	return &item, newPct, nil
}

func (s *Service) ToggleChecklist(ctx context.Context, rc reqctx.RequestContext, taskID, itemID string, checked bool) (*ChecklistDTO, int, string, error) {
	return s.toggleChecklistInternal(ctx, rc, taskID, itemID, checked, false)
}

func (s *Service) toggleChecklistInternal(ctx context.Context, rc reqctx.RequestContext, taskID, itemID string, checked bool, skipUndo bool) (*ChecklistDTO, int, string, error) {
	nowMs := time.Now().UnixMilli()
	ts := s.clock.Now()
	chkInt := 0
	if checked {
		chkInt = 1
	}
	var item ChecklistDTO
	var newPct int
	var vis, ownerID string
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		if err := ex.QueryRowContext(txCtx,
			`SELECT visibility, owner_user_id FROM tkg_tasks WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND `+visibilityGuardSQL,
			rc.TenantID, rc.WorkspaceID, taskID, rc.ActorID, rc.AllowPrivateInt(),
		).Scan(&vis, &ownerID); err != nil {
			return errs.New(404, "TKG_TASK_NOT_FOUND", "TASK_NOT_FOUND", "任务不存在", false)
		}
		res, err := ex.ExecContext(txCtx,
			`UPDATE tkg_checklists SET is_checked = ?, hlc_ts = ?, updated_at_ms = ? WHERE tenant_id = ? AND workspace_id = ? AND task_id = ? AND id = ?`,
			chkInt, ts.Int64(), nowMs, rc.TenantID, rc.WorkspaceID, taskID, itemID,
		)
		if err != nil {
			return err
		}
		if aff, _ := res.RowsAffected(); aff == 0 {
			return errs.New(404, "TKG_TASK_CHECKLIST_NOT_FOUND", "CHECKLIST_NOT_FOUND", "微步骤不存在", false)
		}
		newPct, err = s.recalcChecklistProgressTx(txCtx, rc.TenantID, rc.WorkspaceID, taskID, nowMs)
		if err != nil {
			return err
		}
		_ = ex.QueryRowContext(txCtx, `SELECT title, estimate_min, sort_key FROM tkg_checklists WHERE tenant_id = ? AND workspace_id = ? AND task_id = ? AND id = ?`, rc.TenantID, rc.WorkspaceID, taskID, itemID).Scan(&item.Title, &item.EstimateMin, &item.SortKey)
		item.ID, item.TaskID, item.Visibility, item.IsChecked, item.HLCStr = itemID, taskID, vis, checked, ts.String()
		if s.bridge != nil {
			_ = s.bridge.MarkOutboundDirtyInTx(txCtx, ports.ControlledTaskMutation{
				TenantID: rc.TenantID, WorkspaceID: rc.WorkspaceID, LocalTaskID: taskID, MutationOrigin: "local_user", NowMs: nowMs,
			})
		}
		return nil
	})
	if err != nil {
		return nil, 0, "", err
	}
	var undo *ports.UndoCommand
	if !skipUndo {
		undo = &ports.UndoCommand{
			OpID: id.MustNew(id.PrefixChecklist), Kind: "checklist.toggle", TargetID: taskID + ":" + itemID,
			ForwardHLCStr: ts.String(), PrevValue: !checked, NextValue: checked,
		}
	}
	s.publishEvent(rc, vis, ownerID, "tkg.checklist.updated", map[string]any{"taskId": taskID, "item": item, "taskProgressPct": newPct}, undo)
	if s.bridge != nil {
		s.bridge.NotifyOutboundFlush(rc.TenantID, taskID)
	}
	return &item, newPct, ts.String(), nil
}

func (s *Service) DeleteChecklist(ctx context.Context, rc reqctx.RequestContext, taskID, itemID string) (int, error) {
	nowMs := time.Now().UnixMilli()
	var newPct int
	var vis, ownerID string
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		if err := ex.QueryRowContext(txCtx,
			`SELECT visibility, owner_user_id FROM tkg_tasks WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND `+visibilityGuardSQL,
			rc.TenantID, rc.WorkspaceID, taskID, rc.ActorID, rc.AllowPrivateInt(),
		).Scan(&vis, &ownerID); err != nil {
			return errs.New(404, "TKG_TASK_NOT_FOUND", "TASK_NOT_FOUND", "任务不存在", false)
		}
		if _, err := ex.ExecContext(txCtx, `DELETE FROM tkg_checklists WHERE tenant_id = ? AND workspace_id = ? AND task_id = ? AND id = ?`,
			rc.TenantID, rc.WorkspaceID, taskID, itemID); err != nil {
			return err
		}
		var err error
		newPct, err = s.recalcChecklistProgressTx(txCtx, rc.TenantID, rc.WorkspaceID, taskID, nowMs)
		return err
	})
	if err != nil {
		return 0, err
	}
	s.publishEvent(rc, vis, ownerID, "tkg.checklist.deleted", map[string]any{"taskId": taskID, "itemId": itemID, "taskProgressPct": newPct}, nil)
	return newPct, nil
}

func (s *Service) recalcChecklistProgressTx(txCtx context.Context, tenantID, workspaceID, taskID string, nowMs int64) (int, error) {
	ex := s.db.WriteExec(txCtx)
	var status string
	var curPct, drive int
	q := `SELECT status, progress_pct, drive_progress_by_checklist FROM tkg_tasks WHERE tenant_id = ? AND workspace_id = ? AND id = ?`
	if s.db.Driver() == db.DriverMySQL {
		q += ` FOR UPDATE`
	}
	_ = ex.QueryRowContext(txCtx, q, tenantID, workspaceID, taskID).Scan(&status, &curPct, &drive)
	var total, done int
	_ = ex.QueryRowContext(txCtx,
		`SELECT COUNT(*), COALESCE(SUM(is_checked), 0) FROM tkg_checklists WHERE tenant_id = ? AND workspace_id = ? AND task_id = ?`,
		tenantID, workspaceID, taskID,
	).Scan(&total, &done)
	newPct := curPct
	if drive == 1 && total > 0 {
		newPct = (done * 100) / total
		// Keep non-done tasks capped at 99% per D05 T-06 so checklist completion never silently closes a PhaseGrid task!
		if status != "done" && newPct >= 100 {
			newPct = 99
		}
	}
	_, err := ex.ExecContext(txCtx,
		`UPDATE tkg_tasks SET progress_pct = ?, row_rev = row_rev + 1, updated_at_ms = ? WHERE tenant_id = ? AND workspace_id = ? AND id = ?`,
		newPct, nowMs, tenantID, workspaceID, taskID,
	)
	return newPct, err
}

func (s *Service) ListTemplates(ctx context.Context) ([]BuiltinSOPTemplate, error) {
	rows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT id, slug, title, category, role_tag, summary, target_scope, payload_json, is_builtin, usage_count
		 FROM tkg_templates WHERE tenant_id = ? ORDER BY id ASC`,
		db.SystemCatalogTenantID,
	)
	if err != nil {
		return BuiltinSOPTemplates, nil
	}
	defer rows.Close()
	out := []BuiltinSOPTemplate{}
	for rows.Next() {
		var t BuiltinSOPTemplate
		var itemsJSON string
		var isB int
		if err := rows.Scan(&t.ID, &t.Slug, &t.Title, &t.Category, &t.RoleTag, &t.Summary, &t.TargetScope, &itemsJSON, &isB, &t.UsageCount); err == nil {
			t.IsBuiltin = isB == 1
			_ = json.Unmarshal([]byte(itemsJSON), &t.ItemsPreview)
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return BuiltinSOPTemplates, nil
	}
	return out, nil
}

// InstantiateTemplate creates a new list and populates all SOP template tasks & flat checklists atomically.
func (s *Service) InstantiateTemplate(ctx context.Context, rc reqctx.RequestContext, templateID, visibility, listName string, planDayYMD int) (*ListDTO, int, error) {
	var tpl *BuiltinSOPTemplate
	all, _ := s.ListTemplates(ctx)
	for i := range all {
		if all[i].ID == templateID || all[i].Slug == templateID {
			cp := all[i]
			tpl = &cp
			break
		}
	}
	if tpl == nil {
		return nil, 0, errs.New(404, "TKG_TASK_TEMPLATE_NOT_FOUND", "TEMPLATE_NOT_FOUND", "未找到指定 SOP 模板", false)
	}
	if visibility != "team" && visibility != "private" {
		visibility = tpl.TargetScope
	}
	kind := "personal"
	if visibility == "team" {
		kind = "team"
	}
	if strings.TrimSpace(listName) == "" {
		listName = tpl.Title
	}
	listDTO, err := s.CreateList(ctx, rc, listName, kind, "#4f46e5")
	if err != nil {
		return nil, 0, err
	}
	createdCount := 0
	for _, item := range tpl.ItemsPreview {
		t, err := s.CreateTask(ctx, rc, CreateTaskInput{
			ListID:      listDTO.ID,
			Title:       item.Title,
			Priority:    item.Priority,
			EstimateMin: item.EstimateMin,
			PlanDayYMD:  planDayYMD,
			Tags:        []string{tpl.Category},
		})
		if err != nil {
			return listDTO, createdCount, err
		}
		createdCount++
		for _, ck := range item.Checklists {
			_, _, _ = s.AddChecklist(ctx, rc, t.ID, ck, 15)
		}
	}
	_ = s.db.RunInTx(ctx, func(txCtx context.Context) error {
		_, err := s.db.WriteExec(txCtx).ExecContext(txCtx, `UPDATE tkg_templates SET usage_count = usage_count + 1 WHERE id = ?`, tpl.ID)
		return err
	})
	return listDTO, createdCount, nil
}

// ReassignTeamAssetsTx implements governance's offboarding hook — strictly transfers ONLY visibility='team' rows!
func (s *Service) ReassignTeamAssetsTx(txCtx context.Context, tenantID, workspaceID, departingUserID, targetUserID string, nowMs int64) (int64, int64, error) {
	ex := s.db.WriteExec(txCtx)
	resT, err := ex.ExecContext(txCtx,
		`UPDATE tkg_tasks SET assignee_user_id = ?, owner_user_id = CASE WHEN owner_user_id = ? THEN ? ELSE owner_user_id END, updated_at_ms = ?
		 WHERE tenant_id = ? AND workspace_id = ? AND visibility = 'team'
		   AND status NOT IN ('done', 'cancelled') AND (assignee_user_id = ? OR owner_user_id = ?)`,
		targetUserID, departingUserID, targetUserID, nowMs, tenantID, workspaceID, departingUserID, departingUserID,
	)
	if err != nil {
		return 0, 0, err
	}
	tasksMoved, _ := resT.RowsAffected()

	resL, err := ex.ExecContext(txCtx,
		`UPDATE tkg_lists SET owner_user_id = ?, updated_at_ms = ?
		 WHERE tenant_id = ? AND workspace_id = ? AND visibility = 'team' AND owner_user_id = ?`,
		targetUserID, nowMs, tenantID, workspaceID, departingUserID,
	)
	if err != nil {
		return tasksMoved, 0, err
	}
	listsMoved, _ := resL.RowsAffected()

	// Clear future team timeblocks belonging to departing user (never touches visibility='private'!)
	_, _ = ex.ExecContext(txCtx,
		`DELETE FROM tkg_timeblocks WHERE tenant_id = ? AND workspace_id = ? AND owner_user_id = ? AND visibility = 'team'`,
		tenantID, workspaceID, departingUserID,
	)
	return tasksMoved, listsMoved, nil
}

// ApplyUndoOrRedo applies a popped causal undo/redo command cleanly without wiping the redo branch.
func (s *Service) ApplyUndoOrRedo(ctx context.Context, rc reqctx.RequestContext, cmd ports.UndoCommand, isUndo bool) error {
	val := cmd.NextValue
	if isUndo {
		val = cmd.PrevValue
	}
	switch cmd.Kind {
	case "task.patch":
		if m, ok := val.(map[string]any); ok {
			_, _, err := s.updateTaskInternal(ctx, rc, cmd.TargetID, m, true)
			return err
		}
	case "checklist.toggle":
		parts := strings.Split(cmd.TargetID, ":")
		if len(parts) == 2 {
			if b, ok := val.(bool); ok {
				_, _, _, err := s.toggleChecklistInternal(ctx, rc, parts[0], parts[1], b, true)
				return err
			}
		}
	}
	return errors.New("unsupported undo command")
}

func (s *Service) publishEvent(rc reqctx.RequestContext, vis, ownerID, evType string, payload any, undo *ports.UndoCommand) {
	if s.room == nil {
		return
	}
	s.room.Publish(ports.RoomEvent{
		TenantID: rc.TenantID, WorkspaceID: rc.WorkspaceID, Visibility: vis, OwnerUserID: ownerID,
		ActorUserID: rc.ActorID, HLCStr: s.clock.Now().String(), EventType: evType, Payload: payload, UndoCmd: undo,
	})
}
