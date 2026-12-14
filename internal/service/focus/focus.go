package focus

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"taskgrid/internal/domain/sched"
	"taskgrid/internal/platform/crypto"
	"taskgrid/internal/platform/db"
	"taskgrid/internal/platform/errs"
	"taskgrid/internal/platform/hlc"
	"taskgrid/internal/platform/id"
	"taskgrid/internal/platform/ports"
	"taskgrid/internal/platform/reqctx"
	"taskgrid/internal/service/codec"
	"taskgrid/internal/service/task"
)

const visibilityGuardSQL = `(visibility = 'team' OR (visibility = 'private' AND owner_user_id = ? AND ? = 1))`

type TimeblockDTO struct {
	ID          string  `json:"id"`
	WorkspaceID string  `json:"workspaceId"`
	OwnerUserID string  `json:"ownerUserId"`
	TaskID      *string `json:"taskId"`
	BlockKind   string  `json:"blockKind"`
	Visibility  string  `json:"visibility"`
	Title       string  `json:"title"`
	DayYMD      int     `json:"dayYmd"`
	StartTick   int16   `json:"startTick"`
	EndTick     int16   `json:"endTick"`
	ColorHex    string  `json:"colorHex"`
	IsLocked    bool    `json:"isLocked"`
	HLCStr      string  `json:"hlcStr"`
}

type ICalFeedDTO struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	TokenPrefix     string `json:"tokenPrefix"`
	IncludePrivate  bool   `json:"includePrivate"`
	PrivateMaskMode string `json:"privateMaskMode"`
	FeedStatus      string `json:"feedStatus"`
	CreatedAtMs     int64  `json:"createdAtMs"`
	PlainFeedURL    string `json:"plainFeedUrl,omitempty"`
}

// ColumnarSnapshotDTO matches D04 §5.1.2 & web/src/api.ts unpackColumnarSnapshot 1:1!
type ColumnarSnapshotDTO struct {
	SchemaVer        int                       `json:"schemaVer"`
	WorkspaceID      string                    `json:"workspaceId"`
	TeamRev          int64                     `json:"teamRev"`
	ServerHLC        string                    `json:"serverHlc"`
	BaseEpochSec     int64                     `json:"baseEpochSec"`
	DailyCapacityMin int                       `json:"dailyCapacityMin"`
	TodayYMD         int                       `json:"todayYmd"`
	Strings          []string                  `json:"strings"`
	Lists            []task.ListDTO            `json:"lists"`
	Members          []ports.MemberDTO         `json:"members"`
	PGBadges         []ports.PhaseGridBadgeInfo `json:"pgBadges"`
	Tasks            ColumnarTableDTO          `json:"tasks"`
	Timeblocks       ColumnarTableDTO          `json:"timeblocks"`
}

type ColumnarTableDTO struct {
	Columns []string `json:"columns"`
	Rows    [][]any  `json:"rows"`
}

type Service struct {
	db           *db.DB
	clock        *hlc.Clock
	auth         ports.Authenticator
	quota        ports.QuotaGuard
	audit        ports.AuditLogger
	room         ports.RoomBroadcaster
	bridge       ports.PhaseGridBridge
	tasks        *task.Service
	publicOrigin string
}

func NewService(database *db.DB, clk *hlc.Clock, auth ports.Authenticator, quota ports.QuotaGuard, audit ports.AuditLogger, room ports.RoomBroadcaster, taskSvc *task.Service, publicOrigin string) *Service {
	return &Service{
		db: database, clock: clk, auth: auth, quota: quota, audit: audit, room: room, tasks: taskSvc, publicOrigin: strings.TrimRight(publicOrigin, "/"),
	}
}

func (s *Service) SetPhaseGridBridge(b ports.PhaseGridBridge) {
	s.bridge = b
}

func todayYMDInCST() int {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Now().In(loc)
	return now.Year()*10000 + int(now.Month())*100 + now.Day()
}

// BuildColumnarSnapshot constructs the compact string-interned columnar workbench payload (D04 §5.1.2).
func (s *Service) BuildColumnarSnapshot(ctx context.Context, rc reqctx.RequestContext) (*ColumnarSnapshotDTO, error) {
	meta, err := s.auth.GetWorkspaceMeta(ctx, rc.TenantID, rc.WorkspaceID)
	if err != nil {
		return nil, err
	}
	lists, err := s.tasks.ListLists(ctx, rc)
	if err != nil {
		return nil, err
	}
	members, err := s.auth.ListWorkspaceMembers(ctx, rc.TenantID, rc.WorkspaceID)
	if err != nil {
		return nil, err
	}

	strIdxMap := map[string]int{}
	stringsPool := make([]string, 0, 64)
	intern := func(v string) int {
		if v == "" {
			return -1
		}
		if idx, ok := strIdxMap[v]; ok {
			return idx
		}
		idx := len(stringsPool)
		stringsPool = append(stringsPool, v)
		strIdxMap[v] = idx
		return idx
	}

	// Preload checklists for visible tasks
	ckRows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT id, task_id, visibility, title, is_checked, estimate_min, sort_key, hlc_ts
		 FROM tkg_checklists WHERE tenant_id = ? AND workspace_id = ? AND `+visibilityGuardSQL+`
		 ORDER BY sort_key ASC, created_at_ms ASC`,
		rc.TenantID, rc.WorkspaceID, rc.ActorID, rc.AllowPrivateInt(),
	)
	ckByTask := map[string][]task.ChecklistDTO{}
	if err == nil {
		defer ckRows.Close()
		for ckRows.Next() {
			var c task.ChecklistDTO
			var chk int
			var ts int64
			if err := ckRows.Scan(&c.ID, &c.TaskID, &c.Visibility, &c.Title, &chk, &c.EstimateMin, &c.SortKey, &ts); err == nil {
				c.IsChecked = chk == 1
				c.HLCStr = hlc.Timestamp(ts).String()
				ckByTask[c.TaskID] = append(ckByTask[c.TaskID], c)
			}
		}
	}

	// Query visible tasks
	tRows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT id, list_id, owner_user_id, assignee_user_id, visibility, title, notes_md, status, priority,
		        progress_pct, drive_progress_by_checklist, estimate_min, min_chunk_min, actual_focus_min,
		        plan_day_ymd, due_at_ms, due_tick, completed_at_ms, blocked_reason, tags_json, sort_key, hlc_ts, remote_readonly_state
		 FROM tkg_tasks
		 WHERE tenant_id = ? AND workspace_id = ? AND `+visibilityGuardSQL+`
		 ORDER BY sort_key ASC, created_at_ms DESC LIMIT 2000`,
		rc.TenantID, rc.WorkspaceID, rc.ActorID, rc.AllowPrivateInt(),
	)
	if err != nil {
		return nil, err
	}
	defer tRows.Close()

	type rawTaskRow struct {
		id, listID, ownerID, assigneeID, vis, title, notes, status, prio, blocked, tagsJSON, sortKey, readonlyState string
		pct, driveChk, est, minChunk, focus, planDay, dueTick                                                       int
		dueAt, compAt, hlcTs                                                                                        int64
		hasDue, hasComp                                                                                             bool
	}
	var rawTasks []rawTaskRow
	var taskIDs []string
	for tRows.Next() {
		var rt rawTaskRow
		var ass sql.NullString
		var pd, due, comp sql.NullInt64
		if err := tRows.Scan(&rt.id, &rt.listID, &rt.ownerID, &ass, &rt.vis, &rt.title, &rt.notes, &rt.status, &rt.prio,
			&rt.pct, &rt.driveChk, &rt.est, &rt.minChunk, &rt.focus, &pd, &due, &rt.dueTick, &comp, &rt.blocked, &rt.tagsJSON, &rt.sortKey, &rt.hlcTs, &rt.readonlyState); err == nil {
			rt.assigneeID = ass.String
			if pd.Valid {
				rt.planDay = int(pd.Int64)
			}
			if due.Valid {
				rt.dueAt, rt.hasDue = due.Int64, true
			}
			if comp.Valid {
				rt.compAt, rt.hasComp = comp.Int64, true
			}
			rawTasks = append(rawTasks, rt)
			taskIDs = append(taskIDs, rt.id)
		}
	}

	pgBadges := []ports.PhaseGridBadgeInfo{}
	pgIdxByTask := map[string]int{}
	if s.bridge != nil && len(taskIDs) > 0 {
		if links, err := s.bridge.GetActiveTaskLinksByIDs(ctx, rc, taskIDs); err == nil {
			for tid, info := range links {
				pgIdxByTask[tid] = len(pgBadges)
				pgBadges = append(pgBadges, info)
			}
		}
	}

	baseEpochSec := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	statusCode := func(st string) int {
		switch st {
		case "triage":
			return 0
		case "todo":
			return 1
		case "doing":
			return 2
		case "blocked":
			return 3
		case "done":
			return 4
		case "cancelled":
			return 5
		default:
			return 1
		}
	}
	prioCode := func(p string) int {
		switch p {
		case "p0":
			return 0
		case "p1":
			return 1
		case "p2":
			return 2
		default:
			return 3
		}
	}
	visCode := func(v string) int {
		if v == "team" {
			return 1
		}
		return 0
	}

	taskCols := []string{
		"idSuffix", "listIdx", "ownerIdx", "assigneeIdx", "visCode", "title", "notesMd",
		"statusCode", "prioCode", "pct", "drivePct", "estMin", "minChunk", "focusMin",
		"planDayYmd", "dueSecOff", "dueTick", "compSecOff", "blockedReason", "tagIdxs",
		"sortKey", "hlcStr", "readonlyState", "checklists", "pgBadgeIdx",
	}
	taskRows := make([][]any, 0, len(rawTasks))
	for _, rt := range rawTasks {
		var tags []string
		_ = json.Unmarshal([]byte(rt.tagsJSON), &tags)
		tIdxs := make([]int, 0, len(tags))
		for _, tg := range tags {
			tIdxs = append(tIdxs, intern(tg))
		}
		var dueOff, compOff int64
		if rt.hasDue {
			dueOff = rt.dueAt/1000 - baseEpochSec
		}
		if rt.hasComp {
			compOff = rt.compAt/1000 - baseEpochSec
		}
		pgIdx, okPG := pgIdxByTask[rt.id]
		if !okPG {
			pgIdx = -1
		}
		cks := ckByTask[rt.id]
		if cks == nil {
			cks = []task.ChecklistDTO{}
		}
		taskRows = append(taskRows, []any{
			strings.TrimPrefix(rt.id, "tki_"),
			intern(rt.listID),
			intern(rt.ownerID),
			intern(rt.assigneeID),
			visCode(rt.vis),
			rt.title,
			rt.notes,
			statusCode(rt.status),
			prioCode(rt.prio),
			rt.pct,
			rt.driveChk == 1,
			rt.est,
			rt.minChunk,
			rt.focus,
			rt.planDay,
			dueOff,
			rt.dueTick,
			compOff,
			rt.blocked,
			tIdxs,
			rt.sortKey,
			hlc.Timestamp(rt.hlcTs).String(),
			rt.readonlyState,
			cks,
			pgIdx,
		})
	}

	// Query visible timeblocks
	bRows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT id, owner_user_id, task_id, block_kind, visibility, title, day_ymd, start_tick, end_tick, color_hex, is_locked, hlc_ts
		 FROM tkg_timeblocks
		 WHERE tenant_id = ? AND workspace_id = ? AND `+visibilityGuardSQL+`
		 ORDER BY day_ymd ASC, start_tick ASC LIMIT 2000`,
		rc.TenantID, rc.WorkspaceID, rc.ActorID, rc.AllowPrivateInt(),
	)
	if err != nil {
		return nil, err
	}
	defer bRows.Close()

	kindCode := func(k string) int {
		switch k {
		case "fixed_event":
			return 1
		case "focus_buffer":
			return 2
		default:
			return 0
		}
	}
	tbCols := []string{"idSuffix", "ownerIdx", "taskIdx", "kindCode", "visCode", "title", "dayYmd", "startTick", "endTick", "colorHex", "locked", "hlcStr"}
	tbRows := [][]any{}
	for bRows.Next() {
		var bid, ownerID, bkind, vis, title, color string
		var tid sql.NullString
		var dayYMD, st, et, locked int
		var ts int64
		if err := bRows.Scan(&bid, &ownerID, &tid, &bkind, &vis, &title, &dayYMD, &st, &et, &color, &locked, &ts); err == nil {
			tbRows = append(tbRows, []any{
				strings.TrimPrefix(bid, "tbk_"),
				intern(ownerID),
				intern(tid.String),
				kindCode(bkind),
				visCode(vis),
				title,
				dayYMD,
				st,
				et,
				color,
				locked == 1,
				hlc.Timestamp(ts).String(),
			})
		}
	}

	return &ColumnarSnapshotDTO{
		SchemaVer:        1,
		WorkspaceID:      rc.WorkspaceID,
		TeamRev:          meta.Rev,
		ServerHLC:        s.clock.Now().String(),
		BaseEpochSec:     baseEpochSec,
		DailyCapacityMin: meta.DailyCapacityMin,
		TodayYMD:         todayYMDInCST(),
		Strings:          stringsPool,
		Lists:            lists,
		Members:          members,
		PGBadges:         pgBadges,
		Tasks:            ColumnarTableDTO{Columns: taskCols, Rows: taskRows},
		Timeblocks:       ColumnarTableDTO{Columns: tbCols, Rows: tbRows},
	}, nil
}

// CreateTimeblock creates a 15-minute slot block on the calendar timeline (D03 §5).
func (s *Service) CreateTimeblock(ctx context.Context, rc reqctx.RequestContext, taskID *string, bkind, vis, title string, dayYMD int, startTick, endTick int16, colorHex string) (*TimeblockDTO, error) {
	if startTick < 0 || endTick > 96 || startTick >= endTick {
		return nil, errs.New(422, "TKG_SCHED_INVALID_RANGE", "INVALID_TICK_RANGE", "时间块起止槽位必须在 0..96 且结束晚于开始", false)
	}
	if bkind != "task_exec" && bkind != "fixed_event" && bkind != "focus_buffer" {
		bkind = "task_exec"
	}
	if vis != "team" {
		vis = "private"
		if !rc.AllowPrivateVault {
			return nil, errs.New(403, "TKG_AUTH_FORBIDDEN", "PRIVATE_VAULT_DENIED", "当前凭证无权在个人私密空间创建时间块", false)
		}
	}
	if colorHex == "" {
		colorHex = "#4f46e5"
	}
	if dayYMD <= 0 {
		dayYMD = todayYMDInCST()
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = "专注行动块"
	}
	bid := id.MustNew(id.PrefixTimeblock)
	nowMs := time.Now().UnixMilli()
	ts := s.clock.Now()
	var tArg any
	if taskID != nil && *taskID != "" {
		var taskVis string
		if err := s.db.ReadExec(ctx).QueryRowContext(ctx,
			`SELECT visibility FROM tkg_tasks WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND `+visibilityGuardSQL,
			rc.TenantID, rc.WorkspaceID, *taskID, rc.ActorID, rc.AllowPrivateInt(),
		).Scan(&taskVis); err != nil {
			return nil, errs.New(404, "TKG_TASK_NOT_FOUND", "TASK_NOT_FOUND", "关联任务不存在或无权访问", false)
		}
		if taskVis == "private" && vis == "team" {
			return nil, errs.New(409, "TKG_TASK_VISIBILITY_MISMATCH", "PRIVATE_TASK_IN_TEAM_BLOCK", "个人私密任务不可挂载至团队共享时间块", false)
		}
		tArg = *taskID
	}
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		_, err := ex.ExecContext(txCtx,
			`INSERT INTO tkg_timeblocks
			 (id, tenant_id, workspace_id, owner_user_id, task_id, block_kind, visibility, title, day_ymd, start_tick, end_tick, color_hex, is_locked, hlc_ts, created_at_ms, updated_at_ms)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?)`,
			bid, rc.TenantID, rc.WorkspaceID, rc.ActorID, tArg, bkind, vis, title, dayYMD, startTick, endTick, colorHex, ts.Int64(), nowMs, nowMs,
		)
		return err
	})
	if err != nil {
		return nil, err
	}
	dto := &TimeblockDTO{
		ID: bid, WorkspaceID: rc.WorkspaceID, OwnerUserID: rc.ActorID, TaskID: taskID, BlockKind: bkind, Visibility: vis,
		Title: title, DayYMD: dayYMD, StartTick: startTick, EndTick: endTick, ColorHex: colorHex, HLCStr: ts.String(),
	}
	if s.room != nil {
		s.room.Publish(ports.RoomEvent{
			TenantID: rc.TenantID, WorkspaceID: rc.WorkspaceID, Visibility: vis, OwnerUserID: rc.ActorID,
			ActorUserID: rc.ActorID, HLCStr: ts.String(), EventType: "tkg.timeblock.created", Payload: dto,
		})
	}
	return dto, nil
}

// PatchTimeblock moves/resizes a 15m timeblock atomically (never touches PhaseGrid WBS dates per D05 T-08!).
func (s *Service) PatchTimeblock(ctx context.Context, rc reqctx.RequestContext, blockID string, dayYMD *int, startTick, endTick *int16, isLocked *bool, title *string) (*TimeblockDTO, string, error) {
	nowMs := time.Now().UnixMilli()
	ts := s.clock.Now()
	var cur TimeblockDTO
	var prevDay int
	var prevSt, prevEt int16

	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		var tid sql.NullString
		var lockedInt int
		if err := ex.QueryRowContext(txCtx,
			`SELECT id, workspace_id, owner_user_id, task_id, block_kind, visibility, title, day_ymd, start_tick, end_tick, color_hex, is_locked
			 FROM tkg_timeblocks WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND `+visibilityGuardSQL,
			rc.TenantID, rc.WorkspaceID, blockID, rc.ActorID, rc.AllowPrivateInt(),
		).Scan(&cur.ID, &cur.WorkspaceID, &cur.OwnerUserID, &tid, &cur.BlockKind, &cur.Visibility, &cur.Title, &cur.DayYMD, &cur.StartTick, &cur.EndTick, &cur.ColorHex, &lockedInt); err != nil {
			return errs.New(404, "TKG_SCHED_BLOCK_NOT_FOUND", "TIMEBLOCK_NOT_FOUND", "时间块不存在", false)
		}
		if tid.Valid && tid.String != "" {
			v := tid.String
			cur.TaskID = &v
		}
		cur.IsLocked = lockedInt == 1
		prevDay, prevSt, prevEt = cur.DayYMD, cur.StartTick, cur.EndTick

		if dayYMD != nil && *dayYMD > 0 {
			cur.DayYMD = *dayYMD
		}
		if startTick != nil {
			cur.StartTick = *startTick
		}
		if endTick != nil {
			cur.EndTick = *endTick
		}
		if cur.StartTick < 0 || cur.EndTick > 96 || cur.StartTick >= cur.EndTick {
			return errs.New(422, "TKG_SCHED_INVALID_RANGE", "INVALID_TICK_RANGE", "时间块范围不合法", false)
		}
		if isLocked != nil {
			cur.IsLocked = *isLocked
		}
		if title != nil && strings.TrimSpace(*title) != "" {
			cur.Title = strings.TrimSpace(*title)
		}
		lInt := 0
		if cur.IsLocked {
			lInt = 1
		}
		_, err := ex.ExecContext(txCtx,
			`UPDATE tkg_timeblocks SET title = ?, day_ymd = ?, start_tick = ?, end_tick = ?, is_locked = ?, hlc_ts = ?, updated_at_ms = ?
			 WHERE tenant_id = ? AND workspace_id = ? AND id = ?`,
			cur.Title, cur.DayYMD, cur.StartTick, cur.EndTick, lInt, ts.Int64(), nowMs, rc.TenantID, rc.WorkspaceID, blockID,
		)
		return err
	})
	if err != nil {
		return nil, "", err
	}
	cur.HLCStr = ts.String()
	if s.room != nil {
		s.room.Publish(ports.RoomEvent{
			TenantID: rc.TenantID, WorkspaceID: rc.WorkspaceID, Visibility: cur.Visibility, OwnerUserID: cur.OwnerUserID,
			ActorUserID: rc.ActorID, HLCStr: ts.String(), EventType: "tkg.timeblock.updated", Payload: &cur,
			UndoCmd: &ports.UndoCommand{
				OpID: id.MustNew(id.PrefixTimeblock), Kind: "timeblock.move", TargetID: blockID, ForwardHLCStr: ts.String(),
				PrevValue: map[string]any{"dayYmd": prevDay, "startTick": prevSt, "endTick": prevEt},
				NextValue: map[string]any{"dayYmd": cur.DayYMD, "startTick": cur.StartTick, "endTick": cur.EndTick},
			},
		})
	}
	return &cur, ts.String(), nil
}

func (s *Service) DeleteTimeblock(ctx context.Context, rc reqctx.RequestContext, blockID string) error {
	var vis, ownerID string
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		if err := ex.QueryRowContext(txCtx,
			`SELECT visibility, owner_user_id FROM tkg_timeblocks WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND `+visibilityGuardSQL,
			rc.TenantID, rc.WorkspaceID, blockID, rc.ActorID, rc.AllowPrivateInt(),
		).Scan(&vis, &ownerID); err != nil {
			return errs.New(404, "TKG_SCHED_BLOCK_NOT_FOUND", "TIMEBLOCK_NOT_FOUND", "时间块不存在", false)
		}
		_, err := ex.ExecContext(txCtx, `DELETE FROM tkg_timeblocks WHERE tenant_id = ? AND workspace_id = ? AND id = ?`, rc.TenantID, rc.WorkspaceID, blockID)
		return err
	})
	if err != nil {
		return err
	}
	if s.room != nil {
		s.room.Publish(ports.RoomEvent{
			TenantID: rc.TenantID, WorkspaceID: rc.WorkspaceID, Visibility: vis, OwnerUserID: ownerID,
			ActorUserID: rc.ActorID, HLCStr: s.clock.Now().String(), EventType: "tkg.timeblock.deleted", Payload: map[string]string{"blockId": blockID},
		})
	}
	return nil
}

type AutoSolveSpillDTO struct {
	TaskID         string `json:"taskId"`
	Title          string `json:"title"`
	UnscheduledMin int    `json:"unscheduledMin"`
	Reason         string `json:"reason"`
}

// AutoSolveTimeboxes invokes sched.SolveTimeboxes + independent VerifyTimeboxSchedule and optionally commits placed blocks.
func (s *Service) AutoSolveTimeboxes(ctx context.Context, rc reqctx.RequestContext, startYMD, horizonDays int, includePrivate, apply bool) ([]TimeblockDTO, []AutoSolveSpillDTO, error) {
	if startYMD <= 0 {
		startYMD = todayYMDInCST()
	}
	if horizonDays <= 0 || horizonDays > 14 {
		horizonDays = 5
	}
	meta, err := s.auth.GetWorkspaceMeta(ctx, rc.TenantID, rc.WorkspaceID)
	if err != nil {
		return nil, nil, err
	}

	// Collect unscheduled todo/doing tasks visible to actor
	allowPriv := 0
	if includePrivate && rc.AllowPrivateVault {
		allowPriv = 1
	}
	rows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT t.id, t.title, t.visibility, t.priority, t.estimate_min, t.min_chunk_min, COALESCE(l.remote_is_critical, 0)
		 FROM tkg_tasks t
		 LEFT JOIN tkg_phasegrid_task_links l ON l.local_task_id = t.id AND l.tenant_id = t.tenant_id
		 WHERE t.tenant_id = ? AND t.workspace_id = ? AND t.status IN ('todo', 'doing')
		   AND (t.visibility = 'team' OR (t.visibility = 'private' AND t.owner_user_id = ? AND ? = 1))
		 ORDER BY CASE t.priority WHEN 'p0' THEN 0 WHEN 'p1' THEN 1 WHEN 'p2' THEN 2 ELSE 3 END, t.created_at_ms ASC LIMIT 120`,
		rc.TenantID, rc.WorkspaceID, rc.ActorID, allowPriv,
	)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	taskMeta := map[string]struct {
		title string
		vis   string
	}{}
	var inputs []sched.SchedTaskInput
	for rows.Next() {
		var tid, title, vis, prio string
		var est, minC, crit int
		if err := rows.Scan(&tid, &title, &vis, &prio, &est, &minC, &crit); err == nil {
			needTicks := int16((est + 14) / 15)
			if needTicks < 1 {
				needTicks = 2
			}
			minTicks := int16((minC + 14) / 15)
			if minTicks < 1 {
				minTicks = 2
			}
			taskMeta[tid] = struct {
				title string
				vis   string
			}{title: title, vis: vis}
			inputs = append(inputs, sched.SchedTaskInput{
				TaskID: tid, Title: title, Visibility: vis, Priority: prio,
				NeedTicks: needTicks, MinChunkTicks: minTicks, DueDayIdx: int16(horizonDays - 1), DueTick: meta.WorkdayEndTick,
				RemoteIsCritical: crit == 1,
			})
		}
	}

	// Load existing fixed obstacles (all existing blocks in horizon)
	var obstacles []sched.FixedObstacle
	existingTaskIDs := map[string]bool{}
	bRows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT task_id, day_ymd, start_tick, end_tick FROM tkg_timeblocks
		 WHERE tenant_id = ? AND workspace_id = ? AND day_ymd >= ? AND `+visibilityGuardSQL,
		rc.TenantID, rc.WorkspaceID, startYMD, rc.ActorID, rc.AllowPrivateInt(),
	)
	if err == nil {
		defer bRows.Close()
		for bRows.Next() {
			var tid sql.NullString
			var dYMD int
			var st, et int16
			if err := bRows.Scan(&tid, &dYMD, &st, &et); err == nil {
				if tid.Valid && tid.String != "" {
					existingTaskIDs[tid.String] = true
				}
				// Map day offset relative to startYMD
				if off, ok := dayOffsetYMD(startYMD, dYMD); ok && off >= 0 && off < horizonDays {
					obstacles = append(obstacles, sched.FixedObstacle{DayIdx: int16(off), StartTick: st, EndTick: et})
				}
			}
		}
	}

	// Only schedule tasks that don't already have blocks placed
	filteredInputs := make([]sched.SchedTaskInput, 0, len(inputs))
	for _, inp := range inputs {
		if !existingTaskIDs[inp.TaskID] {
			filteredInputs = append(filteredInputs, inp)
		}
	}

	cal := sched.DefaultCNCalendar()
	var workdayFlags uint16
	for d := 0; d < horizonDays; d++ {
		ymd := addDaysSimple(startYMD, d)
		if cal.IsWorkday(ymd) || d == 0 {
			workdayFlags |= uint16(1) << uint(d)
		}
	}
	if workdayFlags == 0 {
		workdayFlags = 1
	}

	solveReq := sched.TimeboxSolveRequest{
		StartYMD:       startYMD,
		HorizonDays:    int16(horizonDays),
		NowDayIdx:      0,
		NowTick:        meta.WorkdayStartTick,
		WorkStartTick:  meta.WorkdayStartTick,
		WorkEndTick:    meta.WorkdayEndTick,
		BreakStartTick: meta.BreakStartTick,
		BreakEndTick:   meta.BreakEndTick,
		DailyCapTicks:  int16(meta.DailyCapacityMin / 15),
		MinChunkTicks:  2,
		MaxChunkTicks:  8,
		WorkdayFlags:   workdayFlags,
		FixedObstacles: obstacles,
		Tasks:          filteredInputs,
	}

	res, err := sched.SolveTimeboxes(solveReq)
	if err != nil {
		return nil, nil, err
	}
	if err := sched.VerifyTimeboxSchedule(solveReq, res); err != nil {
		return nil, nil, errs.New(500, "TKG_SCHED_VERIFY_FAILED", "SOLVER_INVARIANT_FAILED", "排程数学校验失败，已中止提交", false)
	}

	placed := make([]TimeblockDTO, 0, len(res.Slices))
	for _, sl := range res.Slices {
		tm := taskMeta[sl.TaskID]
		tid := sl.TaskID
		color := "#4f46e5"
		if tm.vis == "private" {
			color = "#10b981"
		}
		if apply {
			tb, err := s.CreateTimeblock(ctx, rc, &tid, "task_exec", tm.vis, tm.title, sl.DayYMD, sl.StartTick, sl.EndTick, color)
			if err != nil {
				return nil, nil, err
			}
			placed = append(placed, *tb)
		} else {
			placed = append(placed, TimeblockDTO{
				ID: id.MustNew(id.PrefixTimeblock), WorkspaceID: rc.WorkspaceID, OwnerUserID: rc.ActorID,
				TaskID: &tid, BlockKind: "task_exec", Visibility: tm.vis, Title: tm.title,
				DayYMD: sl.DayYMD, StartTick: sl.StartTick, EndTick: sl.EndTick, ColorHex: color,
			})
		}
	}
	spills := make([]AutoSolveSpillDTO, 0, len(res.Spillovers))
	for _, sp := range res.Spillovers {
		if sp.UnscheduledTicks <= 0 {
			continue
		}
		spills = append(spills, AutoSolveSpillDTO{
			TaskID: sp.TaskID, Title: taskMeta[sp.TaskID].title,
			UnscheduledMin: int(sp.UnscheduledTicks) * 15, Reason: sp.Reason,
		})
	}
	return placed, spills, nil
}

// LogFocusSession records a completed Pomodoro or Stopwatch focus session and increments task actual_focus_min atomically.
func (s *Service) LogFocusSession(ctx context.Context, rc reqctx.RequestContext, taskID *string, actualMin int, mode, noteText string) (int, error) {
	if actualMin < 1 || actualMin > 720 {
		return 0, errs.New(422, "TKG_SCHED_INVALID_INPUT", "INVALID_FOCUS_MINUTES", "专注时长必须在 1 到 720 分钟之间", false)
	}
	if mode != "stopwatch" {
		mode = "pomodoro"
	}
	nowMs := time.Now().UnixMilli()
	startedMs := nowMs - int64(actualMin)*60*1000
	fid := id.MustNew(id.PrefixFocusLog)
	var totalTaskFocus int

	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		if err := s.db.LockParentRow(txCtx, "tkg_users", rc.TenantID, rc.ActorID); err != nil {
			return err
		}
		ex := s.db.WriteExec(txCtx)
		vis := "private"
		var tArg any
		if taskID != nil && *taskID != "" {
			tArg = *taskID
			if err := ex.QueryRowContext(txCtx,
				`SELECT visibility FROM tkg_tasks WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND `+visibilityGuardSQL,
				rc.TenantID, rc.WorkspaceID, *taskID, rc.ActorID, rc.AllowPrivateInt(),
			).Scan(&vis); err != nil {
				return errs.New(404, "TKG_TASK_NOT_FOUND", "TASK_NOT_FOUND", "关联任务不存在或无权记录专注时长", false)
			}
			if _, err := ex.ExecContext(txCtx,
				`UPDATE tkg_tasks SET actual_focus_min = actual_focus_min + ?, updated_at_ms = ?
				 WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND `+visibilityGuardSQL,
				actualMin, nowMs, rc.TenantID, rc.WorkspaceID, *taskID, rc.ActorID, rc.AllowPrivateInt(),
			); err != nil {
				return err
			}
			_ = ex.QueryRowContext(txCtx,
				`SELECT actual_focus_min FROM tkg_tasks WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND `+visibilityGuardSQL,
				rc.TenantID, rc.WorkspaceID, *taskID, rc.ActorID, rc.AllowPrivateInt(),
			).Scan(&totalTaskFocus)
		} else if !rc.AllowPrivateVault {
			vis = "team"
		}
		_, err := ex.ExecContext(txCtx,
			`INSERT INTO tkg_focus_logs (id, tenant_id, workspace_id, owner_user_id, task_id, visibility, mode, focus_status, planned_min, actual_min, work_day_ymd, started_at_ms, ended_at_ms, note_text, created_at_ms, updated_at_ms)
			 VALUES (?, ?, ?, ?, ?, ?, ?, 'completed', ?, ?, ?, ?, ?, ?, ?, ?)`,
			fid, rc.TenantID, rc.WorkspaceID, rc.ActorID, tArg, vis, mode, actualMin, actualMin, todayYMDInCST(), startedMs, nowMs, strings.TrimSpace(noteText), nowMs, nowMs,
		)
		return err
	})
	return totalTaskFocus, err
}

// --- Read-Only .ics Feeds, Vector PDF Exports & OWASP CSV Import/Export ---

func (s *Service) ListICalFeeds(ctx context.Context, rc reqctx.RequestContext) ([]ICalFeedDTO, error) {
	rows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT id, name, token_prefix, include_private, private_mask_mode, feed_status, created_at_ms
		 FROM tkg_ical_feeds WHERE tenant_id = ? AND workspace_id = ? AND owner_user_id = ? AND feed_status = 'active'
		 ORDER BY created_at_ms DESC`,
		rc.TenantID, rc.WorkspaceID, rc.ActorID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ICalFeedDTO{}
	for rows.Next() {
		var f ICalFeedDTO
		var inc int
		if err := rows.Scan(&f.ID, &f.Name, &f.TokenPrefix, &inc, &f.PrivateMaskMode, &f.FeedStatus, &f.CreatedAtMs); err == nil {
			f.IncludePrivate = inc == 1
			out = append(out, f)
		}
	}
	return out, nil
}

func (s *Service) CreateICalFeed(ctx context.Context, rc reqctx.RequestContext, name string, includePrivate bool, maskMode string) (*ICalFeedDTO, error) {
	if includePrivate && (rc.PrincipalType != reqctx.PrincipalUserSession || !rc.AllowPrivateVault) {
		return nil, errs.New(403, "TKG_AUTH_FORBIDDEN", "PRIVATE_VAULT_DENIED", "包含个人私密日程的日历订阅仅允许在本人浏览器会话中创建", false)
	}
	if strings.TrimSpace(name) == "" {
		name = "我的事格日历订阅"
	}
	if maskMode == "full_detail" {
		maskMode = "full_title"
	}
	if maskMode != "busy_placeholder" && maskMode != "full_title" && maskMode != "exclude" {
		maskMode = "busy_placeholder"
	}
	rawTok, prefix, err := crypto.GeneratePrefixedCredential("tkg_ics_", 32)
	if err != nil {
		return nil, err
	}
	fid := id.MustNew(id.PrefixICalFeed)
	nowMs := time.Now().UnixMilli()
	incInt := 0
	if includePrivate {
		incInt = 1
	}
	err = s.db.RunInTx(ctx, func(txCtx context.Context) error {
		if s.quota != nil {
			if err := s.quota.CheckQuotaTx(txCtx, rc.TenantID, rc.WorkspaceID, "ical_feeds", 1); err != nil {
				return err
			}
		}
		_, err := s.db.WriteExec(txCtx).ExecContext(txCtx,
			`INSERT INTO tkg_ical_feeds (id, tenant_id, workspace_id, owner_user_id, name, token_prefix, token_hash, include_private, private_mask_mode, feed_status, created_at_ms, updated_at_ms)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'active', ?, ?)`,
			fid, rc.TenantID, rc.WorkspaceID, rc.ActorID, name, prefix, crypto.SHA256HexString(rawTok), incInt, maskMode, nowMs, nowMs,
		)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &ICalFeedDTO{
		ID: fid, Name: name, TokenPrefix: prefix, IncludePrivate: includePrivate, PrivateMaskMode: maskMode, FeedStatus: "active",
		CreatedAtMs: nowMs, PlainFeedURL: fmt.Sprintf("%s/api/v1/public/ical/%s.ics", s.publicOrigin, rawTok),
	}, nil
}

func (s *Service) RevokeICalFeed(ctx context.Context, rc reqctx.RequestContext, feedID string) error {
	nowMs := time.Now().UnixMilli()
	return s.db.RunInTx(ctx, func(txCtx context.Context) error {
		_, err := s.db.WriteExec(txCtx).ExecContext(txCtx,
			`UPDATE tkg_ical_feeds SET feed_status = 'revoked', revoked_at_ms = ?, updated_at_ms = ? WHERE tenant_id = ? AND workspace_id = ? AND owner_user_id = ? AND id = ?`,
			nowMs, nowMs, rc.TenantID, rc.WorkspaceID, rc.ActorID, feedID,
		)
		return err
	})
}

func (s *Service) RevokeMemberICalFeedsTx(txCtx context.Context, tenantID, workspaceID, departingUserID string, nowMs int64) error {
	_, err := s.db.WriteExec(txCtx).ExecContext(txCtx,
		`UPDATE tkg_ical_feeds SET feed_status = 'revoked', revoked_at_ms = ?, updated_at_ms = ? WHERE tenant_id = ? AND workspace_id = ? AND owner_user_id = ? AND feed_status = 'active'`,
		nowMs, nowMs, tenantID, workspaceID, departingUserID,
	)
	return err
}

// RenderPublicICalFeed serves a read-only RFC 5545 .ics calendar feed with 75-octet UTF-8 folding and private masking.
func (s *Service) RenderPublicICalFeed(ctx context.Context, rawToken string) ([]byte, error) {
	tokHash := crypto.SHA256HexString(rawToken)
	var tenantID, wsID, ownerID, name, maskMode string
	var incPriv int
	err := s.db.ReadExec(ctx).QueryRowContext(ctx,
		`SELECT tenant_id, workspace_id, owner_user_id, name, include_private, private_mask_mode
		 FROM tkg_ical_feeds WHERE token_hash = ? AND feed_status = 'active'`,
		tokHash,
	).Scan(&tenantID, &wsID, &ownerID, &name, &incPriv, &maskMode)
	if err != nil {
		return nil, errs.New(404, "TKG_CODEC_ICAL_NOT_FOUND", "ICAL_FEED_NOT_FOUND", "日历订阅链接无效或已吊销", false)
	}

	var memberActive int
	if err := s.db.ReadExec(ctx).QueryRowContext(ctx,
		`SELECT COUNT(*) FROM tkg_workspace_members WHERE tenant_id = ? AND workspace_id = ? AND user_id = ? AND status = 'active'`,
		tenantID, wsID, ownerID,
	).Scan(&memberActive); err != nil || memberActive == 0 {
		return nil, errs.New(404, "TKG_CODEC_ICAL_NOT_FOUND", "ICAL_FEED_NOT_FOUND", "日历订阅链接无效或已吊销", false)
	}

	allowPriv := 0
	if incPriv == 1 && maskMode != "exclude" {
		allowPriv = 1
	}
	rows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT id, visibility, title, day_ymd, start_tick, end_tick FROM tkg_timeblocks
		 WHERE tenant_id = ? AND workspace_id = ? AND (visibility = 'team' OR (visibility = 'private' AND owner_user_id = ? AND ? = 1))
		 ORDER BY day_ymd ASC, start_tick ASC LIMIT 500`,
		tenantID, wsID, ownerID, allowPriv,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []codec.ICSTimeblockItem
	for rows.Next() {
		var bid, vis, title string
		var dayYMD int
		var st, et int16
		if err := rows.Scan(&bid, &vis, &title, &dayYMD, &st, &et); err != nil {
			continue
		}
		items = append(items, codec.ICSTimeblockItem{
			ID:         bid,
			Visibility: vis,
			Title:      title,
			DayYMD:     dayYMD,
			StartTick:  int(st),
			EndTick:    int(et),
		})
	}
	codecMask := maskMode
	if incPriv == 0 || codecMask == "exclude" {
		codecMask = codec.PrivateMaskExclude
	} else if codecMask == "full_title" {
		codecMask = codec.PrivateMaskFullDetail
	} else {
		codecMask = codec.PrivateMaskBusyPlaceholder
	}
	var buf bytes.Buffer
	if err := codec.StreamReadOnlyCalendarICS(&buf, codec.ICSCalendarMeta{
		CalendarName:    name,
		Timezone:        "Asia/Shanghai",
		TokenHash:       tokHash,
		PrivateMaskMode: codecMask,
		GeneratedAtUTC:  time.Now().UTC(),
	}, items); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ExportDailyPlannerPDF renders the user's zero-watermark A4 vector Daily Timebox Planner PDF.
func (s *Service) ExportDailyPlannerPDF(ctx context.Context, rc reqctx.RequestContext, dayYMD int) ([]byte, error) {
	if dayYMD <= 0 {
		dayYMD = todayYMDInCST()
	}
	meta, err := s.auth.GetWorkspaceMeta(ctx, rc.TenantID, rc.WorkspaceID)
	if err != nil {
		return nil, err
	}
	var userName string
	_ = s.db.ReadExec(ctx).QueryRowContext(ctx, `SELECT display_name FROM tkg_users WHERE tenant_id = ? AND id = ?`, rc.TenantID, rc.ActorID).Scan(&userName)

	blocks := []codec.DailyPlannerBlock{}
	schedMin := 0
	scheduledTaskIDs := map[string]bool{}
	bRows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT task_id, title, start_tick, end_tick, block_kind, color_hex, is_locked FROM tkg_timeblocks
		 WHERE tenant_id = ? AND workspace_id = ? AND day_ymd = ? AND `+visibilityGuardSQL+`
		 ORDER BY start_tick ASC`,
		rc.TenantID, rc.WorkspaceID, dayYMD, rc.ActorID, rc.AllowPrivateInt(),
	)
	if err == nil {
		for bRows.Next() {
			var linkedTaskID sql.NullString
			var b codec.DailyPlannerBlock
			var l int
			if err := bRows.Scan(&linkedTaskID, &b.Title, &b.StartTick, &b.EndTick, &b.BlockKind, &b.ColorHex, &l); err == nil {
				if linkedTaskID.Valid && linkedTaskID.String != "" {
					scheduledTaskIDs[linkedTaskID.String] = true
				}
				b.IsLocked = l == 1
				schedMin += int(b.EndTick-b.StartTick) * 15
				blocks = append(blocks, b)
			}
		}
		_ = bRows.Close()
	}

	focusMin := 0
	_ = s.db.ReadExec(ctx).QueryRowContext(ctx,
		`SELECT COALESCE(SUM(actual_min), 0) FROM tkg_focus_logs
		 WHERE tenant_id = ? AND workspace_id = ? AND owner_user_id = ? AND focus_status = 'completed' AND work_day_ymd = ?`,
		rc.TenantID, rc.WorkspaceID, rc.ActorID, dayYMD,
	).Scan(&focusMin)

	cstLoc := time.FixedZone("CST", 8*3600)
	type pickedTask struct {
		id string
		tk codec.DailyPlannerTask
	}
	picked := []pickedTask{}
	taskFocusFallback := 0
	tRows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT id, title, status, priority, estimate_min, progress_pct, actual_focus_min, plan_day_ymd, due_at_ms
		 FROM tkg_tasks
		 WHERE tenant_id = ? AND workspace_id = ? AND status != 'cancelled' AND `+visibilityGuardSQL+`
		 ORDER BY CASE status WHEN 'done' THEN 1 ELSE 0 END,
		          CASE priority WHEN 'p0' THEN 0 WHEN 'p1' THEN 1 WHEN 'p2' THEN 2 ELSE 3 END,
		          sort_key ASC LIMIT 200`,
		rc.TenantID, rc.WorkspaceID, rc.ActorID, rc.AllowPrivateInt(),
	)
	if err == nil {
		for tRows.Next() {
			var tid string
			var tk codec.DailyPlannerTask
			var fm, planDay int
			var dueAtMs sql.NullInt64
			if err := tRows.Scan(&tid, &tk.Title, &tk.Status, &tk.Priority, &tk.EstimateMin, &tk.ProgressPct, &fm, &planDay, &dueAtMs); err != nil {
				continue
			}
			effYMD := planDay
			if dueAtMs.Valid && dueAtMs.Int64 > 0 {
				dt := time.UnixMilli(dueAtMs.Int64).In(cstLoc)
				effYMD = dt.Year()*10000 + int(dt.Month())*100 + dt.Day()
			}
			isToday := (effYMD == dayYMD) || (effYMD > 0 && effYMD < dayYMD && tk.Status != "done") || scheduledTaskIDs[tid]
			if !isToday {
				continue
			}
			taskFocusFallback += fm
			picked = append(picked, pickedTask{id: tid, tk: tk})
			if len(picked) >= 20 {
				break
			}
		}
		_ = tRows.Close()
	}
	if focusMin == 0 && taskFocusFallback > 0 {
		focusMin = taskFocusFallback
	}

	ckMap := s.loadChecklistsBatch(ctx, rc.TenantID, rc.WorkspaceID, func() []string {
		ids := make([]string, len(picked))
		for i, p := range picked {
			ids[i] = p.id
		}
		return ids
	}())
	tasks := make([]codec.DailyPlannerTask, 0, len(picked))
	for _, p := range picked {
		tk := p.tk
		for _, c := range ckMap[p.id] {
			tk.Checklists = append(tk.Checklists, c.Title)
			tk.ChecklistItems = append(tk.ChecklistItems, c)
			if c.Checked {
				tk.CheckedCount++
			}
		}
		tasks = append(tasks, tk)
	}

	y, m, d := dayYMD/10000, (dayYMD/100)%100, dayYMD%100
	dateLabel := fmt.Sprintf("%04d-%02d-%02d", y, m, d)
	return codec.RenderDailyPlannerPDF(ctx, nil, codec.DailyPlannerInput{
		WorkspaceName: meta.Name, UserName: userName, DateLabel: dateLabel, DayYMD: dayYMD,
		CapacityMin: meta.DailyCapacityMin, ScheduledMin: schedMin, FocusMin: focusMin,
		Timeblocks: blocks, Tasks: tasks,
	})
}

func (s *Service) ExportWeeklyReportPDF(ctx context.Context, rc reqctx.RequestContext) ([]byte, error) {
	meta, err := s.auth.GetWorkspaceMeta(ctx, rc.TenantID, rc.WorkspaceID)
	if err != nil {
		return nil, err
	}
	members, _ := s.auth.ListWorkspaceMembers(ctx, rc.TenantID, rc.WorkspaceID)
	var doneCnt, doingCnt, blockedCnt, totalFocus int
	highlights := []codec.DailyPlannerTask{}
	mStats := map[string]*codec.WeeklyMemberStat{}
	for _, m := range members {
		mStats[m.UserID] = &codec.WeeklyMemberStat{Name: m.DisplayName}
	}

	rows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT title, status, priority, estimate_min, progress_pct, actual_focus_min, COALESCE(assignee_user_id, owner_user_id)
		 FROM tkg_tasks WHERE tenant_id = ? AND workspace_id = ? AND visibility = 'team'
		 ORDER BY updated_at_ms DESC LIMIT 200`,
		rc.TenantID, rc.WorkspaceID,
	)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var tk codec.DailyPlannerTask
			var fm int
			var uid string
			if err := rows.Scan(&tk.Title, &tk.Status, &tk.Priority, &tk.EstimateMin, &tk.ProgressPct, &fm, &uid); err == nil {
				totalFocus += fm
				if st, ok := mStats[uid]; ok {
					st.FocusMin += fm
					if tk.Status == "done" {
						st.DoneCount++
					} else if tk.Status == "blocked" {
						st.Blocked++
					}
				}
				switch tk.Status {
				case "done":
					doneCnt++
				case "doing":
					doingCnt++
				case "blocked":
					blockedCnt++
				}
				if len(highlights) < 12 {
					highlights = append(highlights, tk)
				}
			}
		}
	}
	memberList := make([]codec.WeeklyMemberStat, 0, len(mStats))
	for _, st := range mStats {
		memberList = append(memberList, *st)
	}
	today := todayYMDInCST()
	return codec.RenderWeeklyReportPDF(ctx, nil, codec.WeeklyReportInput{
		WorkspaceName: meta.Name, WeekRange: fmt.Sprintf("截至 %04d-%02d-%02d", today/10000, (today/100)%100, today%100),
		DoneCount: doneCnt, DoingCount: doingCnt, BlockedCount: blockedCnt, TotalFocusMin: totalFocus,
		Members: memberList, Highlights: highlights,
	})
}

func (s *Service) ExportTasksCSV(ctx context.Context, rc reqctx.RequestContext) ([]byte, error) {
	rows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT id, title, status, priority, visibility, owner_user_id, estimate_min, progress_pct, COALESCE(plan_day_ymd, 0), notes_md
		 FROM tkg_tasks WHERE tenant_id = ? AND workspace_id = ? AND `+visibilityGuardSQL+`
		 ORDER BY sort_key ASC LIMIT 1000`,
		rc.TenantID, rc.WorkspaceID, rc.ActorID, rc.AllowPrivateInt(),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var recs []codec.CSVTaskRecord
	for rows.Next() {
		var r codec.CSVTaskRecord
		if err := rows.Scan(&r.ID, &r.Title, &r.Status, &r.Priority, &r.Visibility, &r.OwnerUserID, &r.EstimateMin, &r.ProgressPct, &r.PlanDayYMD, &r.Notes); err == nil {
			recs = append(recs, r)
		}
	}
	var buf bytes.Buffer
	if _, err := codec.ExportTasksCSVStream(&buf, recs, rc.ActorID, rc.AllowPrivateVault); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *Service) ImportTasksCSV(ctx context.Context, rc reqctx.RequestContext, csvText, listID string) (int, error) {
	recs, err := codec.ReadTasksCSVStream(strings.NewReader(csvText))
	if err != nil {
		return 0, errs.New(422, "TKG_CODEC_CSV_INVALID", "CSV_IMPORT_REJECTED", "CSV 文件格式不合法或超出安全限制（最多 1000 行）", false)
	}
	imported := 0
	for _, r := range recs {
		if _, err := s.tasks.CreateTask(ctx, rc, task.CreateTaskInput{
			ListID: listID, Title: r.Title, NotesMD: r.Notes, Status: r.Status, Priority: r.Priority,
			EstimateMin: r.EstimateMin, PlanDayYMD: r.PlanDayYMD,
		}); err != nil {
			return imported, err
		}
		imported++
	}
	return imported, nil
}

func (s *Service) loadChecklistsBatch(ctx context.Context, tenantID, workspaceID string, taskIDs []string) map[string][]codec.DailyPlannerChecklistItem {
	out := make(map[string][]codec.DailyPlannerChecklistItem, len(taskIDs))
	if len(taskIDs) == 0 {
		return out
	}
	placeholders := make([]string, len(taskIDs))
	args := make([]any, 0, len(taskIDs)+2)
	args = append(args, tenantID, workspaceID)
	for i, tid := range taskIDs {
		placeholders[i] = "?"
		args = append(args, tid)
	}
	q := `SELECT task_id, title, is_checked FROM tkg_checklists
	      WHERE tenant_id = ? AND workspace_id = ? AND task_id IN (` + strings.Join(placeholders, ",") + `)
	      ORDER BY sort_key ASC`
	rows, err := s.db.ReadExec(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var tid, title string
		var checked int
		if err := rows.Scan(&tid, &title, &checked); err == nil {
			out[tid] = append(out[tid], codec.DailyPlannerChecklistItem{Title: title, Checked: checked == 1})
		}
	}
	return out
}

func dayOffsetYMD(startYMD, targetYMD int) (int, bool) {
	t1, err1 := time.Parse("20060102", fmt.Sprintf("%08d", startYMD))
	t2, err2 := time.Parse("20060102", fmt.Sprintf("%08d", targetYMD))
	if err1 != nil || err2 != nil {
		return 0, false
	}
	return int(t2.Sub(t1).Hours() / 24), true
}

func addDaysSimple(ymd, delta int) int {
	t, err := time.Parse("20060102", fmt.Sprintf("%08d", ymd))
	if err != nil {
		return ymd
	}
	nt := t.AddDate(0, 0, delta)
	return nt.Year()*10000 + int(nt.Month())*100 + nt.Day()
}
