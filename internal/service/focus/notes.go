package focus

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"taskgrid/internal/platform/errs"
	"taskgrid/internal/platform/id"
	"taskgrid/internal/platform/reqctx"
)

type StickyNoteDTO struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	OwnerUserID string `json:"ownerUserId"`
	Visibility  string `json:"visibility"`
	Title       string `json:"title"`
	Content     string `json:"content"`
	StyleKind   string `json:"styleKind"`
	ShapeKind   string `json:"shapeKind"`
	ColorKey    string `json:"colorKey"`
	BgImageURL  string `json:"bgImageUrl"`
	FontStyle   string `json:"fontStyle"`
	PosX        int    `json:"posX"`
	PosY        int    `json:"posY"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	Rotation    int    `json:"rotation"`
	ZIndex      int    `json:"zIndex"`
	Pinned      bool   `json:"pinned"`
	TornAtMs    *int64 `json:"tornAtMs"`
	CreatedAtMs int64  `json:"createdAtMs"`
	UpdatedAtMs int64  `json:"updatedAtMs"`
}

type CreateStickyNoteInput struct {
	Title      string `json:"title"`
	Content    string `json:"content"`
	StyleKind  string `json:"styleKind"`
	ShapeKind  string `json:"shapeKind"`
	ColorKey   string `json:"colorKey"`
	BgImageURL string `json:"bgImageUrl"`
	FontStyle  string `json:"fontStyle"`
	PosX       *int   `json:"posX"`
	PosY       *int   `json:"posY"`
	Width      *int   `json:"width"`
	Height     *int   `json:"height"`
	Rotation   *int   `json:"rotation"`
}

type PatchStickyNoteInput struct {
	Title      *string `json:"title"`
	Content    *string `json:"content"`
	StyleKind  *string `json:"styleKind"`
	ShapeKind  *string `json:"shapeKind"`
	ColorKey   *string `json:"colorKey"`
	BgImageURL *string `json:"bgImageUrl"`
	FontStyle  *string `json:"fontStyle"`
	PosX       *int    `json:"posX"`
	PosY       *int    `json:"posY"`
	Width      *int    `json:"width"`
	Height     *int    `json:"height"`
	Rotation   *int    `json:"rotation"`
	ZIndex     *int    `json:"zIndex"`
	Pinned     *bool   `json:"pinned"`
}

var (
	validNoteStyles = map[string]bool{
		"classic": true, "washi": true, "pushpin": true, "polaroid": true,
		"kraft": true, "glass": true, "illustrated": true,
	}
	validNoteShapes = map[string]bool{
		"square": true, "torn": true, "ticket": true, "cloud": true,
		"heart": true, "arch": true, "speech": true,
	}
	validNoteFonts = map[string]bool{
		"hand": true, "sans": true, "serif": true, "mono": true,
	}
)

func sanitizeBgImageURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if len(s) > 220_000 {
		return "", errs.New(422, "TKG_NOTE_BG_TOO_LARGE", "BG_IMAGE_TOO_LARGE", "贴纸背景图片体积过大，请换一张或适当压缩", false)
	}
	if strings.HasPrefix(s, "/stickers/") && !strings.Contains(s, "..") && !strings.ContainsAny(s, "\"'<>\\") {
		return s, nil
	}
	for _, pfx := range []string{"data:image/png;base64,", "data:image/jpeg;base64,", "data:image/webp;base64,"} {
		if strings.HasPrefix(s, pfx) {
			b64 := s[len(pfx):]
			if len(b64) == 0 {
				break
			}
			valid := true
			for i := range len(b64) {
				c := b64[i]
				if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '/' || c == '=') {
					valid = false
					break
				}
			}
			if valid {
				return s, nil
			}
		}
	}
	return "", errs.New(422, "TKG_NOTE_BG_INVALID", "INVALID_BG_IMAGE_URL", "不支持的贴纸背景图片格式", false)
}

func truncateRunes(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes])
}

func clampInt(v, minV, maxV int) int {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}

func (s *Service) resolveNoteVisibility(ctx context.Context, rc reqctx.RequestContext) string {
	var kind string
	if err := s.db.ReadExec(ctx).QueryRowContext(ctx,
		`SELECT kind FROM tkg_workspaces WHERE tenant_id = ? AND id = ?`, rc.TenantID, rc.WorkspaceID,
	).Scan(&kind); err == nil && kind == "team" {
		return "team"
	}
	return "private"
}

func (s *Service) seedStarterStickyNotes(ctx context.Context, rc reqctx.RequestContext, vis string) {
	var cnt int
	if vis == "private" {
		_ = s.db.ReadExec(ctx).QueryRowContext(ctx,
			`SELECT COUNT(*) FROM tkg_sticky_notes WHERE tenant_id = ? AND workspace_id = ? AND visibility = 'private' AND owner_user_id = ?`,
			rc.TenantID, rc.WorkspaceID, rc.ActorID,
		).Scan(&cnt)
	} else {
		_ = s.db.ReadExec(ctx).QueryRowContext(ctx,
			`SELECT COUNT(*) FROM tkg_sticky_notes WHERE tenant_id = ? AND workspace_id = ? AND visibility = 'team'`,
			rc.TenantID, rc.WorkspaceID,
		).Scan(&cnt)
	}
	if cnt > 0 {
		return
	}
	nowMs := time.Now().UnixMilli()
	type seedSpec struct {
		title, content, style, shape, color, bg, font string
		x, y, w, h, rot, z                            int
	}
	var starters []seedSpec
	if vis == "team" {
		starters = []seedSpec{
			{
				title: "周五发版提醒", content: "下午 16:00 前完成灰度回归验证，记得在群里同步版本号和回滚清单。",
				style: "pushpin", shape: "square", color: "butter", bg: "", font: "sans",
				x: 42, y: 38, w: 248, h: 224, rot: -1, z: 1,
			},
			{
				title: "设计评审灵感", content: "1. 顶部筛选栏再精简一点\n2. 给新用户加一个 10 秒快速引导\n3. 暗黑模式对比度微调",
				style: "washi", shape: "torn", color: "mint", bg: "", font: "sans",
				x: 334, y: 54, w: 254, h: 236, rot: 1, z: 2,
			},
			{
				title: "团队下午茶 ☕", content: "周四 15:30 茶水间有新品拿铁和芝士蛋糕，别忘了来歇五分钟～",
				style: "illustrated", shape: "arch", color: "sakura", bg: "/stickers/sakura.jpg", font: "sans",
				x: 632, y: 36, w: 246, h: 256, rot: 0, z: 3,
			},
			{
				title: "下周例会备忘", content: "欢迎把随时想到的好点子贴在这里，按住右下角卷角向左上拖动即可撕掉！",
				style: "illustrated", shape: "square", color: "butter", bg: "/stickers/kitten.jpg", font: "sans",
				x: 42, y: 310, w: 252, h: 224, rot: 1, z: 4,
			},
		}
	} else {
		starters = []seedSpec{
			{
				title: "今天的小确幸", content: "写完手头最关键的两件事，晚上早点去散步，顺路买一束洋桔梗回家。",
				style: "illustrated", shape: "square", color: "sakura", bg: "/stickers/sakura.jpg", font: "sans",
				x: 40, y: 36, w: 248, h: 238, rot: -1, z: 1,
			},
			{
				title: "周末采购清单", content: "• 燕麦奶 2 盒\n• 挂耳咖啡豆（浅烘）\n• 5 号充电电池\n• 给爸妈寄茶叶",
				style: "washi", shape: "torn", color: "butter", bg: "", font: "sans",
				x: 328, y: 48, w: 246, h: 232, rot: 1, z: 2,
			},
			{
				title: "读书摘录 ✨", content: "慢一点没关系，把每一件小事安顿好，生活自然会有回响。",
				style: "polaroid", shape: "square", color: "sky", bg: "/stickers/clouds.jpg", font: "serif",
				x: 616, y: 32, w: 244, h: 268, rot: 0, z: 3,
			},
			{
				title: "小橘提醒你 🐾", content: "按住右下角折角向左上拖动，体验真实的大角度掀角撕纸手感～",
				style: "illustrated", shape: "arch", color: "butter", bg: "/stickers/kitten.jpg", font: "sans",
				x: 40, y: 312, w: 252, h: 224, rot: 1, z: 4,
			},
		}
	}

	_ = s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		for _, st := range starters {
			_, _ = ex.ExecContext(txCtx,
				`INSERT INTO tkg_sticky_notes
				 (id, tenant_id, workspace_id, owner_user_id, visibility, title, content, style_kind, shape_kind, color_key, bg_image_url, font_style, pos_x, pos_y, width, height, rotation, z_index, pinned, created_at_ms, updated_at_ms)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)`,
				id.MustNew(id.PrefixStickyNote), rc.TenantID, rc.WorkspaceID, rc.ActorID, vis,
				st.title, st.content, st.style, st.shape, st.color, st.bg, st.font,
				st.x, st.y, st.w, st.h, st.rot, st.z, nowMs, nowMs,
			)
		}
		return nil
	})
}

func (s *Service) ListStickyNotes(ctx context.Context, rc reqctx.RequestContext) (active []StickyNoteDTO, torn []StickyNoteDTO, err error) {
	vis := s.resolveNoteVisibility(ctx, rc)
	if vis == "private" && !rc.AllowPrivateVault {
		return []StickyNoteDTO{}, []StickyNoteDTO{}, nil
	}
	s.seedStarterStickyNotes(ctx, rc, vis)

	active = []StickyNoteDTO{}
	torn = []StickyNoteDTO{}

	query := `SELECT id, workspace_id, owner_user_id, visibility, title, content, style_kind, shape_kind, color_key, bg_image_url, font_style,
	                 pos_x, pos_y, width, height, rotation, z_index, pinned, torn_at_ms, created_at_ms, updated_at_ms
	          FROM tkg_sticky_notes
	          WHERE tenant_id = ? AND workspace_id = ? AND visibility = ?`
	args := []any{rc.TenantID, rc.WorkspaceID, vis}
	if vis == "private" {
		query += ` AND owner_user_id = ?`
		args = append(args, rc.ActorID)
	}
	query += ` ORDER BY z_index ASC, created_at_ms ASC`

	rows, qErr := s.db.ReadExec(ctx).QueryContext(ctx, query, args...)
	if qErr != nil {
		return nil, nil, qErr
	}
	defer rows.Close()

	for rows.Next() {
		var n StickyNoteDTO
		var pinInt int
		var tornMs sql.NullInt64
		if scanErr := rows.Scan(
			&n.ID, &n.WorkspaceID, &n.OwnerUserID, &n.Visibility, &n.Title, &n.Content,
			&n.StyleKind, &n.ShapeKind, &n.ColorKey, &n.BgImageURL, &n.FontStyle,
			&n.PosX, &n.PosY, &n.Width, &n.Height, &n.Rotation, &n.ZIndex, &pinInt,
			&tornMs, &n.CreatedAtMs, &n.UpdatedAtMs,
		); scanErr != nil {
			return nil, nil, scanErr
		}
		n.Pinned = pinInt == 1
		if tornMs.Valid && tornMs.Int64 > 0 {
			v := tornMs.Int64
			n.TornAtMs = &v
			torn = append(torn, n)
		} else {
			active = append(active, n)
		}
	}
	// Keep torn trash ordered newest-torn first (limit 24)
	if len(torn) > 1 {
		for i, j := 0, len(torn)-1; i < j; i, j = i+1, j-1 {
			torn[i], torn[j] = torn[j], torn[i]
		}
	}
	if len(torn) > 24 {
		torn = torn[:24]
	}
	return active, torn, nil
}

func (s *Service) CreateStickyNote(ctx context.Context, rc reqctx.RequestContext, in CreateStickyNoteInput) (*StickyNoteDTO, error) {
	vis := s.resolveNoteVisibility(ctx, rc)
	if vis == "private" && !rc.AllowPrivateVault {
		return nil, errs.New(403, "TKG_AUTH_PRIVATE_VAULT_DENIED", "PRIVATE_VAULT_NOT_GRANTED", "当前密钥未授权访问个人私密空间", false)
	}
	style := strings.ToLower(strings.TrimSpace(in.StyleKind))
	if !validNoteStyles[style] {
		style = "classic"
	}
	shape := strings.ToLower(strings.TrimSpace(in.ShapeKind))
	if !validNoteShapes[shape] {
		shape = "square"
	}
	font := strings.ToLower(strings.TrimSpace(in.FontStyle))
	if !validNoteFonts[font] {
		font = "sans"
	}
	color := strings.TrimSpace(in.ColorKey)
	if color == "" || len(color) > 24 {
		color = "butter"
	}
	bg, err := sanitizeBgImageURL(in.BgImageURL)
	if err != nil {
		return nil, err
	}
	title := truncateRunes(strings.TrimSpace(in.Title), 120)
	content := truncateRunes(in.Content, 4000)
	posX := 64
	posY := 64
	if in.PosX != nil {
		posX = clampInt(*in.PosX, 0, 3200)
	}
	if in.PosY != nil {
		posY = clampInt(*in.PosY, 0, 3200)
	}
	w := 248
	h := 232
	if in.Width != nil {
		w = clampInt(*in.Width, 180, 420)
	}
	if in.Height != nil {
		h = clampInt(*in.Height, 150, 460)
	}
	rot := 0
	if in.Rotation != nil {
		rot = clampInt(*in.Rotation, -12, 12)
	}

	nowMs := time.Now().UnixMilli()
	noteID := id.MustNew(id.PrefixStickyNote)
	var nextZ int

	err = s.db.RunInTx(ctx, func(txCtx context.Context) error {
		if err := s.db.LockParentRow(txCtx, "tkg_workspaces", rc.TenantID, rc.WorkspaceID); err != nil {
			return err
		}
		ex := s.db.WriteExec(txCtx)
		var maxZ sql.NullInt64
		_ = ex.QueryRowContext(txCtx,
			`SELECT MAX(z_index) FROM tkg_sticky_notes WHERE tenant_id = ? AND workspace_id = ? AND visibility = ?`,
			rc.TenantID, rc.WorkspaceID, vis,
		).Scan(&maxZ)
		nextZ = int(maxZ.Int64) + 1
		if nextZ < 1 {
			nextZ = 1
		}
		_, err := ex.ExecContext(txCtx,
			`INSERT INTO tkg_sticky_notes
			 (id, tenant_id, workspace_id, owner_user_id, visibility, title, content, style_kind, shape_kind, color_key, bg_image_url, font_style, pos_x, pos_y, width, height, rotation, z_index, pinned, created_at_ms, updated_at_ms)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)`,
			noteID, rc.TenantID, rc.WorkspaceID, rc.ActorID, vis,
			title, content, style, shape, color, bg, font,
			posX, posY, w, h, rot, nextZ, nowMs, nowMs,
		)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &StickyNoteDTO{
		ID: noteID, WorkspaceID: rc.WorkspaceID, OwnerUserID: rc.ActorID, Visibility: vis,
		Title: title, Content: content, StyleKind: style, ShapeKind: shape, ColorKey: color,
		BgImageURL: bg, FontStyle: font, PosX: posX, PosY: posY, Width: w, Height: h,
		Rotation: rot, ZIndex: nextZ, Pinned: false, CreatedAtMs: nowMs, UpdatedAtMs: nowMs,
	}, nil
}

func (s *Service) PatchStickyNote(ctx context.Context, rc reqctx.RequestContext, noteID string, in PatchStickyNoteInput) (*StickyNoteDTO, error) {
	nowMs := time.Now().UnixMilli()
	var out StickyNoteDTO

	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		var pinInt int
		var tornMs sql.NullInt64
		if err := ex.QueryRowContext(txCtx,
			`SELECT id, workspace_id, owner_user_id, visibility, title, content, style_kind, shape_kind, color_key, bg_image_url, font_style,
			        pos_x, pos_y, width, height, rotation, z_index, pinned, torn_at_ms, created_at_ms, updated_at_ms
			 FROM tkg_sticky_notes
			 WHERE id = ? AND tenant_id = ? AND workspace_id = ? AND `+visibilityGuardSQL,
			noteID, rc.TenantID, rc.WorkspaceID, rc.ActorID, rc.AllowPrivateInt(),
		).Scan(
			&out.ID, &out.WorkspaceID, &out.OwnerUserID, &out.Visibility, &out.Title, &out.Content,
			&out.StyleKind, &out.ShapeKind, &out.ColorKey, &out.BgImageURL, &out.FontStyle,
			&out.PosX, &out.PosY, &out.Width, &out.Height, &out.Rotation, &out.ZIndex, &pinInt,
			&tornMs, &out.CreatedAtMs, &out.UpdatedAtMs,
		); err != nil {
			return errs.New(404, "TKG_NOTE_NOT_FOUND", "STICKY_NOTE_NOT_FOUND", "随手贴不存在", false)
		}
		out.Pinned = pinInt == 1
		if tornMs.Valid && tornMs.Int64 > 0 {
			v := tornMs.Int64
			out.TornAtMs = &v
		}

		if in.Title != nil {
			out.Title = truncateRunes(strings.TrimSpace(*in.Title), 120)
		}
		if in.Content != nil {
			out.Content = truncateRunes(*in.Content, 4000)
		}
		if in.StyleKind != nil && validNoteStyles[*in.StyleKind] {
			out.StyleKind = *in.StyleKind
		}
		if in.ShapeKind != nil && validNoteShapes[*in.ShapeKind] {
			out.ShapeKind = *in.ShapeKind
		}
		if in.ColorKey != nil && strings.TrimSpace(*in.ColorKey) != "" && len(*in.ColorKey) <= 24 {
			out.ColorKey = strings.TrimSpace(*in.ColorKey)
		}
		if in.BgImageURL != nil {
			bg, err := sanitizeBgImageURL(*in.BgImageURL)
			if err != nil {
				return err
			}
			out.BgImageURL = bg
		}
		if in.FontStyle != nil && validNoteFonts[*in.FontStyle] {
			out.FontStyle = *in.FontStyle
		}
		if in.PosX != nil {
			out.PosX = clampInt(*in.PosX, 0, 3200)
		}
		if in.PosY != nil {
			out.PosY = clampInt(*in.PosY, 0, 3200)
		}
		if in.Width != nil {
			out.Width = clampInt(*in.Width, 180, 420)
		}
		if in.Height != nil {
			out.Height = clampInt(*in.Height, 150, 460)
		}
		if in.Rotation != nil {
			out.Rotation = clampInt(*in.Rotation, -12, 12)
		}
		if in.ZIndex != nil && *in.ZIndex > 0 {
			out.ZIndex = *in.ZIndex
		}
		if in.Pinned != nil {
			out.Pinned = *in.Pinned
		}
		out.UpdatedAtMs = nowMs

		newPin := 0
		if out.Pinned {
			newPin = 1
		}
		_, err := ex.ExecContext(txCtx,
			`UPDATE tkg_sticky_notes
			 SET title = ?, content = ?, style_kind = ?, shape_kind = ?, color_key = ?, bg_image_url = ?, font_style = ?,
			     pos_x = ?, pos_y = ?, width = ?, height = ?, rotation = ?, z_index = ?, pinned = ?, updated_at_ms = ?
			 WHERE id = ? AND tenant_id = ? AND workspace_id = ?`,
			out.Title, out.Content, out.StyleKind, out.ShapeKind, out.ColorKey, out.BgImageURL, out.FontStyle,
			out.PosX, out.PosY, out.Width, out.Height, out.Rotation, out.ZIndex, newPin, nowMs,
			noteID, rc.TenantID, rc.WorkspaceID,
		)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *Service) TearStickyNote(ctx context.Context, rc reqctx.RequestContext, noteID string) error {
	nowMs := time.Now().UnixMilli()
	return s.db.RunInTx(ctx, func(txCtx context.Context) error {
		res, err := s.db.WriteExec(txCtx).ExecContext(txCtx,
			`UPDATE tkg_sticky_notes SET torn_at_ms = ?, updated_at_ms = ?
			 WHERE id = ? AND tenant_id = ? AND workspace_id = ? AND `+visibilityGuardSQL,
			nowMs, nowMs, noteID, rc.TenantID, rc.WorkspaceID, rc.ActorID, rc.AllowPrivateInt(),
		)
		if err != nil {
			return err
		}
		if aff, _ := res.RowsAffected(); aff == 0 {
			return errs.New(404, "TKG_NOTE_NOT_FOUND", "STICKY_NOTE_NOT_FOUND", "随手贴不存在", false)
		}
		return nil
	})
}

func (s *Service) RestoreStickyNote(ctx context.Context, rc reqctx.RequestContext, noteID string) (*StickyNoteDTO, error) {
	nowMs := time.Now().UnixMilli()
	var out StickyNoteDTO
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		var maxZ sql.NullInt64
		_ = ex.QueryRowContext(txCtx,
			`SELECT MAX(z_index) FROM tkg_sticky_notes WHERE tenant_id = ? AND workspace_id = ?`,
			rc.TenantID, rc.WorkspaceID,
		).Scan(&maxZ)
		nextZ := int(maxZ.Int64) + 1
		res, err := ex.ExecContext(txCtx,
			`UPDATE tkg_sticky_notes SET torn_at_ms = NULL, z_index = ?, updated_at_ms = ?
			 WHERE id = ? AND tenant_id = ? AND workspace_id = ? AND `+visibilityGuardSQL,
			nextZ, nowMs, noteID, rc.TenantID, rc.WorkspaceID, rc.ActorID, rc.AllowPrivateInt(),
		)
		if err != nil {
			return err
		}
		if aff, _ := res.RowsAffected(); aff == 0 {
			return errs.New(404, "TKG_NOTE_NOT_FOUND", "STICKY_NOTE_NOT_FOUND", "随手贴不存在", false)
		}
		var pinInt int
		var tornMs sql.NullInt64
		return ex.QueryRowContext(txCtx,
			`SELECT id, workspace_id, owner_user_id, visibility, title, content, style_kind, shape_kind, color_key, bg_image_url, font_style,
			        pos_x, pos_y, width, height, rotation, z_index, pinned, torn_at_ms, created_at_ms, updated_at_ms
			 FROM tkg_sticky_notes WHERE id = ? AND tenant_id = ? AND workspace_id = ?`,
			noteID, rc.TenantID, rc.WorkspaceID,
		).Scan(
			&out.ID, &out.WorkspaceID, &out.OwnerUserID, &out.Visibility, &out.Title, &out.Content,
			&out.StyleKind, &out.ShapeKind, &out.ColorKey, &out.BgImageURL, &out.FontStyle,
			&out.PosX, &out.PosY, &out.Width, &out.Height, &out.Rotation, &out.ZIndex, &pinInt,
			&tornMs, &out.CreatedAtMs, &out.UpdatedAtMs,
		)
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *Service) DeleteStickyNotePermanent(ctx context.Context, rc reqctx.RequestContext, noteID string) error {
	return s.db.RunInTx(ctx, func(txCtx context.Context) error {
		res, err := s.db.WriteExec(txCtx).ExecContext(txCtx,
			`DELETE FROM tkg_sticky_notes
			 WHERE id = ? AND tenant_id = ? AND workspace_id = ? AND `+visibilityGuardSQL,
			noteID, rc.TenantID, rc.WorkspaceID, rc.ActorID, rc.AllowPrivateInt(),
		)
		if err != nil {
			return err
		}
		if aff, _ := res.RowsAffected(); aff == 0 {
			return errs.New(404, "TKG_NOTE_NOT_FOUND", "STICKY_NOTE_NOT_FOUND", "随手贴不存在", false)
		}
		return nil
	})
}
