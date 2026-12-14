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
