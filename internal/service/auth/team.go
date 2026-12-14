package auth

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode"

	"taskgrid/internal/platform/crypto"
	"taskgrid/internal/platform/errs"
	"taskgrid/internal/platform/id"
	"taskgrid/internal/platform/ports"
	"taskgrid/internal/platform/reqctx"
)

func firstAvatarInitial(displayName, emailDisplay string) string {
	s := strings.TrimSpace(displayName)
	if s == "" {
		s = strings.TrimSpace(emailDisplay)
	}
	for _, r := range s {
		return string(unicode.ToUpper(r))
	}
	return "U"
}

func isValidWorkspaceRole(role string) bool {
	switch role {
	case reqctx.RoleOwner, reqctx.RoleAdmin, reqctx.RoleMember, reqctx.RoleViewer:
		return true
	default:
		return false
	}
}

// SearchUsers searches active users inside the caller's tenant by display name or non-synthetic email.
// When workspaceID is provided, it also reports each hit's active membership role in that workspace.
func (s *Service) SearchUsers(ctx context.Context, rc reqctx.RequestContext, query, workspaceID string, limit int) ([]ports.UserSearchItemDTO, error) {
	if rc.PrincipalType != reqctx.PrincipalUserSession {
		return nil, errs.New(403, "TKG_AUTH_FORBIDDEN", "HUMAN_SESSION_REQUIRED", "仅浏览器登录会话可搜索组织成员", false)
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return []ports.UserSearchItemDTO{}, nil
	}
	if limit <= 0 {
		limit = 15
	}
	if limit > 25 {
		limit = 25
	}
	workspaceID = strings.TrimSpace(workspaceID)
	if workspaceID != "" {
		if _, err := s.AuthorizeWorkspace(ctx, rc, workspaceID, "task:read"); err != nil {
			return nil, err
		}
	}

	// Escape wildcard characters with '!' so SQLite and MySQL 8.0 behave identically regardless of NO_BACKSLASH_ESCAPES.
	escaped := strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(strings.ToLower(q))
	pat := "%" + escaped + "%"

	var (
		rows *sql.Rows
		err  error
	)
	if workspaceID != "" {
		rows, err = s.db.ReadExec(ctx).QueryContext(ctx,
			`SELECT u.id, u.display_name, u.email, u.avatar_url, COALESCE(m.role, '')
			 FROM tkg_users u
			 LEFT JOIN tkg_workspace_members m
			   ON m.tenant_id = u.tenant_id AND m.workspace_id = ? AND m.user_id = u.id AND m.status = 'active'
			 WHERE u.tenant_id = ? AND u.status = 'active'
			   AND (LOWER(u.display_name) LIKE ? ESCAPE '!' OR (u.email_is_synthetic = 0 AND LOWER(u.email) LIKE ? ESCAPE '!'))
			 ORDER BY u.display_name ASC, u.id ASC
			 LIMIT ?`,
			workspaceID, rc.TenantID, pat, pat, limit,
		)
	} else {
		rows, err = s.db.ReadExec(ctx).QueryContext(ctx,
			`SELECT u.id, u.display_name, u.email, u.avatar_url, ''
			 FROM tkg_users u
			 WHERE u.tenant_id = ? AND u.status = 'active'
			   AND (LOWER(u.display_name) LIKE ? ESCAPE '!' OR (u.email_is_synthetic = 0 AND LOWER(u.email) LIKE ? ESCAPE '!'))
			 ORDER BY u.display_name ASC, u.id ASC
			 LIMIT ?`,
			rc.TenantID, pat, pat, limit,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ports.UserSearchItemDTO{}
	for rows.Next() {
		var (
			item     ports.UserSearchItemDTO
			rawEmail string
		)
		if err := rows.Scan(&item.ID, &item.DisplayName, &rawEmail, &item.AvatarURL, &item.MemberRole); err != nil {
			return nil, err
		}
		item.EmailDisplay = MaskEmailDisplay(rawEmail)
		item.AvatarInitial = firstAvatarInitial(item.DisplayName, item.EmailDisplay)
		out = append(out, item)
	}
	return out, nil
}

// AddWorkspaceMember adds an existing same-tenant user (by userId or email) into a TEAM workspace.
// Personal spaces strictly forbid collaborators.
func (s *Service) AddWorkspaceMember(ctx context.Context, rc reqctx.RequestContext, targetUserID, email, role string) (*ports.MemberDTO, error) {
	targetUserID = strings.TrimSpace(targetUserID)
	email = strings.ToLower(strings.TrimSpace(email))
	if targetUserID == "" && (email == "" || !strings.Contains(email, "@")) {
		return nil, errs.New(422, "TKG_AUTH_INVALID_INPUT", "INVALID_MEMBER_TARGET", "请选择要添加的成员或输入有效邮箱", false)
	}
	role = strings.ToLower(strings.TrimSpace(role))
	if role == "" {
		role = reqctx.RoleMember
	}
	if !isValidWorkspaceRole(role) {
		return nil, errs.New(422, "TKG_AUTH_INVALID_INPUT", "INVALID_ROLE", "不支持的成员角色", false)
	}
	if role == reqctx.RoleOwner && rc.Role != reqctx.RoleOwner {
		return nil, errs.New(403, "TKG_AUTH_FORBIDDEN", "OWNER_ROLE_REQUIRED", "仅团队所有者可授予所有者角色", false)
	}

	nowMs := time.Now().UnixMilli()
	var out ports.MemberDTO
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		if err := s.db.LockParentRow(txCtx, "tkg_workspaces", rc.TenantID, rc.WorkspaceID); err != nil {
			return err
		}
		ex := s.db.WriteExec(txCtx)
		var kind string
		if err := ex.QueryRowContext(txCtx,
			`SELECT kind FROM tkg_workspaces WHERE tenant_id = ? AND id = ? AND status = 'active'`,
			rc.TenantID, rc.WorkspaceID,
		).Scan(&kind); err != nil {
			return errs.New(404, "TKG_AUTH_WORKSPACE_NOT_FOUND", "WORKSPACE_NOT_FOUND", "工作空间不存在", false)
		}
		if kind != "team" {
			return errs.New(409, "TKG_AUTH_PERSONAL_SPACE", "PERSONAL_SPACE_NO_MEMBERS", "个人空间仅自己可见，不支持拉人协作，请先新建团队", false)
		}

		var (
			uid, displayName, rawEmail, avatarURL string
			uErr                                  error
		)
		if targetUserID != "" {
			uErr = ex.QueryRowContext(txCtx,
				`SELECT id, display_name, email, avatar_url FROM tkg_users WHERE tenant_id = ? AND id = ? AND status = 'active'`,
				rc.TenantID, targetUserID,
			).Scan(&uid, &displayName, &rawEmail, &avatarURL)
		} else {
			uErr = ex.QueryRowContext(txCtx,
				`SELECT id, display_name, email, avatar_url FROM tkg_users WHERE tenant_id = ? AND email = ? AND status = 'active'`,
				rc.TenantID, email,
			).Scan(&uid, &displayName, &rawEmail, &avatarURL)
		}
		if uErr != nil {
			return errs.New(404, "TKG_AUTH_USER_NOT_FOUND", "MEMBER_ACCOUNT_NOT_FOUND", "没有找到对应成员账号，请确认对方已登录过系统", false)
		}

		var status string
		qErr := ex.QueryRowContext(txCtx,
			`SELECT status FROM tkg_workspace_members WHERE tenant_id = ? AND workspace_id = ? AND user_id = ?`,
			rc.TenantID, rc.WorkspaceID, uid,
		).Scan(&status)
		if qErr == nil && status == "active" {
			return errs.New(409, "TKG_AUTH_MEMBER_EXISTS", "ALREADY_MEMBER", "对方已经是团队成员", false)
		}
		if s.quota != nil {
			if err := s.quota.CheckQuotaTx(txCtx, rc.TenantID, rc.WorkspaceID, "members", 1); err != nil {
				return err
			}
		}
		if qErr == nil {
			if _, err := ex.ExecContext(txCtx,
				`UPDATE tkg_workspace_members SET role = ?, status = 'active', joined_at_ms = ?, updated_at_ms = ?
				 WHERE tenant_id = ? AND workspace_id = ? AND user_id = ?`,
				role, nowMs, nowMs, rc.TenantID, rc.WorkspaceID, uid,
			); err != nil {
				return err
			}
		} else {
			if _, err := ex.ExecContext(txCtx,
				`INSERT INTO tkg_workspace_members (workspace_id, tenant_id, user_id, role, status, joined_at_ms, created_at_ms, updated_at_ms)
				 VALUES (?, ?, ?, ?, 'active', ?, ?, ?)`,
				rc.WorkspaceID, rc.TenantID, uid, role, nowMs, nowMs, nowMs,
			); err != nil {
				return err
			}
		}
		if _, err := ex.ExecContext(txCtx,
			`UPDATE tkg_workspaces SET acl_rev = acl_rev + 1, rev = rev + 1, updated_at_ms = ? WHERE tenant_id = ? AND id = ?`,
			nowMs, rc.TenantID, rc.WorkspaceID,
		); err != nil {
			return err
		}
		out = ports.MemberDTO{
			UserID:       uid,
			DisplayName:  displayName,
			EmailDisplay: MaskEmailDisplay(rawEmail),
			AvatarURL:    avatarURL,
			Role:         role,
			Status:       "active",
			JoinedAtMs:   nowMs,
		}
		if s.audit != nil {
			return s.audit.AppendInTx(txCtx, ports.AuditAppendCmd{
				TenantID: rc.TenantID, WorkspaceID: rc.WorkspaceID, Action: "workspace.member_add",
				ActorUserID: rc.ActorID, TargetType: "user", TargetID: uid, ClientIP: rc.ClientIP,
				Detail: map[string]any{"role": role}, NowMs: nowMs,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateWorkspaceMemberRole updates another active team member's role with strict last-owner & privilege escalation guards.
func (s *Service) UpdateWorkspaceMemberRole(ctx context.Context, rc reqctx.RequestContext, targetUserID, newRole string) (*ports.MemberDTO, error) {
	targetUserID = strings.TrimSpace(targetUserID)
	newRole = strings.ToLower(strings.TrimSpace(newRole))
	if targetUserID == "" {
		return nil, errs.New(422, "TKG_AUTH_INVALID_INPUT", "MISSING_USER_ID", "缺少成员标识", false)
	}
	if targetUserID == rc.ActorID {
		return nil, errs.New(400, "TKG_AUTH_INVALID_INPUT", "CANNOT_CHANGE_OWN_ROLE", "无法直接修改自己的团队角色", false)
	}
	if !isValidWorkspaceRole(newRole) {
		return nil, errs.New(422, "TKG_AUTH_INVALID_INPUT", "INVALID_ROLE", "不支持的成员角色", false)
	}
	if newRole == reqctx.RoleOwner && rc.Role != reqctx.RoleOwner {
		return nil, errs.New(403, "TKG_AUTH_FORBIDDEN", "OWNER_ROLE_REQUIRED", "仅团队所有者可授予所有者角色", false)
	}

	nowMs := time.Now().UnixMilli()
	var out ports.MemberDTO
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		if err := s.db.LockParentRow(txCtx, "tkg_workspaces", rc.TenantID, rc.WorkspaceID); err != nil {
			return err
		}
		ex := s.db.WriteExec(txCtx)
		var kind string
		if err := ex.QueryRowContext(txCtx,
			`SELECT kind FROM tkg_workspaces WHERE tenant_id = ? AND id = ? AND status = 'active'`,
			rc.TenantID, rc.WorkspaceID,
		).Scan(&kind); err != nil {
			return errs.New(404, "TKG_AUTH_WORKSPACE_NOT_FOUND", "WORKSPACE_NOT_FOUND", "工作空间不存在", false)
		}
		if kind != "team" {
			return errs.New(409, "TKG_AUTH_PERSONAL_SPACE", "PERSONAL_SPACE_NO_MEMBERS", "个人空间不支持成员角色管理", false)
		}

		var (
			currentRole, displayName, rawEmail, avatarURL string
			joinedAtMs                                    int64
		)
		if err := ex.QueryRowContext(txCtx,
			`SELECT m.role, m.joined_at_ms, u.display_name, u.email, u.avatar_url
			 FROM tkg_workspace_members m
			 JOIN tkg_users u ON u.id = m.user_id AND u.tenant_id = m.tenant_id
			 WHERE m.tenant_id = ? AND m.workspace_id = ? AND m.user_id = ? AND m.status = 'active'`,
			rc.TenantID, rc.WorkspaceID, targetUserID,
		).Scan(&currentRole, &joinedAtMs, &displayName, &rawEmail, &avatarURL); err != nil {
			return errs.New(404, "TKG_AUTH_MEMBER_NOT_FOUND", "MEMBER_NOT_FOUND", "目标成员不在当前团队中", false)
		}
		if currentRole == reqctx.RoleOwner && rc.Role != reqctx.RoleOwner {
			return errs.New(403, "TKG_AUTH_FORBIDDEN", "OWNER_ROLE_REQUIRED", "仅团队所有者可调整所有者的角色", false)
		}
		if currentRole == reqctx.RoleOwner && newRole != reqctx.RoleOwner {
			var ownerCnt int
			if err := ex.QueryRowContext(txCtx,
				`SELECT COUNT(*) FROM tkg_workspace_members WHERE tenant_id = ? AND workspace_id = ? AND role = 'owner' AND status = 'active'`,
				rc.TenantID, rc.WorkspaceID,
			).Scan(&ownerCnt); err != nil {
				return err
			}
			if ownerCnt <= 1 {
				return errs.New(409, "TKG_AUTH_LAST_OWNER", "CANNOT_DEMOTE_LAST_OWNER", "团队至少需要保留一名所有者，无法降级唯一所有者", false)
			}
		}

		if _, err := ex.ExecContext(txCtx,
			`UPDATE tkg_workspace_members SET role = ?, updated_at_ms = ?
			 WHERE tenant_id = ? AND workspace_id = ? AND user_id = ? AND status = 'active'`,
			newRole, nowMs, rc.TenantID, rc.WorkspaceID, targetUserID,
		); err != nil {
			return err
		}
		if _, err := ex.ExecContext(txCtx,
			`UPDATE tkg_workspaces SET acl_rev = acl_rev + 1, rev = rev + 1, updated_at_ms = ? WHERE tenant_id = ? AND id = ?`,
			nowMs, rc.TenantID, rc.WorkspaceID,
		); err != nil {
			return err
		}

		out = ports.MemberDTO{
			UserID:       targetUserID,
			DisplayName:  displayName,
			EmailDisplay: MaskEmailDisplay(rawEmail),
			AvatarURL:    avatarURL,
			Role:         newRole,
			Status:       "active",
			JoinedAtMs:   joinedAtMs,
		}
		if s.audit != nil {
			return s.audit.AppendInTx(txCtx, ports.AuditAppendCmd{
				TenantID: rc.TenantID, WorkspaceID: rc.WorkspaceID, Action: "workspace.member_role_update",
				ActorUserID: rc.ActorID, TargetType: "user", TargetID: targetUserID, ClientIP: rc.ClientIP,
				Detail: map[string]any{"fromRole": currentRole, "toRole": newRole}, NowMs: nowMs,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// RemoveWorkspaceMember removes another member from a team workspace, revokes their workspace API keys & realtime sockets.
func (s *Service) RemoveWorkspaceMember(ctx context.Context, rc reqctx.RequestContext, targetUserID string) error {
	targetUserID = strings.TrimSpace(targetUserID)
	if targetUserID == "" {
		return errs.New(422, "TKG_AUTH_INVALID_INPUT", "MISSING_USER_ID", "缺少成员标识", false)
	}
	if targetUserID == rc.ActorID {
		return errs.New(400, "TKG_AUTH_INVALID_INPUT", "USE_LEAVE_WORKSPACE", "如需退出当前团队，请点击「退出团队」", false)
	}

	nowMs := time.Now().UnixMilli()
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		if err := s.db.LockParentRow(txCtx, "tkg_workspaces", rc.TenantID, rc.WorkspaceID); err != nil {
			return err
		}
		ex := s.db.WriteExec(txCtx)
		var kind string
		if err := ex.QueryRowContext(txCtx,
			`SELECT kind FROM tkg_workspaces WHERE tenant_id = ? AND id = ? AND status = 'active'`,
			rc.TenantID, rc.WorkspaceID,
		).Scan(&kind); err != nil {
			return errs.New(404, "TKG_AUTH_WORKSPACE_NOT_FOUND", "WORKSPACE_NOT_FOUND", "工作空间不存在", false)
		}
		if kind != "team" {
			return errs.New(409, "TKG_AUTH_PERSONAL_SPACE", "PERSONAL_SPACE_NO_MEMBERS", "个人空间不支持成员移除", false)
		}

		var role string
		if err := ex.QueryRowContext(txCtx,
			`SELECT role FROM tkg_workspace_members WHERE tenant_id = ? AND workspace_id = ? AND user_id = ? AND status = 'active'`,
			rc.TenantID, rc.WorkspaceID, targetUserID,
		).Scan(&role); err != nil {
			return errs.New(404, "TKG_AUTH_MEMBER_NOT_FOUND", "MEMBER_NOT_FOUND", "目标成员不在当前团队中", false)
		}
		if role == reqctx.RoleOwner && rc.Role != reqctx.RoleOwner {
			return errs.New(403, "TKG_AUTH_FORBIDDEN", "OWNER_ROLE_REQUIRED", "仅团队所有者可移除其他所有者", false)
		}
		if role == reqctx.RoleOwner {
			var ownerCnt int
			if err := ex.QueryRowContext(txCtx,
				`SELECT COUNT(*) FROM tkg_workspace_members WHERE tenant_id = ? AND workspace_id = ? AND role = 'owner' AND status = 'active'`,
				rc.TenantID, rc.WorkspaceID,
			).Scan(&ownerCnt); err != nil {
				return err
			}
			if ownerCnt <= 1 {
				return errs.New(409, "TKG_AUTH_LAST_OWNER", "CANNOT_REMOVE_LAST_OWNER", "无法移除团队唯一的所有者", false)
			}
		}

		if _, err := ex.ExecContext(txCtx,
			`UPDATE tkg_workspace_members SET status = 'removed', updated_at_ms = ?
			 WHERE tenant_id = ? AND workspace_id = ? AND user_id = ?`,
			nowMs, rc.TenantID, rc.WorkspaceID, targetUserID,
		); err != nil {
			return err
		}
		if _, err := ex.ExecContext(txCtx,
			`UPDATE tkg_api_keys SET revoked_at_ms = ?, updated_at_ms = ?
			 WHERE tenant_id = ? AND creator_user_id = ? AND workspace_id = ? AND revoked_at_ms IS NULL`,
			nowMs, nowMs, rc.TenantID, targetUserID, rc.WorkspaceID,
		); err != nil {
			return err
		}
		if _, err := ex.ExecContext(txCtx,
			`UPDATE tkg_workspaces SET acl_rev = acl_rev + 1, rev = rev + 1, updated_at_ms = ? WHERE tenant_id = ? AND id = ?`,
			nowMs, rc.TenantID, rc.WorkspaceID,
		); err != nil {
			return err
		}
		if s.audit != nil {
			return s.audit.AppendInTx(txCtx, ports.AuditAppendCmd{
				TenantID: rc.TenantID, WorkspaceID: rc.WorkspaceID, Action: "workspace.member_remove",
				ActorUserID: rc.ActorID, TargetType: "user", TargetID: targetUserID, ClientIP: rc.ClientIP,
				Detail: map[string]any{"removedRole": role}, NowMs: nowMs,
			})
		}
		return nil
	})
	if err != nil {
		return err
	}
	if s.room != nil {
		s.room.RevokePrincipal(rc.TenantID, rc.WorkspaceID, targetUserID, "", 4403, "member_removed")
	}
	return nil
}

// LeaveWorkspace removes the caller's own membership from a team workspace (blocking personal spaces & sole owners).
func (s *Service) LeaveWorkspace(ctx context.Context, rc reqctx.RequestContext) error {
	if rc.PrincipalType != reqctx.PrincipalUserSession {
		return errs.New(403, "TKG_AUTH_FORBIDDEN", "HUMAN_SESSION_REQUIRED", "仅浏览器登录会话可退出团队", false)
	}
	nowMs := time.Now().UnixMilli()
	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		if err := s.db.LockParentRow(txCtx, "tkg_workspaces", rc.TenantID, rc.WorkspaceID); err != nil {
			return err
		}
		ex := s.db.WriteExec(txCtx)
		var kind string
		if err := ex.QueryRowContext(txCtx,
			`SELECT kind FROM tkg_workspaces WHERE tenant_id = ? AND id = ? AND status = 'active'`,
			rc.TenantID, rc.WorkspaceID,
		).Scan(&kind); err != nil {
			return errs.New(404, "TKG_AUTH_WORKSPACE_NOT_FOUND", "WORKSPACE_NOT_FOUND", "工作空间不存在", false)
		}
		if kind != "team" {
			return errs.New(409, "TKG_AUTH_PERSONAL_SPACE", "CANNOT_LEAVE_PERSONAL_SPACE", "无法退出个人空间", false)
		}

		var role string
		if err := ex.QueryRowContext(txCtx,
			`SELECT role FROM tkg_workspace_members WHERE tenant_id = ? AND workspace_id = ? AND user_id = ? AND status = 'active'`,
			rc.TenantID, rc.WorkspaceID, rc.ActorID,
		).Scan(&role); err != nil {
			return errs.New(404, "TKG_AUTH_MEMBER_NOT_FOUND", "NOT_A_MEMBER", "您已不在当前团队中", false)
		}
		if role == reqctx.RoleOwner {
			var ownerCnt int
			if err := ex.QueryRowContext(txCtx,
				`SELECT COUNT(*) FROM tkg_workspace_members WHERE tenant_id = ? AND workspace_id = ? AND role = 'owner' AND status = 'active'`,
				rc.TenantID, rc.WorkspaceID,
			).Scan(&ownerCnt); err != nil {
				return err
			}
			if ownerCnt <= 1 {
				return errs.New(409, "TKG_AUTH_LAST_OWNER", "CANNOT_LEAVE_LAST_OWNER", "您是该团队唯一的所有者，请先将其他成员设为所有者后再退出", false)
			}
		}

		if _, err := ex.ExecContext(txCtx,
			`UPDATE tkg_workspace_members SET status = 'removed', updated_at_ms = ?
			 WHERE tenant_id = ? AND workspace_id = ? AND user_id = ?`,
			nowMs, rc.TenantID, rc.WorkspaceID, rc.ActorID,
		); err != nil {
			return err
		}
		if _, err := ex.ExecContext(txCtx,
			`UPDATE tkg_api_keys SET revoked_at_ms = ?, updated_at_ms = ?
			 WHERE tenant_id = ? AND creator_user_id = ? AND workspace_id = ? AND revoked_at_ms IS NULL`,
			nowMs, nowMs, rc.TenantID, rc.ActorID, rc.WorkspaceID,
		); err != nil {
			return err
		}
		if _, err := ex.ExecContext(txCtx,
			`UPDATE tkg_workspaces SET acl_rev = acl_rev + 1, rev = rev + 1, updated_at_ms = ? WHERE tenant_id = ? AND id = ?`,
			nowMs, rc.TenantID, rc.WorkspaceID,
		); err != nil {
			return err
		}
		if s.audit != nil {
			return s.audit.AppendInTx(txCtx, ports.AuditAppendCmd{
				TenantID: rc.TenantID, WorkspaceID: rc.WorkspaceID, Action: "workspace.member_leave",
				ActorUserID: rc.ActorID, TargetType: "user", TargetID: rc.ActorID, ClientIP: rc.ClientIP,
				Detail: map[string]any{"role": role}, NowMs: nowMs,
			})
		}
		return nil
	})
	if err != nil {
		return err
	}
	if s.room != nil {
		s.room.RevokePrincipal(rc.TenantID, rc.WorkspaceID, rc.ActorID, "", 4403, "member_left")
	}
	return nil
}

// CreateInviteLink generates a shareable invite link for a TEAM workspace, returning the plaintext token once.
func (s *Service) CreateInviteLink(ctx context.Context, rc reqctx.RequestContext, role string, expiresInHours, maxUses int) (*ports.InviteLinkDTO, error) {
	role = strings.ToLower(strings.TrimSpace(role))
	if role != reqctx.RoleViewer {
		role = reqctx.RoleMember
	}
	if expiresInHours < 0 {
		expiresInHours = 0
	}
	if expiresInHours > 8760 {
		expiresInHours = 8760
	}
	if maxUses < 0 {
		maxUses = 0
	}
	if maxUses > 1000 {
		maxUses = 1000
	}

	rawToken, _, err := crypto.GeneratePrefixedCredential("tkg_inv_", 24)
	if err != nil {
		return nil, err
	}
	linkID := id.MustNew(id.PrefixInviteLink)
	tokenHash := crypto.SHA256HexString(rawToken)
	nowMs := time.Now().UnixMilli()

	var expArg any
	var expPtr *int64
	if expiresInHours > 0 {
		v := nowMs + int64(expiresInHours)*int64(time.Hour/time.Millisecond)
		expArg = v
		expPtr = &v
	}

	err = s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		var kind string
		if err := ex.QueryRowContext(txCtx,
			`SELECT kind FROM tkg_workspaces WHERE tenant_id = ? AND id = ? AND status = 'active'`,
			rc.TenantID, rc.WorkspaceID,
		).Scan(&kind); err != nil {
			return errs.New(404, "TKG_AUTH_WORKSPACE_NOT_FOUND", "WORKSPACE_NOT_FOUND", "工作空间不存在", false)
		}
		if kind != "team" {
			return errs.New(409, "TKG_AUTH_PERSONAL_SPACE", "PERSONAL_SPACE_NO_INVITE_LINKS", "个人空间仅自己可见，不支持生成邀请链接", false)
		}
		if _, err := ex.ExecContext(txCtx,
			`INSERT INTO tkg_workspace_invite_links
			 (id, tenant_id, workspace_id, token_hash, role, created_by_user_id, max_uses, use_count, expires_at_ms, created_at_ms, updated_at_ms)
			 VALUES (?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?)`,
			linkID, rc.TenantID, rc.WorkspaceID, tokenHash, role, rc.ActorID, maxUses, expArg, nowMs, nowMs,
		); err != nil {
			return err
		}
		if s.audit != nil {
			return s.audit.AppendInTx(txCtx, ports.AuditAppendCmd{
				TenantID: rc.TenantID, WorkspaceID: rc.WorkspaceID, Action: "workspace.invite_link_create",
				ActorUserID: rc.ActorID, TargetType: "invite_link", TargetID: linkID, ClientIP: rc.ClientIP,
				Detail: map[string]any{"role": role, "maxUses": maxUses, "expiresInHours": expiresInHours}, NowMs: nowMs,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return &ports.InviteLinkDTO{
		ID:              linkID,
		WorkspaceID:     rc.WorkspaceID,
		Role:            role,
		CreatedByUserID: rc.ActorID,
		MaxUses:         maxUses,
		UseCount:        0,
		ExpiresAtMs:     expPtr,
		Revoked:         false,
		CreatedAtMs:     nowMs,
		Token:           rawToken,
	}, nil
}

// ListInviteLinks lists invite links created for the team workspace (never exposing token or hash).
func (s *Service) ListInviteLinks(ctx context.Context, rc reqctx.RequestContext) ([]ports.InviteLinkDTO, error) {
	var kind string
	if err := s.db.ReadExec(ctx).QueryRowContext(ctx,
		`SELECT kind FROM tkg_workspaces WHERE tenant_id = ? AND id = ? AND status = 'active'`,
		rc.TenantID, rc.WorkspaceID,
	).Scan(&kind); err != nil {
		return nil, errs.New(404, "TKG_AUTH_WORKSPACE_NOT_FOUND", "WORKSPACE_NOT_FOUND", "工作空间不存在", false)
	}
	if kind != "team" {
		return []ports.InviteLinkDTO{}, nil
	}

	rows, err := s.db.ReadExec(ctx).QueryContext(ctx,
		`SELECT id, workspace_id, role, created_by_user_id, max_uses, use_count, expires_at_ms, revoked_at_ms, created_at_ms
		 FROM tkg_workspace_invite_links
		 WHERE tenant_id = ? AND workspace_id = ?
		 ORDER BY created_at_ms DESC
		 LIMIT 50`,
		rc.TenantID, rc.WorkspaceID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ports.InviteLinkDTO{}
	for rows.Next() {
		var (
			item  ports.InviteLinkDTO
			expMs sql.NullInt64
			revMs sql.NullInt64
		)
		if err := rows.Scan(&item.ID, &item.WorkspaceID, &item.Role, &item.CreatedByUserID,
			&item.MaxUses, &item.UseCount, &expMs, &revMs, &item.CreatedAtMs); err != nil {
			return nil, err
		}
		if expMs.Valid {
			v := expMs.Int64
			item.ExpiresAtMs = &v
		}
		item.Revoked = revMs.Valid && revMs.Int64 > 0
		out = append(out, item)
	}
	return out, nil
}

// RevokeInviteLink marks an invite link as revoked so it can no longer be used.
func (s *Service) RevokeInviteLink(ctx context.Context, rc reqctx.RequestContext, linkID string) error {
	nowMs := time.Now().UnixMilli()
	return s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		res, err := ex.ExecContext(txCtx,
			`UPDATE tkg_workspace_invite_links SET revoked_at_ms = ?, updated_at_ms = ?
			 WHERE id = ? AND tenant_id = ? AND workspace_id = ? AND revoked_at_ms IS NULL`,
			nowMs, nowMs, linkID, rc.TenantID, rc.WorkspaceID,
		)
		if err != nil {
			return err
		}
		aff, _ := res.RowsAffected()
		if aff == 0 {
			return errs.New(404, "TKG_AUTH_INVITE_NOT_FOUND", "INVITE_LINK_NOT_FOUND", "邀请链接不存在或已撤销", false)
		}
		if s.audit != nil {
			return s.audit.AppendInTx(txCtx, ports.AuditAppendCmd{
				TenantID: rc.TenantID, WorkspaceID: rc.WorkspaceID, Action: "workspace.invite_link_revoke",
				ActorUserID: rc.ActorID, TargetType: "invite_link", TargetID: linkID, ClientIP: rc.ClientIP,
				Detail: map[string]any{}, NowMs: nowMs,
			})
		}
		return nil
	})
}

// GetInviteLinkPreview validates an invite token for the authenticated caller and returns team preview details.
func (s *Service) GetInviteLinkPreview(ctx context.Context, rc reqctx.RequestContext, rawToken string) (*ports.InviteLinkPreviewDTO, error) {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return nil, errs.New(404, "TKG_AUTH_INVITE_NOT_FOUND", "INVALID_INVITE_TOKEN", "邀请链接无效", false)
	}
	tokenHash := crypto.SHA256HexString(rawToken)
	var (
		linkTenantID, wsID, wsName, wsKind, wsStatus, inviterName, role string
		maxUses, useCount                                               int
		expMs, revMs                                                    sql.NullInt64
	)
	err := s.db.ReadExec(ctx).QueryRowContext(ctx,
		`SELECT l.tenant_id, l.workspace_id, w.name, w.kind, w.status, COALESCE(u.display_name, ''), l.role,
		        l.max_uses, l.use_count, l.expires_at_ms, l.revoked_at_ms
		 FROM tkg_workspace_invite_links l
		 JOIN tkg_workspaces w ON w.id = l.workspace_id AND w.tenant_id = l.tenant_id
		 LEFT JOIN tkg_users u ON u.id = l.created_by_user_id AND u.tenant_id = l.tenant_id
		 WHERE l.token_hash = ?`,
		tokenHash,
	).Scan(&linkTenantID, &wsID, &wsName, &wsKind, &wsStatus, &inviterName, &role, &maxUses, &useCount, &expMs, &revMs)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errs.New(404, "TKG_AUTH_INVITE_NOT_FOUND", "INVITE_LINK_NOT_FOUND", "邀请链接无效或不存在", false)
		}
		return nil, err
	}
	if wsKind != "team" || wsStatus != "active" {
		return nil, errs.New(410, "TKG_AUTH_INVITE_GONE", "WORKSPACE_UNAVAILABLE", "目标团队已不可用", false)
	}
	if rc.TenantID != "" && linkTenantID != rc.TenantID {
		return nil, errs.New(403, "TKG_AUTH_FORBIDDEN", "INVITE_CROSS_TENANT", "当前账号不属于该团队所在组织，无法加入", false)
	}

	alreadyMember := false
	if rc.TenantID != "" && rc.ActorID != "" {
		var existingStatus string
		alreadyMember = s.db.ReadExec(ctx).QueryRowContext(ctx,
			`SELECT status FROM tkg_workspace_members WHERE tenant_id = ? AND workspace_id = ? AND user_id = ?`,
			rc.TenantID, wsID, rc.ActorID,
		).Scan(&existingStatus) == nil && existingStatus == "active"
	}

	nowMs := time.Now().UnixMilli()
	expired := expMs.Valid && expMs.Int64 > 0 && expMs.Int64 <= nowMs
	revoked := revMs.Valid && revMs.Int64 > 0
	usedUp := maxUses > 0 && useCount >= maxUses
	if (revoked || expired || usedUp) && !alreadyMember {
		return nil, errs.New(410, "TKG_AUTH_INVITE_GONE", "INVITE_LINK_EXPIRED_OR_REVOKED", "邀请链接已过期、已撤销或使用次数已满", false)
	}

	var expPtr *int64
	if expMs.Valid {
		v := expMs.Int64
		expPtr = &v
	}
	return &ports.InviteLinkPreviewDTO{
		WorkspaceID:   wsID,
		WorkspaceName: wsName,
		InviterName:   inviterName,
		Role:          role,
		ExpiresAtMs:   expPtr,
		AlreadyMember: alreadyMember,
	}, nil
}

// JoinInviteLink atomically validates an invite token, increments its usage count, and adds the caller to the team.
func (s *Service) JoinInviteLink(ctx context.Context, rc reqctx.RequestContext, rawToken string) (*ports.JoinInviteLinkResultDTO, error) {
	if rc.PrincipalType != reqctx.PrincipalUserSession {
		return nil, errs.New(403, "TKG_AUTH_FORBIDDEN", "HUMAN_SESSION_REQUIRED", "仅浏览器登录会话可通过邀请链接加入团队", false)
	}
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return nil, errs.New(404, "TKG_AUTH_INVITE_NOT_FOUND", "INVALID_INVITE_TOKEN", "邀请链接无效", false)
	}
	tokenHash := crypto.SHA256HexString(rawToken)
	nowMs := time.Now().UnixMilli()
	var out ports.JoinInviteLinkResultDTO

	err := s.db.RunInTx(ctx, func(txCtx context.Context) error {
		ex := s.db.WriteExec(txCtx)
		var (
			linkID, linkTenantID, wsID, wsName, wsKind, wsStatus, role string
			maxUses, useCount                                          int
			expMs, revMs                                               sql.NullInt64
		)
		if err := ex.QueryRowContext(txCtx,
			`SELECT l.id, l.tenant_id, l.workspace_id, w.name, w.kind, w.status, l.role,
			        l.max_uses, l.use_count, l.expires_at_ms, l.revoked_at_ms
			 FROM tkg_workspace_invite_links l
			 JOIN tkg_workspaces w ON w.id = l.workspace_id AND w.tenant_id = l.tenant_id
			 WHERE l.token_hash = ?`,
			tokenHash,
		).Scan(&linkID, &linkTenantID, &wsID, &wsName, &wsKind, &wsStatus, &role, &maxUses, &useCount, &expMs, &revMs); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return errs.New(404, "TKG_AUTH_INVITE_NOT_FOUND", "INVITE_LINK_NOT_FOUND", "邀请链接无效或不存在", false)
			}
			return err
		}
		if linkTenantID != rc.TenantID {
			return errs.New(403, "TKG_AUTH_FORBIDDEN", "INVITE_CROSS_TENANT", "当前账号不属于该团队所在组织，无法加入", false)
		}
		if wsKind != "team" || wsStatus != "active" {
			return errs.New(410, "TKG_AUTH_INVITE_GONE", "WORKSPACE_UNAVAILABLE", "目标团队已不可用", false)
		}

		// Serialize concurrent joins on this workspace so max_uses and membership are strictly atomic.
		if err := s.db.LockParentRow(txCtx, "tkg_workspaces", rc.TenantID, wsID); err != nil {
			return err
		}

		var existingRole, existingStatus string
		mErr := ex.QueryRowContext(txCtx,
			`SELECT role, status FROM tkg_workspace_members WHERE tenant_id = ? AND workspace_id = ? AND user_id = ?`,
			rc.TenantID, wsID, rc.ActorID,
		).Scan(&existingRole, &existingStatus)
		if mErr == nil && existingStatus == "active" {
			out = ports.JoinInviteLinkResultDTO{
				WorkspaceID:   wsID,
				WorkspaceName: wsName,
				Role:          existingRole,
				AlreadyMember: true,
			}
			return nil
		}

		if s.quota != nil {
			if err := s.quota.CheckQuotaTx(txCtx, rc.TenantID, wsID, "members", 1); err != nil {
				return err
			}
		}

		// Re-check link state under lock before consuming one use.
		if err := ex.QueryRowContext(txCtx,
			`SELECT max_uses, use_count, expires_at_ms, revoked_at_ms FROM tkg_workspace_invite_links WHERE tenant_id = ? AND id = ?`,
			rc.TenantID, linkID,
		).Scan(&maxUses, &useCount, &expMs, &revMs); err != nil {
			return err
		}
		if (revMs.Valid && revMs.Int64 > 0) || (expMs.Valid && expMs.Int64 > 0 && expMs.Int64 <= nowMs) || (maxUses > 0 && useCount >= maxUses) {
			return errs.New(410, "TKG_AUTH_INVITE_GONE", "INVITE_LINK_EXPIRED_OR_REVOKED", "邀请链接已过期、已撤销或使用次数已满", false)
		}

		res, err := ex.ExecContext(txCtx,
			`UPDATE tkg_workspace_invite_links SET use_count = use_count + 1, updated_at_ms = ?
			 WHERE tenant_id = ? AND id = ? AND revoked_at_ms IS NULL AND (expires_at_ms IS NULL OR expires_at_ms = 0 OR expires_at_ms > ?) AND (max_uses = 0 OR use_count < max_uses)`,
			nowMs, rc.TenantID, linkID, nowMs,
		)
		if err != nil {
			return err
		}
		if aff, _ := res.RowsAffected(); aff != 1 {
			return errs.New(410, "TKG_AUTH_INVITE_GONE", "INVITE_LINK_EXHAUSTED", "邀请链接使用次数已满或已被撤销", false)
		}

		if mErr == nil {
			if _, err := ex.ExecContext(txCtx,
				`UPDATE tkg_workspace_members SET role = ?, status = 'active', joined_at_ms = ?, updated_at_ms = ?
				 WHERE tenant_id = ? AND workspace_id = ? AND user_id = ?`,
				role, nowMs, nowMs, rc.TenantID, wsID, rc.ActorID,
			); err != nil {
				return err
			}
		} else {
			if _, err := ex.ExecContext(txCtx,
				`INSERT INTO tkg_workspace_members (workspace_id, tenant_id, user_id, role, status, joined_at_ms, created_at_ms, updated_at_ms)
				 VALUES (?, ?, ?, ?, 'active', ?, ?, ?)`,
				wsID, rc.TenantID, rc.ActorID, role, nowMs, nowMs, nowMs,
			); err != nil {
				return err
			}
		}

		if _, err := ex.ExecContext(txCtx,
			`UPDATE tkg_workspaces SET acl_rev = acl_rev + 1, rev = rev + 1, updated_at_ms = ? WHERE tenant_id = ? AND id = ?`,
			nowMs, rc.TenantID, wsID,
		); err != nil {
			return err
		}

		out = ports.JoinInviteLinkResultDTO{
			WorkspaceID:   wsID,
			WorkspaceName: wsName,
			Role:          role,
			AlreadyMember: false,
		}
		if s.audit != nil {
			return s.audit.AppendInTx(txCtx, ports.AuditAppendCmd{
				TenantID: rc.TenantID, WorkspaceID: wsID, Action: "workspace.invite_link_join",
				ActorUserID: rc.ActorID, TargetType: "invite_link", TargetID: linkID, ClientIP: rc.ClientIP,
				Detail: map[string]any{"role": role}, NowMs: nowMs,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}
