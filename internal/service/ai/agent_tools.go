package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"taskgrid/internal/domain/sched"
	"taskgrid/internal/platform/id"
	"taskgrid/internal/reactagent"
)

func (r *AgentRun) buildTools() []reactagent.ToolSpec {
	return []reactagent.ToolSpec{
		r.toolWorkspaceOverview(),
		r.toolListTasks(),
		r.toolGetTaskDetail(),
		r.toolListTimeblocks(),
		r.toolPreviewAutoTimebox(),
		r.toolListFocusAndHabits(),
		r.toolListStickyNotes(),
		r.toolParseQuickInput(),
		r.toolStageActions(),
		r.toolProposeActions(),
		r.toolGenerateStandupReport(),
	}
}

func schemaMap(raw string) map[string]any {
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil || m == nil {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	return m
}

func makeTool(name, desc, schemaJSON string, fn func(ctx context.Context, raw json.RawMessage) (reactagent.ToolResult, error)) reactagent.ToolSpec {
	return reactagent.ToolSpec{
		Name:        name,
		Description: desc,
		Parameters:  schemaMap(schemaJSON),
		Execute: func(ctx context.Context, call reactagent.ToolCall, _ reactagent.ToolUpdateEmitter) (reactagent.ToolResult, error) {
			res, err := fn(ctx, call.Arguments)
			res.ToolCallID = call.ID
			res.ToolName = name
			if err != nil {
				res.IsError = true
				if res.Content == "" {
					res.Content = err.Error()
				}
				return res, nil
			}
			return res, nil
		},
	}
}

func toolJSON(v any) (reactagent.ToolResult, error) {
	b, _ := json.Marshal(v)
	return reactagent.ToolResult{Content: string(b)}, nil
}

func toolErr(msg string) (reactagent.ToolResult, error) {
	return reactagent.ToolResult{Content: msg, IsError: true}, nil
}

// visibilitySQL returns the strict privacy-fenced SQL clause + extra args for the active run.
func (r *AgentRun) visibilitySQL() (string, []any) {
	if r.visibilityScope == "team" || !r.rc.AllowPrivateVault {
		return "visibility = 'team'", nil
	}
	return "(visibility = 'team' OR (visibility = 'private' AND owner_user_id = ?))", []any{r.rc.ActorID}
}

func tickToHHMM(tick int16) string {
	if tick < 0 {
		tick = 0
	}
	if tick > 96 {
		tick = 96
	}
	mins := int(tick) * 15
	return fmt.Sprintf("%02d:%02d", mins/60, mins%60)
}

func (r *AgentRun) toolWorkspaceOverview() reactagent.ToolSpec {
	return makeTool(
		"workspace_overview",
		"Read workspace settings (capacity, workday/break hours), lists, members, task status breakdown, and today's focus summary.",
		`{"type":"object","properties":{}}`,
		func(ctx context.Context, _ json.RawMessage) (reactagent.ToolResult, error) {
			var capMin, wsStart, wsEnd, brStart, brEnd int
			_ = r.svc.db.ReadExec(ctx).QueryRowContext(ctx,
				`SELECT daily_capacity_min, workday_start_tick, workday_end_tick, break_start_tick, break_end_tick
				 FROM tkg_workspaces WHERE tenant_id = ? AND id = ?`,
				r.rc.TenantID, r.rc.WorkspaceID,
			).Scan(&capMin, &wsStart, &wsEnd, &brStart, &brEnd)

			lists, _ := r.svc.tasks.ListLists(ctx, r.rc)
			visLists := make([]map[string]any, 0, len(lists))
			for _, l := range lists {
				if r.visibilityScope == "team" && l.Visibility != "team" {
					continue
				}
				visLists = append(visLists, map[string]any{
					"id": l.ID, "name": l.Name, "kind": l.Kind, "visibility": l.Visibility,
				})
			}

			visClause, visArgs := r.visibilitySQL()
			qArgs := append([]any{r.rc.TenantID, r.rc.WorkspaceID}, visArgs...)
			statusCounts := map[string]int{}
			total := 0
			rows, err := r.svc.db.ReadExec(ctx).QueryContext(ctx,
				`SELECT status, COUNT(*) FROM tkg_tasks WHERE tenant_id = ? AND workspace_id = ? AND `+visClause+` GROUP BY status`,
				qArgs...,
			)
			if err == nil {
				defer rows.Close()
				for rows.Next() {
					var st string
					var cnt int
					if rows.Scan(&st, &cnt) == nil {
						statusCounts[st] = cnt
						total += cnt
					}
				}
			}

			members, _ := r.svc.auth.ListWorkspaceMembers(ctx, r.rc.TenantID, r.rc.WorkspaceID)
			mOut := make([]map[string]any, 0, len(members))
			for _, m := range members {
				mOut = append(mOut, map[string]any{"userId": m.UserID, "displayName": m.DisplayName, "role": m.Role})
			}

			todayYMD, _ := todayCSTString()
			focusOv, _ := r.svc.focus.ListFocusLogs(ctx, r.rc)
			todayFocus := 0
			weekFocus := 0
			if focusOv != nil {
				todayFocus = focusOv.TodayFocusMin
				weekFocus = focusOv.WeekFocusMin
			}

			return toolJSON(map[string]any{
				"workspaceId":      r.rc.WorkspaceID,
				"name":             r.workspaceName,
				"kind":             r.workspaceKind,
				"visibilityScope":  r.visibilityScope,
				"todayYmd":         todayYMD,
				"dailyCapacityMin": capMin,
				"workday":          fmt.Sprintf("%s-%s (tick %d..%d)", tickToHHMM(int16(wsStart)), tickToHHMM(int16(wsEnd)), wsStart, wsEnd),
				"lunchBreak":       fmt.Sprintf("%s-%s (tick %d..%d)", tickToHHMM(int16(brStart)), tickToHHMM(int16(brEnd)), brStart, brEnd),
				"taskTotal":        total,
				"statusCounts":     statusCounts,
				"lists":            visLists,
				"members":          mOut,
				"todayFocusMin":    todayFocus,
				"weekFocusMin":     weekFocus,
			})
		},
	)
}

func (r *AgentRun) toolListTasks() reactagent.ToolSpec {
	return makeTool(
		"list_tasks",
		"List tasks in the active workspace filtered by status, priority, listId, planDayYmd, or keyword. Strictly respects private/team visibility.",
		`{
			"type":"object",
			"properties":{
				"status":{"type":"string","enum":["all","open","triage","todo","doing","blocked","done","cancelled"],"description":"Filter by status. 'open' means triage/todo/doing/blocked."},
				"priority":{"type":"string","enum":["p0","p1","p2","p3"]},
				"listId":{"type":"string"},
				"planDayYmd":{"type":"integer","description":"YYYYMMDD date filter, e.g. 20261214"},
				"keyword":{"type":"string","description":"Substring match in title or tags"},
				"limit":{"type":"integer","description":"Max rows (default 40, max 80)"}
			}
		}`,
		func(ctx context.Context, raw json.RawMessage) (reactagent.ToolResult, error) {
			var args struct {
				Status     string `json:"status"`
				Priority   string `json:"priority"`
				ListID     string `json:"listId"`
				PlanDayYMD int    `json:"planDayYmd"`
				Keyword    string `json:"keyword"`
				Limit      int    `json:"limit"`
			}
			_ = json.Unmarshal(raw, &args)
			if args.Limit <= 0 || args.Limit > 80 {
				args.Limit = 40
			}

			visClause, visArgs := r.visibilitySQL()
			where := []string{"tenant_id = ?", "workspace_id = ?", visClause}
			qArgs := append([]any{r.rc.TenantID, r.rc.WorkspaceID}, visArgs...)

			switch strings.ToLower(strings.TrimSpace(args.Status)) {
			case "", "open":
				where = append(where, "status IN ('triage','todo','doing','blocked')")
			case "all":
			case "triage", "todo", "doing", "blocked", "done", "cancelled":
				where = append(where, "status = ?")
				qArgs = append(qArgs, strings.ToLower(strings.TrimSpace(args.Status)))
			}
			if args.Priority == "p0" || args.Priority == "p1" || args.Priority == "p2" || args.Priority == "p3" {
				where = append(where, "priority = ?")
				qArgs = append(qArgs, args.Priority)
			}
			if strings.TrimSpace(args.ListID) != "" {
				where = append(where, "list_id = ?")
				qArgs = append(qArgs, strings.TrimSpace(args.ListID))
			}
			if args.PlanDayYMD > 0 {
				where = append(where, "plan_day_ymd = ?")
				qArgs = append(qArgs, args.PlanDayYMD)
			}

			sqlStr := `SELECT id, list_id, visibility, title, status, priority, progress_pct, estimate_min, actual_focus_min, plan_day_ymd, blocked_reason, assignee_user_id, tags_json
			           FROM tkg_tasks WHERE ` + strings.Join(where, " AND ") + `
			           ORDER BY CASE priority WHEN 'p0' THEN 0 WHEN 'p1' THEN 1 WHEN 'p2' THEN 2 ELSE 3 END, updated_at_ms DESC LIMIT ?`
			qArgs = append(qArgs, args.Limit)

			rows, err := r.svc.db.ReadExec(ctx).QueryContext(ctx, sqlStr, qArgs...)
			if err != nil {
				return toolErr("查询任务失败：" + err.Error())
			}
			defer rows.Close()

			kw := strings.ToLower(strings.TrimSpace(args.Keyword))
			tasks := []map[string]any{}
			for rows.Next() {
				var tid, lid, vis, title, st, prio, blocked, tagsJSON string
				var pct, est, focusMin, planDay int
				var assignee *string
				if rows.Scan(&tid, &lid, &vis, &title, &st, &prio, &pct, &est, &focusMin, &planDay, &blocked, &assignee, &tagsJSON) != nil {
					continue
				}
				if kw != "" && !strings.Contains(strings.ToLower(title), kw) && !strings.Contains(strings.ToLower(tagsJSON), kw) {
					continue
				}
				var tags []string
				_ = json.Unmarshal([]byte(tagsJSON), &tags)
				item := map[string]any{
					"id": tid, "listId": lid, "visibility": vis, "title": title,
					"status": st, "priority": prio, "progressPct": pct,
					"estimateMin": est, "actualFocusMin": focusMin, "planDayYmd": planDay,
				}
				if blocked != "" {
					item["blockedReason"] = blocked
				}
				if assignee != nil && *assignee != "" {
					item["assigneeUserId"] = *assignee
				}
				if len(tags) > 0 {
					item["tags"] = tags
				}
				tasks = append(tasks, item)
			}
			return toolJSON(map[string]any{"count": len(tasks), "tasks": tasks})
		},
	)
}

func (r *AgentRun) toolGetTaskDetail() reactagent.ToolSpec {
	return makeTool(
		"get_task_detail",
		"Inspect full details of a task by its ID, including notes, checklists, estimate, progress, and blocked reason.",
		`{
			"type":"object",
			"properties":{"taskId":{"type":"string","description":"Task ID, e.g. tsk_..."}},
			"required":["taskId"]
		}`,
		func(ctx context.Context, raw json.RawMessage) (reactagent.ToolResult, error) {
			var args struct {
				TaskID string `json:"taskId"`
			}
			if err := json.Unmarshal(raw, &args); err != nil || strings.TrimSpace(args.TaskID) == "" {
				return toolErr("缺少有效的 taskId")
			}
			tk, err := r.svc.tasks.GetTask(ctx, r.rc, strings.TrimSpace(args.TaskID))
			if err != nil {
				return toolErr("无法读取该任务：任务不存在或无权访问")
			}
			if r.visibilityScope == "team" && tk.Visibility != "team" {
				return toolErr("团队视角下无法读取个人私密任务")
			}
			return toolJSON(tk)
		},
	)
}

func (r *AgentRun) toolListTimeblocks() reactagent.ToolSpec {
	return makeTool(
		"list_timeblocks",
		"List scheduled 15-minute timeblocks for a day range (default today through +2 days). Each tick = 15 minutes (36=09:00, 72=18:00).",
		`{
			"type":"object",
			"properties":{
				"startYmd":{"type":"integer","description":"Start date YYYYMMDD (default today)"},
				"endYmd":{"type":"integer","description":"End date YYYYMMDD (default startYmd + 2 days)"}
			}
		}`,
		func(ctx context.Context, raw json.RawMessage) (reactagent.ToolResult, error) {
			var args struct {
				StartYMD int `json:"startYmd"`
				EndYMD   int `json:"endYmd"`
			}
			_ = json.Unmarshal(raw, &args)
			today, _ := todayCSTString()
			if args.StartYMD <= 0 {
				args.StartYMD = today
			}
			if args.EndYMD < args.StartYMD {
				args.EndYMD = args.StartYMD + 2
			}
			visClause, visArgs := r.visibilitySQL()
			qArgs := append([]any{r.rc.TenantID, r.rc.WorkspaceID, args.StartYMD, args.EndYMD}, visArgs...)
			rows, err := r.svc.db.ReadExec(ctx).QueryContext(ctx,
				`SELECT id, task_id, block_kind, visibility, title, day_ymd, start_tick, end_tick, is_locked
				 FROM tkg_timeblocks
				 WHERE tenant_id = ? AND workspace_id = ? AND day_ymd >= ? AND day_ymd <= ? AND `+visClause+`
				 ORDER BY day_ymd ASC, start_tick ASC LIMIT 120`, qArgs...)
			if err != nil {
				return toolErr("查询时间块失败：" + err.Error())
			}
			defer rows.Close()
			blocks := []map[string]any{}
			for rows.Next() {
				var bid, kind, vis, title string
				var taskID *string
				var day, locked int
				var st, et int16
				if rows.Scan(&bid, &taskID, &kind, &vis, &title, &day, &st, &et, &locked) == nil {
					blocks = append(blocks, map[string]any{
						"id": bid, "taskId": taskID, "blockKind": kind, "visibility": vis,
						"title": title, "dayYmd": day, "startTick": st, "endTick": et,
						"timeRange":   fmt.Sprintf("%s-%s", tickToHHMM(st), tickToHHMM(et)),
						"durationMin": int(et-st) * 15, "isLocked": locked == 1,
					})
				}
			}
			return toolJSON(map[string]any{"count": len(blocks), "blocks": blocks})
		},
	)
}

func (r *AgentRun) toolPreviewAutoTimebox() reactagent.ToolSpec {
	return makeTool(
		"preview_auto_timebox",
		"Run TaskGrid's conflict-free 15-minute bitmap timebox solver (dry-run, does not write) to compute optimal timeblocks avoiding locked events and lunch break. Pass the results to stage_actions + propose_actions to let the user confirm.",
		`{
			"type":"object",
			"properties":{
				"startYmd":{"type":"integer","description":"Start date YYYYMMDD (0 = today)"},
				"horizonDays":{"type":"integer","description":"Planning horizon in days (1..7, default 3)"}
			}
		}`,
		func(ctx context.Context, raw json.RawMessage) (reactagent.ToolResult, error) {
			var args struct {
				StartYMD    int `json:"startYmd"`
				HorizonDays int `json:"horizonDays"`
			}
			_ = json.Unmarshal(raw, &args)
			if args.HorizonDays <= 0 || args.HorizonDays > 7 {
				args.HorizonDays = 3
			}
			includePrivate := r.visibilityScope == "private" && r.rc.AllowPrivateVault
			placed, spills, err := r.svc.focus.AutoSolveTimeboxes(ctx, r.rc, args.StartYMD, args.HorizonDays, includePrivate, false)
			if err != nil {
				return toolErr("时间块求解失败：" + err.Error())
			}
			pOut := make([]map[string]any, 0, len(placed))
			for _, b := range placed {
				pOut = append(pOut, map[string]any{
					"taskId": b.TaskID, "title": b.Title, "visibility": b.Visibility,
					"dayYmd": b.DayYMD, "startTick": b.StartTick, "endTick": b.EndTick,
					"timeRange":   fmt.Sprintf("%s-%s", tickToHHMM(b.StartTick), tickToHHMM(b.EndTick)),
					"durationMin": int(b.EndTick-b.StartTick) * 15,
				})
			}
			return toolJSON(map[string]any{
				"placedCount": len(pOut),
				"spillCount":  len(spills),
				"placed":      pOut,
				"spills":      spills,
			})
		},
	)
}

func (r *AgentRun) toolListFocusAndHabits() reactagent.ToolSpec {
	return makeTool(
		"list_focus_and_habits",
		"Read recent pomodoro/stopwatch focus logs, daily & weekly focus minutes, and personal habit streaks.",
		`{"type":"object","properties":{}}`,
		func(ctx context.Context, _ json.RawMessage) (reactagent.ToolResult, error) {
			ov, err := r.svc.focus.ListFocusLogs(ctx, r.rc)
			if err != nil {
				return toolErr("查询专注统计失败：" + err.Error())
			}
			var habits any = []any{}
			if r.visibilityScope == "private" && r.rc.AllowPrivateVault {
				if h, _, herr := r.svc.focus.ListHabits(ctx, r.rc); herr == nil {
					habits = h
				}
			}
			return toolJSON(map[string]any{
				"todayYmd":      ov.TodayYMD,
				"todayFocusMin": ov.TodayFocusMin,
				"todaySessions": ov.TodaySessions,
				"weekFocusMin":  ov.WeekFocusMin,
				"totalFocusMin": ov.TotalFocusMin,
				"recentLogs":    ov.Logs,
				"habits":        habits,
			})
		},
	)
}

func (r *AgentRun) toolListStickyNotes() reactagent.ToolSpec {
	return makeTool(
		"list_sticky_notes",
		"Read active sticky notes in the workspace (automatically respects private/team isolation).",
		`{"type":"object","properties":{}}`,
		func(ctx context.Context, _ json.RawMessage) (reactagent.ToolResult, error) {
			active, _, err := r.svc.focus.ListStickyNotes(ctx, r.rc)
			if err != nil {
				return toolErr("查询便签失败：" + err.Error())
			}
			out := make([]map[string]any, 0, len(active))
			for _, n := range active {
				if r.visibilityScope == "team" && n.Visibility != "team" {
					continue
				}
				out = append(out, map[string]any{
					"id": n.ID, "title": n.Title, "content": truncateRunes(n.Content, 240),
					"visibility": n.Visibility, "pinned": n.Pinned,
				})
			}
			return toolJSON(map[string]any{"count": len(out), "notes": out})
		},
	)
}

func (r *AgentRun) toolParseQuickInput() reactagent.ToolSpec {
	return makeTool(
		"parse_quick_input",
		"Parse bilingual Chinese/English natural-language task strings (dates, Chinese holidays, durations like ~45m, priorities !p0..p3, #tags) into structured task fields.",
		`{
			"type":"object",
			"properties":{
				"lines":{"type":"array","items":{"type":"string"},"description":"One or more raw task lines"}
			},
			"required":["lines"]
		}`,
		func(_ context.Context, raw json.RawMessage) (reactagent.ToolResult, error) {
			var args struct {
				Lines []string `json:"lines"`
			}
			if err := json.Unmarshal(raw, &args); err != nil || len(args.Lines) == 0 {
				return toolErr("请提供至少一行需要解析的文本")
			}
			nowMs := time.Now().UnixMilli()
			parsed := make([]map[string]any, 0, len(args.Lines))
			for i, ln := range args.Lines {
				if i >= 20 {
					break
				}
				ln = strings.TrimSpace(ln)
				if ln == "" {
					continue
				}
				qp, err := sched.QuickParse(ln, sched.QuickParseOptions{RefTimeMs: nowMs, TzOffsetMin: 480})
				if err != nil {
					parsed = append(parsed, map[string]any{"raw": ln, "cleanTitle": ln, "priority": "p2", "estimateMin": 30})
					continue
				}
				parsed = append(parsed, map[string]any{
					"raw": ln, "cleanTitle": qp.CleanTitle, "priority": qp.Priority,
					"estimateMin": qp.EstimateMin, "planDayYmd": qp.DueYMD,
					"dueAtMs": qp.DueAtMs, "tags": qp.Tags,
				})
			}
			return toolJSON(map[string]any{"count": len(parsed), "parsed": parsed})
		},
	)
}

func (r *AgentRun) toolStageActions() reactagent.ToolSpec {
	return makeTool(
		"stage_actions",
		"Stage one or more proposed workspace mutations into the run draft (never writes to DB until user confirms). Call propose_actions afterwards to present the interactive confirmation card.",
		`{
			"type":"object",
			"properties":{
				"replace":{"type":"boolean","description":"If true, replaces previously staged actions instead of appending"},
				"summaryTitle":{"type":"string","description":"Short Chinese headline summarizing the action set"},
				"actions":{
					"type":"array",
					"items":{
						"type":"object",
						"properties":{
							"actionType":{"type":"string","enum":["create_task","update_task","add_checklists","create_timeblock","create_list","create_sticky_note"]},
							"title":{"type":"string"},
							"priority":{"type":"string","enum":["p0","p1","p2","p3"]},
							"estimateMin":{"type":"integer"},
							"status":{"type":"string","enum":["triage","todo","doing","blocked","done","cancelled"]},
							"progressPct":{"type":"integer"},
							"blockedReason":{"type":"string"},
							"notesMd":{"type":"string"},
							"planDayYmd":{"type":"integer"},
							"tags":{"type":"array","items":{"type":"string"}},
							"targetListId":{"type":"string"},
							"linkedTaskId":{"type":"string","description":"Existing taskId for update_task / add_checklists / create_timeblock"},
							"checklists":{"type":"array","items":{"type":"string"},"description":"Sub-steps for add_checklists or create_task"},
							"dayYmd":{"type":"integer","description":"YYYYMMDD for create_timeblock"},
							"startTick":{"type":"integer","description":"0..95 (15m slot, 36=09:00) for create_timeblock"},
							"endTick":{"type":"integer","description":"1..96 for create_timeblock"},
							"listKind":{"type":"string","enum":["personal","team"]},
							"colorHex":{"type":"string"},
							"content":{"type":"string","description":"Body text for create_sticky_note"}
						},
						"required":["actionType","title"]
					}
				}
			},
			"required":["actions"]
		}`,
		func(_ context.Context, raw json.RawMessage) (reactagent.ToolResult, error) {
			if !r.canWrite {
				return toolErr("当前角色为只读访客（viewer），无法暂存或修改工作空间数据")
			}
			var args struct {
				Replace      bool   `json:"replace"`
				SummaryTitle string `json:"summaryTitle"`
				Actions      []struct {
					ActionType    string   `json:"actionType"`
					Title         string   `json:"title"`
					Priority      string   `json:"priority"`
					EstimateMin   int      `json:"estimateMin"`
					Status        string   `json:"status"`
					ProgressPct   *int     `json:"progressPct"`
					BlockedReason string   `json:"blockedReason"`
					NotesMD       string   `json:"notesMd"`
					PlanDayYMD    int      `json:"planDayYmd"`
					Tags          []string `json:"tags"`
					TargetListID  string   `json:"targetListId"`
					LinkedTaskID  string   `json:"linkedTaskId"`
					Checklists    []string `json:"checklists"`
					DayYMD        int      `json:"dayYmd"`
					StartTick     int16    `json:"startTick"`
					EndTick       int16    `json:"endTick"`
					ListKind      string   `json:"listKind"`
					ColorHex      string   `json:"colorHex"`
					Content       string   `json:"content"`
				} `json:"actions"`
			}
			if err := json.Unmarshal(raw, &args); err != nil || len(args.Actions) == 0 {
				return toolErr("actions 不能为空且需符合 JSON 格式")
			}

			validTypes := map[string]bool{
				"create_task": true, "update_task": true, "add_checklists": true,
				"create_timeblock": true, "create_list": true, "create_sticky_note": true,
			}
			todayYMD, _ := todayCSTString()

			items := make([]ProposalItemDTO, 0, len(args.Actions))
			for _, a := range args.Actions {
				if !validTypes[a.ActionType] {
					return toolErr("不支持的 actionType：" + a.ActionType)
				}
				title := strings.TrimSpace(a.Title)
				if title == "" {
					continue
				}
				prio := a.Priority
				if prio != "p0" && prio != "p1" && prio != "p2" && prio != "p3" {
					prio = "p2"
				}
				est := a.EstimateMin
				if est <= 0 && (a.ActionType == "create_task" || a.ActionType == "create_timeblock") {
					if a.ActionType == "create_timeblock" && a.EndTick > a.StartTick {
						est = int(a.EndTick-a.StartTick) * 15
					} else {
						est = 30
					}
				}
				if a.ActionType == "create_timeblock" {
					if a.DayYMD <= 0 {
						a.DayYMD = todayYMD
					}
					if a.StartTick < 0 || a.EndTick > 96 || a.EndTick <= a.StartTick {
						return toolErr(fmt.Sprintf("时间块「%s」的 startTick/endTick 不合法（需满足 0 <= startTick < endTick <= 96）", title))
					}
				}
				if a.ActionType == "update_task" && strings.TrimSpace(a.LinkedTaskID) == "" {
					return toolErr(fmt.Sprintf("update_task「%s」必须提供已存在的 linkedTaskId", title))
				}

				var tgtList *string
				if s := strings.TrimSpace(a.TargetListID); s != "" {
					tgtList = &s
				}
				var linkedTask *string
				if s := strings.TrimSpace(a.LinkedTaskID); s != "" {
					linkedTask = &s
				}

				items = append(items, ProposalItemDTO{
					ActionType:     a.ActionType,
					Title:          truncateRunes(title, 140),
					Priority:       prio,
					EstimateMin:    est,
					Status:         a.Status,
					ProgressPct:    a.ProgressPct,
					BlockedReason:  truncateRunes(strings.TrimSpace(a.BlockedReason), 200),
					NotesMD:        truncateRunes(strings.TrimSpace(a.NotesMD), 2000),
					PlanDayYMD:     a.PlanDayYMD,
					Tags:           a.Tags,
					Visibility:     r.visibilityScope,
					TargetListID:   tgtList,
					LinkedTaskID:   linkedTask,
					Checklists:     a.Checklists,
					DayYMD:         a.DayYMD,
					StartTick:      a.StartTick,
					EndTick:        a.EndTick,
					ListKind:       a.ListKind,
					ColorHex:       a.ColorHex,
					Content:        truncateRunes(strings.TrimSpace(a.Content), 1200),
					DefaultChecked: true,
				})
			}

			if len(items) == 0 {
				return toolErr("没有有效的变更项可暂存")
			}

			r.mu.Lock()
			if args.Replace {
				r.staged = nil
			}
			r.staged = append(r.staged, items...)
			if len(r.staged) > 40 {
				r.staged = r.staged[:40]
			}
			for i := range r.staged {
				r.staged[i].ItemIndex = i
			}
			if strings.TrimSpace(args.SummaryTitle) != "" {
				r.stagedTitle = truncateRunes(strings.TrimSpace(args.SummaryTitle), 80)
			}
			r.stagedPending = true
			cnt := len(r.staged)
			r.mu.Unlock()

			return toolJSON(map[string]any{"ok": true, "stagedCount": cnt})
		},
	)
}

func (r *AgentRun) toolProposeActions() reactagent.ToolSpec {
	return makeTool(
		"propose_actions",
		"Persist all staged actions into a confirmation proposal and push an interactive confirmation card to the user UI. Call this once after stage_actions is complete.",
		`{
			"type":"object",
			"properties":{
				"summaryTitle":{"type":"string","description":"Short Chinese headline for the confirmation card"}
			}
		}`,
		func(ctx context.Context, raw json.RawMessage) (reactagent.ToolResult, error) {
			if !r.canWrite {
				return toolErr("当前角色为只读访客，无法提交变更提案")
			}
			var args struct {
				SummaryTitle string `json:"summaryTitle"`
			}
			_ = json.Unmarshal(raw, &args)

			r.mu.Lock()
			prop, err := r.proposeLocked(ctx, strings.TrimSpace(args.SummaryTitle))
			r.mu.Unlock()
			if err != nil {
				return toolErr(err.Error())
			}
			items, _ := prop.ProposalPayload["items"].([]ProposalItemDTO)
			return toolJSON(map[string]any{
				"proposalId":   prop.ID,
				"summaryTitle": prop.SummaryTitle,
				"count":        len(items),
				"status":       prop.Status,
			})
		},
	)
}

func (r *AgentRun) proposeLocked(ctx context.Context, summaryTitle string) (*ProposalDTO, error) {
	if len(r.staged) == 0 {
		return nil, fmt.Errorf("尚未暂存任何行动变更，请先调用 stage_actions")
	}
	title := summaryTitle
	if title == "" {
		title = r.stagedTitle
	}
	if title == "" {
		title = fmt.Sprintf("AI 行动变更提案（%d 项）", len(r.staged))
	}

	itemsCopy := make([]ProposalItemDTO, len(r.staged))
	copy(itemsCopy, r.staged)
	for i := range itemsCopy {
		itemsCopy[i].ItemIndex = i
		itemsCopy[i].Visibility = r.visibilityScope
	}

	payloadMap := map[string]any{"items": itemsCopy}
	payloadJSON, _ := json.Marshal(payloadMap)
	nowMs := time.Now().UnixMilli()
	expMs := nowMs + 24*int64(time.Hour/time.Millisecond)
	propID := id.MustNew(id.PrefixAIProposal)

	prevID := ""
	if r.proposal != nil {
		prevID = r.proposal.ID
	}
	err := r.svc.db.RunInTx(ctx, func(txCtx context.Context) error {
		if prevID != "" {
			_, _ = r.svc.db.WriteExec(txCtx).ExecContext(txCtx,
				`UPDATE tkg_ai_proposals SET status = 'expired', updated_at_ms = ?
				 WHERE tenant_id = ? AND workspace_id = ? AND id = ? AND status = 'pending'`,
				nowMs, r.rc.TenantID, r.rc.WorkspaceID, prevID)
		}
		_, err := r.svc.db.WriteExec(txCtx).ExecContext(txCtx,
			`INSERT INTO tkg_ai_proposals
			 (id, tenant_id, workspace_id, creator_user_id, visibility_scope, kind, status, summary_title, model_used, consumed_points, proposal_payload_json, applied_result_json, expires_at_ms, created_at_ms, updated_at_ms)
			 VALUES (?, ?, ?, ?, ?, 'mcp_batch_mutation', 'pending', ?, ?, 0, ?, '{}', ?, ?, ?)`,
			propID, r.rc.TenantID, r.rc.WorkspaceID, r.rc.ActorID, r.visibilityScope, title, r.provider.Model, string(payloadJSON), expMs, nowMs, nowMs,
		)
		return err
	})
	if err != nil {
		return nil, err
	}

	dto := &ProposalDTO{
		ID:              propID,
		WorkspaceID:     r.rc.WorkspaceID,
		Kind:            "mcp_batch_mutation",
		VisibilityScope: r.visibilityScope,
		Status:          "pending",
		SummaryTitle:    title,
		ModelUsed:       r.provider.Model,
		ProposalPayload: payloadMap,
		CreatedAtMs:     nowMs,
	}
	r.proposal = dto
	r.stagedPending = false

	if r.emit != nil {
		r.emit("ai.proposal", dto)
	}
	return dto, nil
}

func (r *AgentRun) toolGenerateStandupReport() reactagent.ToolSpec {
	return makeTool(
		"generate_standup_report",
		"Compile completed, in-progress, and blocked tasks plus focus minutes into a clean standup/EOD report draft. Automatically strips personal private tasks when audience is 'team'.",
		`{
			"type":"object",
			"properties":{
				"audience":{"type":"string","enum":["team","personal"],"description":"'team' strips all private tasks; 'personal' includes personal + team if allowed"}
			}
		}`,
		func(ctx context.Context, raw json.RawMessage) (reactagent.ToolResult, error) {
			var args struct {
				Audience string `json:"audience"`
			}
			_ = json.Unmarshal(raw, &args)
			teamOnly := r.visibilityScope == "team" || strings.EqualFold(args.Audience, "team") || !r.rc.AllowPrivateVault
			md := sanitizeSafeMarkdown(r.svc.buildEODStandupMarkdown(ctx, r.rc, teamOnly))
			return toolJSON(map[string]any{"teamOnly": teamOnly, "markdown": md})
		},
	)
}
