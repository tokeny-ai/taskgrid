package focus

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"taskgrid/internal/platform/db"
	"taskgrid/internal/platform/errs"
	"taskgrid/internal/platform/id"
	"taskgrid/internal/platform/reqctx"
)

type FocusLogItemDTO struct {
	ID          string  `json:"id"`
	TaskID      *string `json:"taskId"`
	TaskTitle   string  `json:"taskTitle"`
	Mode        string  `json:"mode"`
	ActualMin   int     `json:"actualMin"`
	WorkDayYMD  int     `json:"workDayYmd"`
	StartedAtMs int64   `json:"startedAtMs"`
	EndedAtMs   int64   `json:"endedAtMs"`
	NoteText    string  `json:"noteText"`
}

type FocusOverviewDTO struct {
	TodayYMD      int               `json:"todayYmd"`
	TodayFocusMin int               `json:"todayFocusMin"`
	TodaySessions int               `json:"todaySessions"`
	WeekFocusMin  int               `json:"weekFocusMin"`
	TotalFocusMin int               `json:"totalFocusMin"`
	Logs          []FocusLogItemDTO `json:"logs"`
}

func shiftYMD(ymd int, deltaDays int) int {
	loc := time.FixedZone("CST", 8*3600)
	y := ymd / 10000
	m := (ymd / 100) % 100
	d := ymd % 100
	t := time.Date(y, time.Month(m), d, 12, 0, 0, 0, loc).AddDate(0, 0, deltaDays)
	return t.Year()*10000 + int(t.Month())*100 + t.Day()
}

func weekdayMon0OfYMD(ymd int) int {
	loc := time.FixedZone("CST", 8*3600)
	t := time.Date(ymd/10000, time.Month((ymd/100)%100), ymd%100, 12, 0, 0, 0, loc)
	return (int(t.Weekday()) + 6) % 7
}

func (s *Service) ListFocusLogs(ctx context.Context, rc reqctx.RequestContext) (*FocusOverviewDTO, error) {
	today := todayYMDInCST()
	weekStart := shiftYMD(today, -weekdayMon0OfYMD(today))
	out := &FocusOverviewDTO{
		TodayYMD: today,
		Logs:     []FocusLogItemDTO{},
	}

	visFilter := ""
	if !rc.AllowPrivateVault {
		visFilter = " AND visibility = 'team'"
	}
	_ = s.db.ReadExec(ctx).QueryRowContext(ctx,
		`SELECT
			COALESCE(SUM(CASE WHEN work_day_ymd = ? THEN actual_min ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN work_day_ymd = ? THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN work_day_ymd >= ? THEN actual_min ELSE 0 END), 0),
			COALESCE(SUM(actual_min), 0)
		 FROM tkg_focus_logs
		 WHERE tenant_id = ? AND workspace_id = ? AND owner_user_id = ? AND focus_status = 'completed'`+visFilter,
		today, today, weekStart, rc.TenantID, rc.WorkspaceID, rc.ActorID,
	).Scan(&out.TodayFocusMin, &out.TodaySessions, &out.WeekFocusMin, &out.TotalFocusMin)

	fVisFilter := ""
	if !rc.AllowPrivateVault {
		fVisFilter = " AND f.visibility = 'team'"
	}
	rows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT f.id, f.task_id, COALESCE(t.title, ''), f.mode, f.actual_min, f.work_day_ymd, f.started_at_ms, COALESCE(f.ended_at_ms, f.created_at_ms), f.note_text
		 FROM tkg_focus_logs f
		 LEFT JOIN tkg_tasks t ON t.id = f.task_id AND t.tenant_id = f.tenant_id AND t.workspace_id = f.workspace_id
		 WHERE f.tenant_id = ? AND f.workspace_id = ? AND f.owner_user_id = ? AND f.focus_status = 'completed'`+fVisFilter+`
		 ORDER BY f.created_at_ms DESC LIMIT 40`,
		rc.TenantID, rc.WorkspaceID, rc.ActorID,
	)
	if err != nil {
		return out, nil
	}
	defer rows.Close()
	for rows.Next() {
		var it FocusLogItemDTO
		var tid sql.NullString
		if err := rows.Scan(&it.ID, &tid, &it.TaskTitle, &it.Mode, &it.ActualMin, &it.WorkDayYMD, &it.StartedAtMs, &it.EndedAtMs, &it.NoteText); err == nil {
			if tid.Valid && tid.String != "" {
				v := tid.String
				it.TaskID = &v
			}
			out.Logs = append(out.Logs, it)
		}
	}
	return out, nil
}

// --- Daily Habit Tracker (滴答清单风格习惯打卡) ---

type HabitDTO struct {
	ID            string         `json:"id"`
	Title         string         `json:"title"`
	Icon          string         `json:"icon"`
	ColorHex      string         `json:"colorHex"`
	FreqMask      int            `json:"freqMask"`
	GoalPerDay    int            `json:"goalPerDay"`
	UnitLabel     string         `json:"unitLabel"`
	Logs          map[int]int    `json:"logs"`
	CurrentStreak int            `json:"currentStreak"`
	BestStreak    int            `json:"bestStreak"`
	TotalDays     int            `json:"totalDays"`
}

type CreateHabitInput struct {
	Title      string `json:"title"`
	Icon       string `json:"icon"`
	ColorHex   string `json:"colorHex"`
	FreqMask   int    `json:"freqMask"`
	GoalPerDay int    `json:"goalPerDay"`
	UnitLabel  string `json:"unitLabel"`
}

func computeHabitStreaks(todayYMD, freqMask, goal int, logs map[int]int) (curr int, best int, total int) {
	if goal < 1 {
		goal = 1
	}
	if freqMask <= 0 || freqMask > 127 {
		freqMask = 127
	}
	for _, c := range logs {
		if c >= goal {
			total++
		}
	}
	// Walk backward up to 365 days for current streak (allowing today to be unchecked without breaking yesterday's streak)
	for offset := 0; offset < 365; offset++ {
		d := shiftYMD(todayYMD, -offset)
		wd := weekdayMon0OfYMD(d)
		required := (freqMask>>uint(wd))&1 == 1
		met := logs[d] >= goal
		if met {
			curr++
		} else if required {
			if offset == 0 {
				continue
			}
			break
		}
	}
	run := 0
	for offset := 180; offset >= 0; offset-- {
		d := shiftYMD(todayYMD, -offset)
		wd := weekdayMon0OfYMD(d)
		required := (freqMask>>uint(wd))&1 == 1
		if logs[d] >= goal {
			run++
			if run > best {
				best = run
			}
		} else if required {
			if offset > 0 {
				run = 0
			}
		}
	}
	if curr > best {
		best = curr
	}
	return
}

func (s *Service) ListHabits(ctx context.Context, rc reqctx.RequestContext) ([]HabitDTO, int, error) {
	if !rc.AllowPrivateVault {
		return nil, 0, errs.New(403, "TKG_AUTH_FORBIDDEN", "PRIVATE_VAULT_DENIED", "当前凭证无权访问个人习惯打卡", false)
	}
	today := todayYMDInCST()
	minDay := shiftYMD(today, -180)
	rows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT id, title, icon, color_hex, freq_mask, goal_per_day, unit_label
		 FROM tkg_habits
		 WHERE tenant_id = ? AND workspace_id = ? AND owner_user_id = ? AND is_archived = 0
		 ORDER BY sort_key ASC, created_at_ms ASC`,
		rc.TenantID, rc.WorkspaceID, rc.ActorID,
	)
	if err != nil {
		return nil, today, err
	}
	defer rows.Close()

	habits := []HabitDTO{}
	idxByID := map[string]int{}
	for rows.Next() {
		var h HabitDTO
		if err := rows.Scan(&h.ID, &h.Title, &h.Icon, &h.ColorHex, &h.FreqMask, &h.GoalPerDay, &h.UnitLabel); err != nil {
			return nil, today, err
		}
		h.Logs = map[int]int{}
		idxByID[h.ID] = len(habits)
		habits = append(habits, h)
	}

	if len(habits) > 0 {
		lRows, err := s.db.ReadExec(ctx).QueryContext(ctx,
			`SELECT habit_id, day_ymd, done_count
			 FROM tkg_habit_logs
			 WHERE tenant_id = ? AND workspace_id = ? AND owner_user_id = ? AND day_ymd >= ?`,
			rc.TenantID, rc.WorkspaceID, rc.ActorID, minDay,
		)
		if err == nil {
			defer lRows.Close()
			for lRows.Next() {
				var hid string
				var day, cnt int
				if err := lRows.Scan(&hid, &day, &cnt); err == nil {
					if idx, ok := idxByID[hid]; ok && cnt > 0 {
						habits[idx].Logs[day] = cnt
					}
				}
			}
		}
		for i := range habits {
			c, b, tot := computeHabitStreaks(today, habits[i].FreqMask, habits[i].GoalPerDay, habits[i].Logs)
			habits[i].CurrentStreak = c
			habits[i].BestStreak = b
			habits[i].TotalDays = tot
		}
	}
	return habits, today, nil
}

func (s *Service) CreateHabit(ctx context.Context, rc reqctx.RequestContext, in CreateHabitInput) (*HabitDTO, error) {
	if !rc.AllowPrivateVault {
		return nil, errs.New(403, "TKG_AUTH_FORBIDDEN", "PRIVATE_VAULT_DENIED", "当前凭证无权创建习惯", false)
	}
	title := strings.TrimSpace(in.Title)
	if title == "" || len([]rune(title)) > 60 {
		return nil, errs.New(422, "TKG_HABIT_INVALID_INPUT", "INVALID_HABIT_TITLE", "习惯名称不能为空且不超过 60 字", false)
	}
	icon := strings.TrimSpace(in.Icon)
	if icon == "" {
		icon = "sparkles"
	}
	color := strings.TrimSpace(in.ColorHex)
	if color == "" {
		color = "#4f46e5"
	}
	freq := in.FreqMask
	if freq <= 0 || freq > 127 {
		freq = 127
	}
	goal := in.GoalPerDay
	if goal < 1 {
		goal = 1
	}
	if goal > 99 {
		goal = 99
	}
	unit := strings.TrimSpace(in.UnitLabel)
	if unit == "" {
		unit = "次"
	}
	hid := id.MustNew(id.PrefixHabit)
	nowMs := time.Now().UnixMilli()
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		_, err := s.db.WriteExec(txCtx).ExecContext(txCtx,
			`INSERT INTO tkg_habits (id, tenant_id, workspace_id, owner_user_id, title, icon, color_hex, freq_mask, goal_per_day, unit_label, is_archived, sort_key, created_at_ms, updated_at_ms)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?)`,
			hid, rc.TenantID, rc.WorkspaceID, rc.ActorID, title, icon, color, freq, goal, unit, "M"+hid[4:12], nowMs, nowMs,
		)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &HabitDTO{
		ID: hid, Title: title, Icon: icon, ColorHex: color,
		FreqMask: freq, GoalPerDay: goal, UnitLabel: unit, Logs: map[int]int{},
	}, nil
}

func (s *Service) CheckinHabit(ctx context.Context, rc reqctx.RequestContext, habitID string, dayYMD int, setCount *int) (int, error) {
	if !rc.AllowPrivateVault {
		return 0, errs.New(403, "TKG_AUTH_FORBIDDEN", "PRIVATE_VAULT_DENIED", "当前凭证无权打卡", false)
	}
	if dayYMD <= 0 {
		dayYMD = todayYMDInCST()
	}
	nowMs := time.Now().UnixMilli()
	var nextCount int
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		var goal int
		habitQ := `SELECT goal_per_day FROM tkg_habits WHERE tenant_id = ? AND workspace_id = ? AND owner_user_id = ? AND id = ? AND is_archived = 0`
		if s.db.Driver() == db.DriverMySQL {
			habitQ += ` FOR UPDATE`
		}
		if err := ex.QueryRowContext(txCtx, habitQ,
			rc.TenantID, rc.WorkspaceID, rc.ActorID, habitID,
		).Scan(&goal); err != nil {
			return errs.New(404, "TKG_HABIT_NOT_FOUND", "HABIT_NOT_FOUND", "未找到该习惯", false)
		}
		var logID string
		var curr int
		qErr := ex.QueryRowContext(txCtx,
			`SELECT id, done_count FROM tkg_habit_logs WHERE tenant_id = ? AND workspace_id = ? AND habit_id = ? AND day_ymd = ?`,
			rc.TenantID, rc.WorkspaceID, habitID, dayYMD,
		).Scan(&logID, &curr)
		if setCount != nil {
			nextCount = *setCount
			if nextCount < 0 {
				nextCount = 0
			}
		} else {
			if curr < goal {
				nextCount = curr + 1
			} else {
				nextCount = 0
			}
		}
		if nextCount == 0 {
			if qErr == nil {
				_, err := ex.ExecContext(txCtx, `DELETE FROM tkg_habit_logs WHERE tenant_id = ? AND workspace_id = ? AND id = ?`, rc.TenantID, rc.WorkspaceID, logID)
				return err
			}
			return nil
		}
		if errors.Is(qErr, sql.ErrNoRows) {
			_, err := ex.ExecContext(txCtx,
				`INSERT INTO tkg_habit_logs (id, tenant_id, workspace_id, habit_id, owner_user_id, day_ymd, done_count, note_text, created_at_ms, updated_at_ms)
				 VALUES (?, ?, ?, ?, ?, ?, ?, '', ?, ?)`,
				id.MustNew(id.PrefixHabitLog), rc.TenantID, rc.WorkspaceID, habitID, rc.ActorID, dayYMD, nextCount, nowMs, nowMs,
			)
			return err
		}
		if qErr != nil {
			return qErr
		}
		_, err := ex.ExecContext(txCtx,
			`UPDATE tkg_habit_logs SET done_count = ?, updated_at_ms = ? WHERE id = ?`,
			nextCount, nowMs, logID,
		)
		return err
	})
	return nextCount, err
}

func (s *Service) DeleteHabit(ctx context.Context, rc reqctx.RequestContext, habitID string) error {
	if !rc.AllowPrivateVault {
		return errs.New(403, "TKG_AUTH_FORBIDDEN", "PRIVATE_VAULT_DENIED", "当前凭证无权删除习惯", false)
	}
	nowMs := time.Now().UnixMilli()
	return s.db.RunInTx(ctx, func(txCtx context.Context) error {
		_, err := s.db.WriteExec(txCtx).ExecContext(txCtx,
			`UPDATE tkg_habits SET is_archived = 1, updated_at_ms = ? WHERE tenant_id = ? AND workspace_id = ? AND owner_user_id = ? AND id = ?`,
			nowMs, rc.TenantID, rc.WorkspaceID, rc.ActorID, habitID,
		)
		return err
	})
}
