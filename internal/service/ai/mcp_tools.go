package ai

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"taskgrid/internal/platform/errs"
	"taskgrid/internal/platform/reqctx"
	"taskgrid/internal/service/focus"
	"taskgrid/internal/service/task"
)

func cstLocation() *time.Location {
	return time.FixedZone("CST", 8*3600)
}

func ymdIntFromTime(t time.Time) int {
	return t.Year()*10000 + int(t.Month())*100 + t.Day()
}

func formatYMD(ymd int) string {
	if ymd <= 0 {
		return ""
	}
	y := ymd / 10000
	m := (ymd / 100) % 100
	d := ymd % 100
	if y < 1970 || m < 1 || m > 12 || d < 1 || d > 31 {
		return ""
	}
	return fmt.Sprintf("%04d-%02d-%02d", y, m, d)
}

func parseDayArg(raw string, nowCST time.Time) (mode string, targetYMD int, endYMD int) {
	s := strings.ToLower(strings.TrimSpace(raw))
	today := ymdIntFromTime(nowCST)
	tomorrow := ymdIntFromTime(nowCST.AddDate(0, 0, 1))
	switch s {
	case "", "all":
		return "all", 0, 0
	case "today", "今天", "今日":
		return "exact", today, today
	case "tomorrow", "明天", "明日":
		return "exact", tomorrow, tomorrow
	case "week", "7d", "recent7", "最近7天", "未来7天":
		return "range", today, ymdIntFromTime(nowCST.AddDate(0, 0, 6))
	}
	cleaned := strings.ReplaceAll(s, "/", "-")
	if t, err := time.ParseInLocation("2006-01-02", cleaned, cstLocation()); err == nil {
		v := ymdIntFromTime(t)
		return "exact", v, v
	}
	if len(s) == 8 {
		if v, err := strconv.Atoi(s); err == nil && v >= 19700101 && v <= 29991231 {
			return "exact", v, v
		}
	}
	return "all", 0, 0
}

func mcpVisibilitySQL(rc reqctx.RequestContext) (string, []any) {
	if !rc.AllowPrivateVault {
		return "visibility = 'team'", nil
	}
	return "(visibility = 'team' OR (visibility = 'private' AND owner_user_id = ?))", []any{rc.ActorID}
}

func formatTickClock(tick int) string {
	if tick < 0 {
		return ""
	}
	h := (tick * 15) / 60
	m := (tick * 15) % 60
	return fmt.Sprintf("%02d:%02d", h, m)
}

func (s *Service) mcpListTasks(ctx context.Context, rc reqctx.RequestContext, args map[string]any) (map[string]any, error) {
	nowCST := time.Now().In(cstLocation())
	todayYMD := ymdIntFromTime(nowCST)
	tomorrowYMD := ymdIntFromTime(nowCST.AddDate(0, 0, 1))

	dayRaw, _ := args["day"].(string)
	dayMode, startYMD, endYMD := parseDayArg(dayRaw, nowCST)
	statusRaw, _ := args["status"].(string)
	keyword, _ := args["keyword"].(string)
	kw := strings.ToLower(strings.TrimSpace(keyword))

	limit := 50
	if v, ok := args["limit"].(float64); ok && v > 0 {
		limit = int(v)
	}
	if limit > 100 {
		limit = 100
	}

	var wsName, wsKind string
	_ = s.db.ReadExec(ctx).QueryRowContext(ctx,
		`SELECT name, kind FROM tkg_workspaces WHERE tenant_id = ? AND id = ?`,
		rc.TenantID, rc.WorkspaceID,
	).Scan(&wsName, &wsKind)

	// Load visible lists for readable listName mapping
	lists, _ := s.tasks.ListLists(ctx, rc)
	listNames := make(map[string]string, len(lists))
	listSummaries := make([]map[string]any, 0, len(lists))
	for _, l := range lists {
		if l.IsArchived {
			continue
		}
		listNames[l.ID] = l.Name
		listSummaries = append(listSummaries, map[string]any{
			"id":         l.ID,
			"name":       l.Name,
			"visibility": l.Visibility,
		})
	}

	visClause, visArgs := mcpVisibilitySQL(rc)
	where := []string{"tenant_id = ?", "workspace_id = ?", visClause}
	qArgs := append([]any{rc.TenantID, rc.WorkspaceID}, visArgs...)

	switch strings.ToLower(strings.TrimSpace(statusRaw)) {
	case "", "open":
		where = append(where, "status IN ('triage','todo','doing','blocked')")
	case "all":
	case "triage", "todo", "doing", "blocked", "done", "cancelled":
		where = append(where, "status = ?")
		qArgs = append(qArgs, strings.ToLower(strings.TrimSpace(statusRaw)))
	}

	sqlStr := `SELECT id, list_id, visibility, title, notes_md, status, priority, progress_pct, estimate_min, actual_focus_min,
	                  plan_day_ymd, due_at_ms, due_tick, blocked_reason, tags_json
	           FROM tkg_tasks WHERE ` + strings.Join(where, " AND ") + `
	           ORDER BY CASE WHEN plan_day_ymd > 0 THEN plan_day_ymd ELSE 99999999 END ASC,
	                    CASE priority WHEN 'p0' THEN 0 WHEN 'p1' THEN 1 WHEN 'p2' THEN 2 ELSE 3 END ASC,
	                    updated_at_ms DESC LIMIT 200`

	rows, err := s.db.ReadExec(ctx).QueryContext(ctx, sqlStr, qArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type rawTask struct {
		id, listID, vis, title, notes, status, prio, blocked, tagsJSON string
		pct, est, focusMin, planDay, dueTick                           int
		dueAt                                                          sql.NullInt64
	}
	var scanned []rawTask
	for rows.Next() {
		var r rawTask
		if err := rows.Scan(&r.id, &r.listID, &r.vis, &r.title, &r.notes, &r.status, &r.prio, &r.pct, &r.est, &r.focusMin,
			&r.planDay, &r.dueAt, &r.dueTick, &r.blocked, &r.tagsJSON); err != nil {
			continue
		}
		scanned = append(scanned, r)
	}
	rows.Close()

	// Load checklists for matched tasks in one query
	chkByTask := map[string][]map[string]any{}
	if len(scanned) > 0 {
		chkRows, err := s.db.ReadExec(ctx).QueryContext(ctx,
			`SELECT id, task_id, title, is_checked
			 FROM tkg_checklists WHERE tenant_id = ? AND workspace_id = ?
			 ORDER BY sort_key ASC, created_at_ms ASC`,
			rc.TenantID, rc.WorkspaceID,
		)
		if err == nil {
			defer chkRows.Close()
			for chkRows.Next() {
				var cid, tid, ctitle string
				var checked int
				if chkRows.Scan(&cid, &tid, &ctitle, &checked) == nil {
					chkByTask[tid] = append(chkByTask[tid], map[string]any{
						"id":        cid,
						"title":     ctitle,
						"isChecked": checked == 1,
					})
				}
			}
		}
	}

	outTasks := make([]map[string]any, 0, len(scanned))
	for _, r := range scanned {
		effYMD := r.planDay
		dueYMD := 0
		dueStr := ""
		if r.dueAt.Valid && r.dueAt.Int64 > 0 {
			dt := time.UnixMilli(r.dueAt.Int64).In(cstLocation())
			dueYMD = ymdIntFromTime(dt)
			if r.dueTick >= 0 {
				dueStr = dt.Format("2006-01-02") + " " + formatTickClock(r.dueTick)
			} else {
				dueStr = dt.Format("2006-01-02")
			}
			if effYMD <= 0 {
				effYMD = dueYMD
			}
		}

		// Date filter matches either plan_day_ymd or due_at_ms date
		if dayMode == "exact" {
			if r.planDay != startYMD && dueYMD != startYMD {
				continue
			}
		} else if dayMode == "range" {
			inPlan := r.planDay >= startYMD && r.planDay <= endYMD
			inDue := dueYMD >= startYMD && dueYMD <= endYMD
			if !inPlan && !inDue {
				continue
			}
		}

		if kw != "" {
			hay := strings.ToLower(r.title + " " + r.notes + " " + r.tagsJSON)
			if !strings.Contains(hay, kw) {
				continue
			}
		}

		var tags []string
		_ = json.Unmarshal([]byte(r.tagsJSON), &tags)

		dayLabel := ""
		switch {
		case effYMD == todayYMD:
			dayLabel = "today"
		case effYMD == tomorrowYMD:
			dayLabel = "tomorrow"
		case effYMD > 0 && effYMD < todayYMD && r.status != "done" && r.status != "cancelled":
			dayLabel = "overdue"
		case effYMD > tomorrowYMD:
			dayLabel = "upcoming"
		}

		item := map[string]any{
			"id":             r.id,
			"title":          r.title,
			"status":         r.status,
			"priority":       r.prio,
			"listId":         r.listID,
			"listName":       listNames[r.listID],
			"visibility":     r.vis,
			"planDay":        formatYMD(effYMD),
			"planDayYmd":     effYMD,
			"dayLabel":       dayLabel,
			"estimateMin":    r.est,
			"actualFocusMin": r.focusMin,
			"progressPct":    r.pct,
		}
		if dueStr != "" {
			item["dueAt"] = dueStr
		}
		if r.notes != "" {
			item["notes"] = r.notes
		}
		if r.blocked != "" {
			item["blockedReason"] = r.blocked
		}
		if len(tags) > 0 {
			item["tags"] = tags
		}
		if chks := chkByTask[r.id]; len(chks) > 0 {
			item["checklists"] = chks
		}
		outTasks = append(outTasks, item)
		if len(outTasks) >= limit {
			break
		}
	}

	return map[string]any{
		"today":    nowCST.Format("2006-01-02"),
		"tomorrow": nowCST.AddDate(0, 0, 1).Format("2006-01-02"),
		"workspace": map[string]any{
			"id":   rc.WorkspaceID,
			"name": wsName,
			"kind": wsKind,
		},
		"filter": map[string]any{
			"day":    dayRaw,
			"status": statusRaw,
		},
		"lists": listSummaries,
		"total": len(outTasks),
		"tasks": outTasks,
	}, nil
}

func (s *Service) mcpCreateTask(ctx context.Context, rc reqctx.RequestContext, args map[string]any) (*task.TaskDTO, error) {
	qi, _ := args["quickInput"].(string)
	title, _ := args["title"].(string)
	prio, _ := args["priority"].(string)
	notes, _ := args["notes"].(string)
	listID, _ := args["listId"].(string)
	planDayRaw, _ := args["planDay"].(string)
	est := 0
	if v, ok := args["estimateMin"].(float64); ok && v > 0 {
		est = int(v)
	}

	var planDayYMD int
	if strings.TrimSpace(planDayRaw) != "" {
		_, ymd, _ := parseDayArg(planDayRaw, time.Now().In(cstLocation()))
		planDayYMD = ymd
	}

	var wsKind string
	_ = s.db.ReadExec(ctx).QueryRowContext(ctx,
		`SELECT kind FROM tkg_workspaces WHERE tenant_id = ? AND id = ?`,
		rc.TenantID, rc.WorkspaceID,
	).Scan(&wsKind)

	vis := "team"
	if wsKind == "personal" && rc.AllowPrivateVault {
		vis = "private"
	}
	if v, ok := args["visibility"].(string); ok && (v == "private" || v == "team") {
		vis = v
	}

	return s.tasks.CreateTask(ctx, rc, task.CreateTaskInput{
		ListID:      strings.TrimSpace(listID),
		QuickInput:  strings.TrimSpace(qi),
		Title:       strings.TrimSpace(title),
		NotesMD:     strings.TrimSpace(notes),
		Visibility:  vis,
		Priority:    strings.TrimSpace(prio),
		EstimateMin: est,
		PlanDayYMD:  planDayYMD,
	})
}

func (s *Service) mcpUpdateTask(ctx context.Context, rc reqctx.RequestContext, args map[string]any) (*task.TaskDTO, error) {
	taskID, _ := args["taskId"].(string)
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, errs.New(422, "TKG_TASK_INVALID_INPUT", "MISSING_TASK_ID", "缺少 taskId 参数", false)
	}
	patch := map[string]any{}
	if v, ok := args["status"].(string); ok && strings.TrimSpace(v) != "" {
		patch["status"] = strings.TrimSpace(v)
	}
	if v, ok := args["title"].(string); ok && strings.TrimSpace(v) != "" {
		patch["title"] = strings.TrimSpace(v)
	}
	if v, ok := args["priority"].(string); ok && strings.TrimSpace(v) != "" {
		patch["priority"] = strings.TrimSpace(v)
	}
	if v, ok := args["notes"].(string); ok {
		patch["notesMd"] = v
	}
	if rawDay, hasDay := args["planDay"]; hasDay {
		sDay, _ := rawDay.(string)
		if strings.TrimSpace(sDay) == "" {
			patch["planDayYmd"] = 0
		} else {
			_, ymd, _ := parseDayArg(sDay, time.Now().In(cstLocation()))
			if ymd > 0 {
				patch["planDayYmd"] = ymd
			}
		}
	}
	if len(patch) == 0 {
		return nil, errs.New(422, "TKG_TASK_INVALID_INPUT", "EMPTY_PATCH", "请至少提供一个待更新字段", false)
	}
	tk, _, err := s.tasks.UpdateTask(ctx, rc, taskID, patch)
	return tk, err
}

func (s *Service) mcpListTimeblocks(ctx context.Context, rc reqctx.RequestContext, args map[string]any) (map[string]any, error) {
	nowCST := time.Now().In(cstLocation())
	dayRaw, _ := args["day"].(string)
	startYMD := ymdIntFromTime(nowCST)
	if strings.TrimSpace(dayRaw) != "" {
		if _, parsed, _ := parseDayArg(dayRaw, nowCST); parsed > 0 {
			startYMD = parsed
		}
	}
	days := 3
	if v, ok := args["days"].(float64); ok && v >= 1 && v <= 7 {
		days = int(v)
	}
	startTime, err := time.ParseInLocation("20060102", fmt.Sprintf("%08d", startYMD), cstLocation())
	if err != nil {
		startTime = nowCST
	}
	endYMD := ymdIntFromTime(startTime.AddDate(0, 0, days-1))

	visClause, visArgs := mcpVisibilitySQL(rc)
	qArgs := append([]any{rc.TenantID, rc.WorkspaceID, startYMD, endYMD}, visArgs...)
	rows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT id, task_id, block_kind, visibility, title, day_ymd, start_tick, end_tick, is_locked
		 FROM tkg_timeblocks
		 WHERE tenant_id = ? AND workspace_id = ? AND day_ymd >= ? AND day_ymd <= ? AND `+visClause+`
		 ORDER BY day_ymd ASC, start_tick ASC LIMIT 120`,
		qArgs...,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	blocks := []map[string]any{}
	for rows.Next() {
		var bid, bkind, vis, title string
		var tid sql.NullString
		var dayYMD, st, et, locked int
		if rows.Scan(&bid, &tid, &bkind, &vis, &title, &dayYMD, &st, &et, &locked) != nil {
			continue
		}
		item := map[string]any{
			"id":          bid,
			"title":       title,
			"blockKind":   bkind,
			"visibility":  vis,
			"day":         formatYMD(dayYMD),
			"dayYmd":      dayYMD,
			"startTime":   formatTickClock(st),
			"endTime":     formatTickClock(et),
			"durationMin": (et - st) * 15,
			"isLocked":    locked == 1,
		}
		if tid.Valid && tid.String != "" {
			item["taskId"] = tid.String
		}
		blocks = append(blocks, item)
	}

	return map[string]any{
		"today":      nowCST.Format("2006-01-02"),
		"fromDay":    formatYMD(startYMD),
		"toDay":      formatYMD(endYMD),
		"total":      len(blocks),
		"timeblocks": blocks,
	}, nil
}

func parseClockToTick(raw string) (int16, bool) {
	s := strings.TrimSpace(raw)
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		return 0, false
	}
	h, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	m, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || h < 0 || h > 24 || m < 0 || m >= 60 {
		return 0, false
	}
	totalMin := h*60 + m
	if totalMin > 24*60 {
		return 0, false
	}
	return int16(totalMin / 15), true
}

func parseTickArg(args map[string]any, clockKey, tickKey string) (int16, bool) {
	if raw, ok := args[clockKey].(string); ok && strings.TrimSpace(raw) != "" {
		if t, ok := parseClockToTick(raw); ok {
			return t, true
		}
	}
	if v, ok := args[tickKey].(float64); ok {
		iv := int(v)
		if iv >= 0 && iv <= 96 {
			return int16(iv), true
		}
	}
	return 0, false
}

func (s *Service) mcpWorkspaceKind(ctx context.Context, rc reqctx.RequestContext) string {
	var wsKind string
	_ = s.db.ReadExec(ctx).QueryRowContext(ctx,
		`SELECT kind FROM tkg_workspaces WHERE tenant_id = ? AND id = ?`,
		rc.TenantID, rc.WorkspaceID,
	).Scan(&wsKind)
	if wsKind == "" {
		wsKind = "personal"
	}
	return wsKind
}

func (s *Service) mcpDeleteTask(ctx context.Context, rc reqctx.RequestContext, args map[string]any) (map[string]any, error) {
	taskID, _ := args["taskId"].(string)
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, errs.New(422, "TKG_TASK_INVALID_INPUT", "MISSING_TASK_ID", "缺少 taskId 参数", false)
	}
	if err := s.tasks.DeleteTask(ctx, rc, taskID); err != nil {
		return nil, err
	}
	return map[string]any{"deleted": true, "taskId": taskID}, nil
}

func (s *Service) mcpManageChecklist(ctx context.Context, rc reqctx.RequestContext, args map[string]any) (map[string]any, error) {
	taskID, _ := args["taskId"].(string)
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, errs.New(422, "TKG_TASK_INVALID_INPUT", "MISSING_TASK_ID", "缺少 taskId 参数", false)
	}
	action, _ := args["action"].(string)
	action = strings.ToLower(strings.TrimSpace(action))
	if action == "" {
		action = "list"
	}

	switch action {
	case "list":
		tk, err := s.tasks.GetTask(ctx, rc, taskID)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"taskId":      tk.ID,
			"title":       tk.Title,
			"progressPct": tk.ProgressPct,
			"checklists":  tk.Checklists,
		}, nil
	case "add":
		title, _ := args["title"].(string)
		est := 0
		if v, ok := args["estimateMin"].(float64); ok && v > 0 {
			est = int(v)
		}
		item, pct, err := s.tasks.AddChecklist(ctx, rc, taskID, title, est)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"action":      "add",
			"taskId":      taskID,
			"item":        item,
			"progressPct": pct,
		}, nil
	case "toggle":
		itemID, _ := args["itemId"].(string)
		itemID = strings.TrimSpace(itemID)
		if itemID == "" {
			return nil, errs.New(422, "TKG_TASK_INVALID_INPUT", "MISSING_ITEM_ID", "toggle 操作需要 itemId 参数", false)
		}
		checked, ok := args["checked"].(bool)
		if !ok {
			if c2, ok2 := args["isChecked"].(bool); ok2 {
				checked = c2
			} else {
				checked = true
			}
		}
		item, pct, _, err := s.tasks.ToggleChecklist(ctx, rc, taskID, itemID, checked)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"action":      "toggle",
			"taskId":      taskID,
			"item":        item,
			"progressPct": pct,
		}, nil
	case "delete":
		itemID, _ := args["itemId"].(string)
		itemID = strings.TrimSpace(itemID)
		if itemID == "" {
			return nil, errs.New(422, "TKG_TASK_INVALID_INPUT", "MISSING_ITEM_ID", "delete 操作需要 itemId 参数", false)
		}
		pct, err := s.tasks.DeleteChecklist(ctx, rc, taskID, itemID)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"action":      "delete",
			"taskId":      taskID,
			"itemId":      itemID,
			"deleted":     true,
			"progressPct": pct,
		}, nil
	default:
		return nil, errs.New(422, "TKG_TASK_INVALID_INPUT", "INVALID_ACTION", "action 仅支持 list / add / toggle / delete", false)
	}
}

func (s *Service) mcpListLists(ctx context.Context, rc reqctx.RequestContext) (map[string]any, error) {
	lists, err := s.tasks.ListLists(ctx, rc)
	if err != nil {
		return nil, err
	}
	active := make([]task.ListDTO, 0, len(lists))
	for _, l := range lists {
		if !l.IsArchived {
			active = append(active, l)
		}
	}
	return map[string]any{
		"workspaceId": rc.WorkspaceID,
		"total":       len(active),
		"lists":       active,
	}, nil
}

func (s *Service) mcpCreateList(ctx context.Context, rc reqctx.RequestContext, args map[string]any) (*task.ListDTO, error) {
	name, _ := args["name"].(string)
	colorHex, _ := args["colorHex"].(string)
	vis, _ := args["visibility"].(string)
	vis = strings.ToLower(strings.TrimSpace(vis))
	kind := "personal"
	if vis == "team" {
		kind = "team"
	} else if vis == "private" || vis == "personal" {
		kind = "personal"
	} else if s.mcpWorkspaceKind(ctx, rc) == "team" {
		kind = "team"
	}
	return s.tasks.CreateList(ctx, rc, name, kind, colorHex)
}

func (s *Service) mcpCreateTimeblock(ctx context.Context, rc reqctx.RequestContext, args map[string]any) (map[string]any, error) {
	nowCST := time.Now().In(cstLocation())
	dayYMD := ymdIntFromTime(nowCST)
	if dayRaw, ok := args["day"].(string); ok && strings.TrimSpace(dayRaw) != "" {
		if _, parsed, _ := parseDayArg(dayRaw, nowCST); parsed > 0 {
			dayYMD = parsed
		}
	}
	st, ok1 := parseTickArg(args, "startTime", "startTick")
	et, ok2 := parseTickArg(args, "endTime", "endTick")
	if !ok1 || !ok2 || et <= st {
		return nil, errs.New(422, "TKG_TIMEBLOCK_INVALID", "INVALID_TIME_RANGE", "请提供有效的 startTime/endTime（HH:MM，15分钟粒度）或 startTick/endTick，且结束时间晚于开始时间", false)
	}
	title, _ := args["title"].(string)
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, errs.New(422, "TKG_TIMEBLOCK_INVALID", "MISSING_TITLE", "时间块标题 title 不能为空", false)
	}
	var taskIDPtr *string
	if tid, ok := args["taskId"].(string); ok && strings.TrimSpace(tid) != "" {
		trimmed := strings.TrimSpace(tid)
		taskIDPtr = &trimmed
	}
	bkind, _ := args["blockKind"].(string)
	if strings.TrimSpace(bkind) == "" {
		bkind = "task_exec"
	}
	vis, _ := args["visibility"].(string)
	vis = strings.ToLower(strings.TrimSpace(vis))
	if vis != "private" && vis != "team" {
		if s.mcpWorkspaceKind(ctx, rc) == "personal" && rc.AllowPrivateVault {
			vis = "private"
		} else {
			vis = "team"
		}
	}
	colorHex, _ := args["colorHex"].(string)
	tb, err := s.focus.CreateTimeblock(ctx, rc, taskIDPtr, bkind, vis, title, dayYMD, st, et, colorHex)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"timeblock":   tb,
		"day":         formatYMD(tb.DayYMD),
		"startTime":   formatTickClock(int(tb.StartTick)),
		"endTime":     formatTickClock(int(tb.EndTick)),
		"durationMin": int(tb.EndTick-tb.StartTick) * 15,
	}, nil
}

func (s *Service) mcpUpdateOrDeleteTimeblock(ctx context.Context, rc reqctx.RequestContext, args map[string]any) (map[string]any, error) {
	blockID, _ := args["blockId"].(string)
	blockID = strings.TrimSpace(blockID)
	if blockID == "" {
		return nil, errs.New(422, "TKG_TIMEBLOCK_INVALID", "MISSING_BLOCK_ID", "缺少 blockId 参数", false)
	}
	action, _ := args["action"].(string)
	action = strings.ToLower(strings.TrimSpace(action))
	if action == "" {
		action = "update"
	}
	switch action {
	case "delete":
		if err := s.focus.DeleteTimeblock(ctx, rc, blockID); err != nil {
			return nil, err
		}
		return map[string]any{"action": "delete", "deleted": true, "blockId": blockID}, nil
	case "update":
		var dayPtr *int
		if dayRaw, ok := args["day"].(string); ok && strings.TrimSpace(dayRaw) != "" {
			if _, parsed, _ := parseDayArg(dayRaw, time.Now().In(cstLocation())); parsed > 0 {
				dayPtr = &parsed
			}
		}
		var stPtr, etPtr *int16
		if st, ok := parseTickArg(args, "startTime", "startTick"); ok {
			stPtr = &st
		}
		if et, ok := parseTickArg(args, "endTime", "endTick"); ok {
			etPtr = &et
		}
		var lockPtr *bool
		if lv, ok := args["isLocked"].(bool); ok {
			lockPtr = &lv
		} else if lv2, ok2 := args["locked"].(bool); ok2 {
			lockPtr = &lv2
		}
		var titlePtr *string
		if tv, ok := args["title"].(string); ok && strings.TrimSpace(tv) != "" {
			trimmed := strings.TrimSpace(tv)
			titlePtr = &trimmed
		}
		tb, _, err := s.focus.PatchTimeblock(ctx, rc, blockID, dayPtr, stPtr, etPtr, lockPtr, titlePtr)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"action":      "update",
			"timeblock":   tb,
			"day":         formatYMD(tb.DayYMD),
			"startTime":   formatTickClock(int(tb.StartTick)),
			"endTime":     formatTickClock(int(tb.EndTick)),
			"durationMin": int(tb.EndTick-tb.StartTick) * 15,
		}, nil
	default:
		return nil, errs.New(422, "TKG_TIMEBLOCK_INVALID", "INVALID_ACTION", "action 仅支持 update / delete", false)
	}
}

func (s *Service) mcpApplyAutoTimebox(ctx context.Context, rc reqctx.RequestContext, args map[string]any) (map[string]any, error) {
	nowCST := time.Now().In(cstLocation())
	startYMD := 0
	if dayRaw, ok := args["day"].(string); ok && strings.TrimSpace(dayRaw) != "" {
		if _, parsed, _ := parseDayArg(dayRaw, nowCST); parsed > 0 {
			startYMD = parsed
		}
	}
	horizon := 1
	if v, ok := args["horizonDays"].(float64); ok && v >= 1 && v <= 7 {
		horizon = int(v)
	}
	includePrivate := rc.AllowPrivateVault
	if v, ok := args["includePrivate"].(bool); ok {
		includePrivate = v && rc.AllowPrivateVault
	}
	placed, spills, err := s.focus.AutoSolveTimeboxes(ctx, rc, startYMD, horizon, includePrivate, true)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"applied":     true,
		"today":       nowCST.Format("2006-01-02"),
		"horizonDays": horizon,
		"placedCount": len(placed),
		"placed":      placed,
		"spills":      spills,
	}, nil
}

func (s *Service) mcpListHabits(ctx context.Context, rc reqctx.RequestContext) (map[string]any, error) {
	habits, todayYMD, err := s.focus.ListHabits(ctx, rc)
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(habits))
	for _, h := range habits {
		todayCount := h.Logs[todayYMD]
		items = append(items, map[string]any{
			"id":            h.ID,
			"title":         h.Title,
			"icon":          h.Icon,
			"colorHex":      h.ColorHex,
			"goalPerDay":    h.GoalPerDay,
			"unitLabel":     h.UnitLabel,
			"todayCount":    todayCount,
			"doneToday":     todayCount >= h.GoalPerDay,
			"currentStreak": h.CurrentStreak,
			"bestStreak":    h.BestStreak,
			"totalDays":     h.TotalDays,
		})
	}
	return map[string]any{
		"today":  formatYMD(todayYMD),
		"total":  len(items),
		"habits": items,
	}, nil
}

func (s *Service) mcpCreateHabit(ctx context.Context, rc reqctx.RequestContext, args map[string]any) (*focus.HabitDTO, error) {
	title, _ := args["title"].(string)
	icon, _ := args["icon"].(string)
	colorHex, _ := args["colorHex"].(string)
	unitLabel, _ := args["unitLabel"].(string)
	goal := 1
	if v, ok := args["goalPerDay"].(float64); ok && v >= 1 {
		goal = int(v)
	}
	freq := 127
	if v, ok := args["freqMask"].(float64); ok && v > 0 && v <= 127 {
		freq = int(v)
	}
	return s.focus.CreateHabit(ctx, rc, focus.CreateHabitInput{
		Title:      title,
		Icon:       icon,
		ColorHex:   colorHex,
		FreqMask:   freq,
		GoalPerDay: goal,
		UnitLabel:  unitLabel,
	})
}

func (s *Service) mcpCheckinHabit(ctx context.Context, rc reqctx.RequestContext, args map[string]any) (map[string]any, error) {
	habitID, _ := args["habitId"].(string)
	habitID = strings.TrimSpace(habitID)
	if habitID == "" {
		return nil, errs.New(422, "TKG_HABIT_INVALID_INPUT", "MISSING_HABIT_ID", "缺少 habitId 参数", false)
	}
	nowCST := time.Now().In(cstLocation())
	dayYMD := ymdIntFromTime(nowCST)
	if dayRaw, ok := args["day"].(string); ok && strings.TrimSpace(dayRaw) != "" {
		if _, parsed, _ := parseDayArg(dayRaw, nowCST); parsed > 0 {
			dayYMD = parsed
		}
	}
	var setCount *int
	if v, ok := args["count"].(float64); ok && v >= 0 {
		iv := int(v)
		setCount = &iv
	}
	nextCount, err := s.focus.CheckinHabit(ctx, rc, habitID, dayYMD, setCount)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"habitId":   habitID,
		"day":       formatYMD(dayYMD),
		"doneCount": nextCount,
	}, nil
}

func (s *Service) mcpManageNotes(ctx context.Context, rc reqctx.RequestContext, args map[string]any) (map[string]any, error) {
	action, _ := args["action"].(string)
	action = strings.ToLower(strings.TrimSpace(action))
	if action == "" {
		action = "list"
	}
	switch action {
	case "list":
		active, torn, err := s.focus.ListStickyNotes(ctx, rc)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"total":       len(active),
			"activeNotes": active,
			"tornCount":   len(torn),
		}, nil
	case "create":
		title, _ := args["title"].(string)
		content, _ := args["content"].(string)
		colorKey, _ := args["colorKey"].(string)
		styleKind, _ := args["styleKind"].(string)
		shapeKind, _ := args["shapeKind"].(string)
		note, err := s.focus.CreateStickyNote(ctx, rc, focus.CreateStickyNoteInput{
			Title:     title,
			Content:   content,
			ColorKey:  colorKey,
			StyleKind: styleKind,
			ShapeKind: shapeKind,
		})
		if err != nil {
			return nil, err
		}
		return map[string]any{"action": "create", "note": note}, nil
	case "update":
		noteID, _ := args["noteId"].(string)
		noteID = strings.TrimSpace(noteID)
		if noteID == "" {
			return nil, errs.New(422, "TKG_NOTE_INVALID", "MISSING_NOTE_ID", "update 操作需要 noteId 参数", false)
		}
		var in focus.PatchStickyNoteInput
		if v, ok := args["title"].(string); ok {
			in.Title = &v
		}
		if v, ok := args["content"].(string); ok {
			in.Content = &v
		}
		if v, ok := args["colorKey"].(string); ok {
			in.ColorKey = &v
		}
		if v, ok := args["pinned"].(bool); ok {
			in.Pinned = &v
		}
		note, err := s.focus.PatchStickyNote(ctx, rc, noteID, in)
		if err != nil {
			return nil, err
		}
		return map[string]any{"action": "update", "note": note}, nil
	case "delete":
		noteID, _ := args["noteId"].(string)
		noteID = strings.TrimSpace(noteID)
		if noteID == "" {
			return nil, errs.New(422, "TKG_NOTE_INVALID", "MISSING_NOTE_ID", "delete 操作需要 noteId 参数", false)
		}
		if err := s.focus.DeleteStickyNotePermanent(ctx, rc, noteID); err != nil {
			return nil, err
		}
		return map[string]any{"action": "delete", "deleted": true, "noteId": noteID}, nil
	default:
		return nil, errs.New(422, "TKG_NOTE_INVALID", "INVALID_ACTION", "action 仅支持 list / create / update / delete", false)
	}
}

func (s *Service) mcpGetFocusSummary(ctx context.Context, rc reqctx.RequestContext) (*focus.FocusOverviewDTO, error) {
	return s.focus.ListFocusLogs(ctx, rc)
}

func mcpToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "list_tasks",
			"description": "列出当前绑定工作空间的待办与任务详情（含计划日期、截止时间、清单、标签、备注与子步骤）。支持按日期（today/tomorrow/week/YYYY-MM-DD/all）、状态或关键字筛选。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"day":     map[string]string{"type": "string", "description": "日期筛选：all（默认全部）、today（今日）、tomorrow（明日）、week（未来7天）或 YYYY-MM-DD"},
					"status":  map[string]string{"type": "string", "description": "状态筛选：open（默认未完成）、done（已完成）、all（全部）"},
					"keyword": map[string]string{"type": "string", "description": "按任务标题、备注或标签关键字筛选"},
					"limit":   map[string]string{"type": "integer", "description": "最多返回条数（默认 50，上限 100）"},
				},
			},
		},
		{
			"name":        "quick_create_task",
			"description": "使用中英双语自然语言快录（如“明天下午3点 去海开会 ~45m !p1 #会议”）或结构化参数在当前空间创建任务。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"quickInput":  map[string]string{"type": "string", "description": "自然语言快录文本，自动识别日期、优先级、估时与 #标签"},
					"title":       map[string]string{"type": "string", "description": "任务标题（与 quickInput 二选一）"},
					"priority":    map[string]string{"type": "string", "description": "优先级：p0 / p1 / p2 / p3"},
					"planDay":     map[string]string{"type": "string", "description": "计划日期 YYYY-MM-DD 或 today / tomorrow"},
					"estimateMin": map[string]string{"type": "integer", "description": "预估时长（分钟）"},
					"notes":       map[string]string{"type": "string", "description": "备注说明"},
					"listId":      map[string]string{"type": "string", "description": "可选目标清单 ID"},
				},
			},
		},
		{
			"name":        "update_task",
			"description": "更新指定任务的状态（如标为已完成 done / 进行中 doing / 待办 todo）、标题、优先级、计划日期或备注。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"taskId":   map[string]string{"type": "string", "description": "任务 ID（来自 list_tasks）"},
					"status":   map[string]string{"type": "string", "description": "新状态：triage / todo / doing / blocked / done / cancelled"},
					"title":    map[string]string{"type": "string", "description": "新标题"},
					"priority": map[string]string{"type": "string", "description": "新优先级：p0 / p1 / p2 / p3"},
					"planDay":  map[string]string{"type": "string", "description": "新计划日期 YYYY-MM-DD（传空字符串清除）"},
					"notes":    map[string]string{"type": "string", "description": "新备注"},
				},
				"required": []string{"taskId"},
			},
		},
		{
			"name":        "delete_task",
			"description": "删除指定任务及其关联子步骤与时间块引用。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"taskId": map[string]string{"type": "string", "description": "待删除的任务 ID"},
				},
				"required": []string{"taskId"},
			},
		},
		{
			"name":        "manage_checklist",
			"description": "管理任务的防拖延子步骤清单：查看（list）、新增（add）、勾选/取消（toggle）或删除（delete）子步骤，并自动同步任务进度百分比。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"taskId":      map[string]string{"type": "string", "description": "所属任务 ID"},
					"action":      map[string]any{"type": "string", "enum": []string{"list", "add", "toggle", "delete"}, "description": "操作类型，默认 list"},
					"itemId":      map[string]string{"type": "string", "description": "toggle 或 delete 必填的子步骤 ID"},
					"title":       map[string]string{"type": "string", "description": "add 必填的子步骤标题"},
					"checked":     map[string]string{"type": "boolean", "description": "toggle 时的勾选状态（true/false）"},
					"estimateMin": map[string]string{"type": "integer", "description": "add 时可选的子步骤预估分钟数"},
				},
				"required": []string{"taskId"},
			},
		},
		{
			"name":        "list_lists",
			"description": "列出当前空间内所有未归档的任务清单（含清单 ID、名称、可见性与颜色）。",
			"inputSchema": map[string]any{"type": "object"},
		},
		{
			"name":        "create_list",
			"description": "在当前空间新建自定义任务清单（如“Q1 发版清单”）。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":       map[string]string{"type": "string", "description": "清单名称（<=80 字符）"},
					"colorHex":   map[string]string{"type": "string", "description": "可选颜色色值，如 #4f46e5"},
					"visibility": map[string]any{"type": "string", "enum": []string{"private", "team"}, "description": "可选可见性：默认个人空间为 private、团队空间为 team"},
				},
				"required": []string{"name"},
			},
		},
		{
			"name":        "list_timeblocks",
			"description": "列出当前绑定空间已排程的 15 分钟专注时间块（默认今天起 3 天）。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"day":  map[string]string{"type": "string", "description": "起始日期：today（默认）、tomorrow 或 YYYY-MM-DD"},
					"days": map[string]string{"type": "integer", "description": "查询天数（1..7，默认 3）"},
				},
			},
		},
		{
			"name":        "create_timeblock",
			"description": "在指定日期时段创建 15 分钟粒度的专注时间块（可关联任务）。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title":     map[string]string{"type": "string", "description": "时间块标题"},
					"day":       map[string]string{"type": "string", "description": "日期：today（默认）、tomorrow 或 YYYY-MM-DD"},
					"startTime": map[string]string{"type": "string", "description": "开始时间 HH:MM（15 分钟步进，如 09:30）"},
					"endTime":   map[string]string{"type": "string", "description": "结束时间 HH:MM（15 分钟步进，如 10:30）"},
					"taskId":    map[string]string{"type": "string", "description": "可选关联的任务 ID"},
					"blockKind": map[string]any{"type": "string", "enum": []string{"task_exec", "fixed_event", "focus_buffer"}, "description": "时间块类型，默认 task_exec"},
					"colorHex":  map[string]string{"type": "string", "description": "可选色值，如 #4f46e5"},
				},
				"required": []string{"title", "startTime", "endTime"},
			},
		},
		{
			"name":        "update_or_delete_timeblock",
			"description": "调整已有时间块的日期、起止时段、标题或锁定状态，或删除时间块。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"blockId":   map[string]string{"type": "string", "description": "时间块 ID"},
					"action":    map[string]any{"type": "string", "enum": []string{"update", "delete"}, "description": "操作类型：update（默认）或 delete"},
					"day":       map[string]string{"type": "string", "description": "新日期 today/tomorrow/YYYY-MM-DD"},
					"startTime": map[string]string{"type": "string", "description": "新开始时间 HH:MM"},
					"endTime":   map[string]string{"type": "string", "description": "新结束时间 HH:MM"},
					"title":     map[string]string{"type": "string", "description": "新标题"},
					"isLocked":  map[string]string{"type": "boolean", "description": "是否锁定（自动排程不移动已锁定时间块）"},
				},
				"required": []string{"blockId"},
			},
		},
		{
			"name":        "auto_timebox_preview",
			"description": "基于 15 分钟时间块引擎预览今日及未来 3 天自动排程方案（Dry-Run，不修改数据）。",
			"inputSchema": map[string]any{"type": "object"},
		},
		{
			"name":        "apply_auto_timebox",
			"description": "运行 15 分钟智能自动排程并将生成的时间块正式落盘写入日程（自动避让已锁定时间块与午休）。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"day":            map[string]string{"type": "string", "description": "起始日期：today（默认）、tomorrow 或 YYYY-MM-DD"},
					"horizonDays":    map[string]string{"type": "integer", "description": "排程天数（1..7，默认 1）"},
					"includePrivate": map[string]string{"type": "boolean", "description": "是否纳入个人私密任务（默认随令牌权限）"},
				},
			},
		},
		{
			"name":        "list_habits",
			"description": "查看当前空间下的所有习惯及今日打卡完成情况、当前连续天数与历史最长连续天数。",
			"inputSchema": map[string]any{"type": "object"},
		},
		{
			"name":        "create_habit",
			"description": "创建一个新的日常习惯打卡项（支持自定义每日目标次数与单位）。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title":      map[string]string{"type": "string", "description": "习惯名称（如“每日阅读 30 分钟”）"},
					"goalPerDay": map[string]string{"type": "integer", "description": "每日目标次数（默认 1）"},
					"unitLabel":  map[string]string{"type": "string", "description": "计数单位（默认“次”）"},
					"colorHex":   map[string]string{"type": "string", "description": "可选颜色色值"},
					"icon":       map[string]string{"type": "string", "description": "可选图标名"},
				},
				"required": []string{"title"},
			},
		},
		{
			"name":        "checkin_habit",
			"description": "为指定习惯打卡（默认今日 +1 次；传 count=0 可取消当日打卡，或传指定目标次数）。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"habitId": map[string]string{"type": "string", "description": "习惯 ID（来自 list_habits）"},
					"day":     map[string]string{"type": "string", "description": "打卡日期：today（默认）或 YYYY-MM-DD"},
					"count":   map[string]string{"type": "integer", "description": "可选：直接设置当日完成次数（0 表示清空）；省略则在当前次数上 +1"},
				},
				"required": []string{"habitId"},
			},
		},
		{
			"name":        "manage_notes",
			"description": "读写事格“随手贴”灵感便签：列出（list）、新建（create）、更新（update）或删除（delete）。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"action":    map[string]any{"type": "string", "enum": []string{"list", "create", "update", "delete"}, "description": "操作类型，默认 list"},
					"noteId":    map[string]string{"type": "string", "description": "update/delete 必填的便签 ID"},
					"title":     map[string]string{"type": "string", "description": "便签标题"},
					"content":   map[string]string{"type": "string", "description": "便签正文内容"},
					"colorKey":  map[string]string{"type": "string", "description": "可选纸张配色（如 butter/mint/sky/lavender/peach）"},
					"styleKind": map[string]any{"type": "string", "enum": []string{"classic", "washi", "pushpin", "polaroid", "kraft", "glass", "illustrated"}, "description": "可选便签材质风格"},
					"pinned":    map[string]string{"type": "boolean", "description": "update 时可选置顶开关"},
				},
			},
		},
		{
			"name":        "get_focus_summary",
			"description": "读取今日、本周与累计番茄专注分钟数及最近专注记录，用于生成每日/每周复盘。",
			"inputSchema": map[string]any{"type": "object"},
		},
	}
}

func (s *Service) dispatchMCPTool(ctx context.Context, rc reqctx.RequestContext, name string, args map[string]any) (any, error) {
	needRead := func() error {
		if !rc.HasScope("task:read") {
			return errs.New(403, "TKG_AUTH_FORBIDDEN", "SCOPE_DENIED", "缺少 task:read 读取权限", false)
		}
		return nil
	}
	needWrite := func() error {
		if !rc.HasScope("task:write") {
			return errs.New(403, "TKG_AUTH_FORBIDDEN", "SCOPE_DENIED", "缺少 task:write 写入权限", false)
		}
		return nil
	}
	switch name {
	case "list_tasks":
		if err := needRead(); err != nil {
			return nil, err
		}
		return s.mcpListTasks(ctx, rc, args)
	case "quick_create_task":
		if err := needWrite(); err != nil {
			return nil, err
		}
		return s.mcpCreateTask(ctx, rc, args)
	case "update_task":
		if err := needWrite(); err != nil {
			return nil, err
		}
		return s.mcpUpdateTask(ctx, rc, args)
	case "delete_task":
		if err := needWrite(); err != nil {
			return nil, err
		}
		return s.mcpDeleteTask(ctx, rc, args)
	case "manage_checklist":
		act, _ := args["action"].(string)
		if act == "" || strings.EqualFold(strings.TrimSpace(act), "list") {
			if err := needRead(); err != nil {
				return nil, err
			}
		} else {
			if err := needWrite(); err != nil {
				return nil, err
			}
		}
		return s.mcpManageChecklist(ctx, rc, args)
	case "list_lists":
		if err := needRead(); err != nil {
			return nil, err
		}
		return s.mcpListLists(ctx, rc)
	case "create_list":
		if err := needWrite(); err != nil {
			return nil, err
		}
		return s.mcpCreateList(ctx, rc, args)
	case "list_timeblocks":
		if err := needRead(); err != nil {
			return nil, err
		}
		return s.mcpListTimeblocks(ctx, rc, args)
	case "create_timeblock":
		if err := needWrite(); err != nil {
			return nil, err
		}
		return s.mcpCreateTimeblock(ctx, rc, args)
	case "update_or_delete_timeblock":
		if err := needWrite(); err != nil {
			return nil, err
		}
		return s.mcpUpdateOrDeleteTimeblock(ctx, rc, args)
	case "auto_timebox_preview":
		if err := needRead(); err != nil {
			return nil, err
		}
		placed, spills, err := s.focus.AutoSolveTimeboxes(ctx, rc, 0, 3, rc.AllowPrivateVault, false)
		if err != nil {
			return nil, err
		}
		nowCST := time.Now().In(cstLocation())
		return map[string]any{
			"today":  nowCST.Format("2006-01-02"),
			"placed": placed,
			"spills": spills,
		}, nil
	case "apply_auto_timebox":
		if err := needWrite(); err != nil {
			return nil, err
		}
		return s.mcpApplyAutoTimebox(ctx, rc, args)
	case "list_habits":
		if err := needRead(); err != nil {
			return nil, err
		}
		return s.mcpListHabits(ctx, rc)
	case "create_habit":
		if err := needWrite(); err != nil {
			return nil, err
		}
		return s.mcpCreateHabit(ctx, rc, args)
	case "checkin_habit":
		if err := needWrite(); err != nil {
			return nil, err
		}
		return s.mcpCheckinHabit(ctx, rc, args)
	case "manage_notes":
		act, _ := args["action"].(string)
		if act == "" || strings.EqualFold(strings.TrimSpace(act), "list") {
			if err := needRead(); err != nil {
				return nil, err
			}
		} else {
			if err := needWrite(); err != nil {
				return nil, err
			}
		}
		return s.mcpManageNotes(ctx, rc, args)
	case "get_focus_summary":
		if err := needRead(); err != nil {
			return nil, err
		}
		return s.mcpGetFocusSummary(ctx, rc)
	default:
		return nil, errs.New(404, "TKG_MCP_UNKNOWN_TOOL", "UNKNOWN_TOOL", "unknown tool: "+name, false)
	}
}
