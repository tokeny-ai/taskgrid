package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

type MigrationStep struct {
	Version   string
	SQLiteSQL []string
	MySQLSQL  []string
}

// MigrateUp runs all ordered dual-engine migrations idempotently with SHA-256 tamper verification.
func (d *DB) MigrateUp(ctx context.Context) error {
	bootSQL := `CREATE TABLE IF NOT EXISTS tkg_schema_migrations (
		version VARCHAR(32) NOT NULL PRIMARY KEY,
		checksum VARCHAR(64) NOT NULL,
		applied_at_ms BIGINT NOT NULL
	)`
	if d.driver == DriverMySQL {
		bootSQL += ` ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`
	}
	if _, err := d.writePool.ExecContext(ctx, bootSQL); err != nil {
		return fmt.Errorf("bootstrap tkg_schema_migrations: %w", err)
	}

	steps := AllMigrations()
	for _, step := range steps {
		stmts := step.SQLiteSQL
		if d.driver == DriverMySQL {
			stmts = step.MySQLSQL
		}
		joined := strings.Join(stmts, "\n;\n")
		checksum := sha256Hex(step.Version + "|" + d.driver + "|" + joined)

		var existingChecksum string
		err := d.writePool.QueryRowContext(ctx,
			`SELECT checksum FROM tkg_schema_migrations WHERE version = ?`, step.Version,
		).Scan(&existingChecksum)
		if err == nil {
			if existingChecksum != checksum {
				return fmt.Errorf("migration %s checksum mismatch (expected %s, db has %s)", step.Version, checksum, existingChecksum)
			}
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("check migration %s: %w", step.Version, err)
		}

		for i, stmt := range stmts {
			trimmed := strings.TrimSpace(stmt)
			if trimmed == "" {
				continue
			}
			if _, execErr := d.writePool.ExecContext(ctx, trimmed); execErr != nil {
				return fmt.Errorf("migration %s stmt #%d failed: %w", step.Version, i+1, execErr)
			}
		}

		nowMs := time.Now().UnixMilli()
		if _, err := d.writePool.ExecContext(ctx,
			`INSERT INTO tkg_schema_migrations (version, checksum, applied_at_ms) VALUES (?, ?, ?)`,
			step.Version, checksum, nowMs,
		); err != nil {
			return fmt.Errorf("record migration %s: %w", step.Version, err)
		}
	}

	return d.ensureSystemAnchors(ctx)
}

func (d *DB) ensureSystemAnchors(ctx context.Context) error {
	nowMs := time.Now().UnixMilli()
	return d.RunInTx(ctx, func(txCtx context.Context) error {
		exec := d.WriteExec(txCtx)
		// System Catalog Tenant (for 16 built-in SOP templates & China statutory calendar)
		var cnt int
		if err := exec.QueryRowContext(txCtx, `SELECT COUNT(*) FROM tkg_tenants WHERE id = ?`, SystemCatalogTenantID).Scan(&cnt); err != nil {
			return err
		}
		if cnt == 0 {
			if _, err := exec.ExecContext(txCtx,
				`INSERT INTO tkg_tenants (id, slug, name, plan_tier, status, created_at_ms, updated_at_ms)
				 VALUES (?, 'system-catalog', 'TaskGrid System Catalog', 'enterprise', 'active', ?, ?)`,
				SystemCatalogTenantID, nowMs, nowMs,
			); err != nil {
				return err
			}
		}
		if err := exec.QueryRowContext(txCtx, `SELECT COUNT(*) FROM tkg_calendars WHERE id = ?`, SystemChinaCalendarID).Scan(&cnt); err != nil {
			return err
		}
		if cnt == 0 {
			if _, err := exec.ExecContext(txCtx,
				`INSERT INTO tkg_calendars (id, tenant_id, workspace_id, name, timezone, workweek_mask, use_cn_statutory, override_days_json, is_default, created_at_ms, updated_at_ms)
				 VALUES (?, ?, NULL, '中国法定工作日历（含国务院调休）', 'Asia/Shanghai', 62, 1, '{}', 1, ?, ?)`,
				SystemChinaCalendarID, SystemCatalogTenantID, nowMs, nowMs,
			); err != nil {
				return err
			}
		}
		return nil
	})
}

// AllMigrations defines the complete 30-table schema (D01-D08 v1.1.0) in dependency-safe topological order.
func AllMigrations() []MigrationStep {
	return []MigrationStep{
		migrationV01AuthFoundation(),
		migrationV02TaskDomain(),
		migrationV03FocusAndSched(),
		migrationV04CollabAndCodec(),
		migrationV05PhaseGridBridge(),
		migrationV06AICopilot(),
		migrationV08GovernanceAndAudit(),
		migrationV09HabitsCheckin(),
		migrationV10WorkspaceInviteLinks(),
		migrationV11StickyNotes(),
		migrationV12OAuth21(),
	}
}

func migrationV01AuthFoundation() MigrationStep {
	mysql := []string{
		`CREATE TABLE IF NOT EXISTS tkg_tenants (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			slug VARCHAR(64) NOT NULL,
			name VARCHAR(128) NOT NULL,
			plan_tier VARCHAR(32) NOT NULL DEFAULT 'free' CHECK (plan_tier IN ('free', 'pro', 'team', 'enterprise')),
			status VARCHAR(32) NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'suspended')),
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			UNIQUE KEY uk_tkg_tenants_slug (slug)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,

		`CREATE TABLE IF NOT EXISTS tkg_users (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			email VARCHAR(191) NOT NULL,
			email_is_synthetic TINYINT NOT NULL DEFAULT 0 CHECK (email_is_synthetic IN (0, 1)),
			password_hash VARCHAR(255) NOT NULL DEFAULT '',
			display_name VARCHAR(128) NOT NULL,
			avatar_url VARCHAR(512) NOT NULL DEFAULT '',
			external_member_id BIGINT NULL DEFAULT NULL,
			tokeny_api_key_enc VARCHAR(512) NOT NULL DEFAULT '',
			tokeny_key_last4 VARCHAR(16) NOT NULL DEFAULT '',
			tokeny_gateway_url VARCHAR(255) NOT NULL DEFAULT '',
			tokeny_recharge_url VARCHAR(255) NOT NULL DEFAULT 'https://tokeny-ai.com/membership',
			status VARCHAR(32) NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
			last_login_at_ms BIGINT NOT NULL DEFAULT 0,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			UNIQUE KEY uk_tkg_users_tenant_email (tenant_id, email),
			UNIQUE KEY uk_tkg_users_ext_member (external_member_id),
			KEY idx_tkg_users_tenant (tenant_id),
			CONSTRAINT fk_tkg_users_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,

		`CREATE TABLE IF NOT EXISTS tkg_sessions (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			user_id VARCHAR(32) NOT NULL,
			active_workspace_id VARCHAR(32) NULL DEFAULT NULL,
			token_hash VARCHAR(64) NOT NULL,
			client_ip VARCHAR(64) NOT NULL DEFAULT '',
			user_agent VARCHAR(255) NOT NULL DEFAULT '',
			expires_at_ms BIGINT NOT NULL,
			revoked_at_ms BIGINT NULL DEFAULT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			UNIQUE KEY uk_tkg_sessions_token (token_hash),
			KEY idx_tkg_sessions_user (tenant_id, user_id),
			KEY idx_tkg_sessions_exp (expires_at_ms),
			CONSTRAINT fk_tkg_sessions_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_sessions_user FOREIGN KEY (user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,

		`CREATE TABLE IF NOT EXISTS tkg_workspaces (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			slug VARCHAR(64) NOT NULL,
			name VARCHAR(128) NOT NULL,
			kind VARCHAR(32) NOT NULL DEFAULT 'team' CHECK (kind IN ('personal', 'team')),
			timezone VARCHAR(64) NOT NULL DEFAULT 'Asia/Shanghai',
			daily_capacity_min INT NOT NULL DEFAULT 360,
			workday_start_tick SMALLINT NOT NULL DEFAULT 36,
			workday_end_tick SMALLINT NOT NULL DEFAULT 74,
			break_start_tick SMALLINT NOT NULL DEFAULT 48,
			break_end_tick SMALLINT NOT NULL DEFAULT 54,
			is_default TINYINT NOT NULL DEFAULT 0 CHECK (is_default IN (0, 1)),
			rev BIGINT NOT NULL DEFAULT 1,
			acl_rev BIGINT NOT NULL DEFAULT 1,
			status VARCHAR(32) NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived')),
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			UNIQUE KEY uk_tkg_workspaces_slug (tenant_id, slug),
			KEY idx_tkg_workspaces_tenant (tenant_id),
			CONSTRAINT fk_tkg_workspaces_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,

		`CREATE TABLE IF NOT EXISTS tkg_workspace_members (
			workspace_id VARCHAR(32) NOT NULL,
			user_id VARCHAR(32) NOT NULL,
			tenant_id VARCHAR(32) NOT NULL,
			role VARCHAR(32) NOT NULL DEFAULT 'member' CHECK (role IN ('owner', 'admin', 'member', 'viewer')),
			status VARCHAR(32) NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'removed')),
			joined_at_ms BIGINT NOT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			PRIMARY KEY (workspace_id, user_id),
			KEY idx_tkg_wm_user (tenant_id, user_id, status),
			KEY idx_tkg_wm_tenant (tenant_id),
			CONSTRAINT fk_tkg_wm_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_wm_workspace FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_wm_user FOREIGN KEY (user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,

		`CREATE TABLE IF NOT EXISTS tkg_api_keys (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NULL DEFAULT NULL,
			creator_user_id VARCHAR(32) NOT NULL,
			name VARCHAR(128) NOT NULL,
			key_prefix VARCHAR(24) NOT NULL,
			secret_hash VARCHAR(64) NOT NULL,
			scopes_json LONGTEXT NOT NULL,
			allow_private_vault TINYINT NOT NULL DEFAULT 0 CHECK (allow_private_vault IN (0, 1)),
			expires_at_ms BIGINT NULL DEFAULT NULL,
			last_used_at_ms BIGINT NULL DEFAULT NULL,
			revoked_at_ms BIGINT NULL DEFAULT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			UNIQUE KEY uk_tkg_apikeys_hash (secret_hash),
			KEY idx_tkg_apikeys_ws (tenant_id, workspace_id),
			KEY idx_tkg_apikeys_creator (creator_user_id),
			CONSTRAINT fk_tkg_apikeys_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_apikeys_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_apikeys_creator FOREIGN KEY (creator_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,

		`CREATE TABLE IF NOT EXISTS tkg_confirm_tokens (
			token_hash VARCHAR(64) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NULL DEFAULT NULL,
			actor_user_id VARCHAR(32) NOT NULL,
			action VARCHAR(64) NOT NULL,
			target_id VARCHAR(64) NOT NULL,
			params_hash VARCHAR(64) NOT NULL,
			expires_at_ms BIGINT NOT NULL,
			consumed_at_ms BIGINT NULL DEFAULT NULL,
			created_at_ms BIGINT NOT NULL,
			KEY idx_tkg_cfm_tenant_exp (tenant_id, expires_at_ms),
			KEY idx_tkg_cfm_actor (actor_user_id),
			CONSTRAINT fk_tkg_cfm_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_cfm_actor FOREIGN KEY (actor_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,

		`CREATE TABLE IF NOT EXISTS tkg_idempotency_keys (
			tenant_id VARCHAR(32) NOT NULL,
			actor_user_id VARCHAR(32) NOT NULL,
			idempotency_key VARCHAR(64) NOT NULL,
			method VARCHAR(16) NOT NULL,
			route_path VARCHAR(191) NOT NULL,
			req_hash VARCHAR(64) NOT NULL,
			state VARCHAR(16) NOT NULL DEFAULT 'in_progress' CHECK (state IN ('in_progress', 'completed')),
			http_status INT NOT NULL DEFAULT 0,
			response_body_json LONGTEXT NOT NULL,
			expires_at_ms BIGINT NOT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			PRIMARY KEY (tenant_id, actor_user_id, idempotency_key),
			KEY idx_tkg_idem_exp (expires_at_ms),
			CONSTRAINT fk_tkg_idem_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,
	}

	sqlite := []string{
		`CREATE TABLE IF NOT EXISTS tkg_tenants (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			slug VARCHAR(64) NOT NULL UNIQUE,
			name VARCHAR(128) NOT NULL,
			plan_tier VARCHAR(32) NOT NULL DEFAULT 'free' CHECK (plan_tier IN ('free', 'pro', 'team', 'enterprise')),
			status VARCHAR(32) NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'suspended')),
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS tkg_users (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			email VARCHAR(191) NOT NULL,
			email_is_synthetic TINYINT NOT NULL DEFAULT 0 CHECK (email_is_synthetic IN (0, 1)),
			password_hash VARCHAR(255) NOT NULL DEFAULT '',
			display_name VARCHAR(128) NOT NULL,
			avatar_url VARCHAR(512) NOT NULL DEFAULT '',
			external_member_id BIGINT NULL DEFAULT NULL UNIQUE,
			tokeny_api_key_enc VARCHAR(512) NOT NULL DEFAULT '',
			tokeny_key_last4 VARCHAR(16) NOT NULL DEFAULT '',
			tokeny_gateway_url VARCHAR(255) NOT NULL DEFAULT '',
			tokeny_recharge_url VARCHAR(255) NOT NULL DEFAULT 'https://tokeny-ai.com/membership',
			status VARCHAR(32) NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
			last_login_at_ms BIGINT NOT NULL DEFAULT 0,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			UNIQUE (tenant_id, email),
			CONSTRAINT fk_tkg_users_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_users_tenant ON tkg_users (tenant_id)`,
		`CREATE TABLE IF NOT EXISTS tkg_sessions (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			user_id VARCHAR(32) NOT NULL,
			active_workspace_id VARCHAR(32) NULL DEFAULT NULL,
			token_hash VARCHAR(64) NOT NULL UNIQUE,
			client_ip VARCHAR(64) NOT NULL DEFAULT '',
			user_agent VARCHAR(255) NOT NULL DEFAULT '',
			expires_at_ms BIGINT NOT NULL,
			revoked_at_ms BIGINT NULL DEFAULT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			CONSTRAINT fk_tkg_sessions_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_sessions_user FOREIGN KEY (user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_sessions_user ON tkg_sessions (tenant_id, user_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_sessions_user_fk ON tkg_sessions (user_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_sessions_exp ON tkg_sessions (expires_at_ms)`,
		`CREATE TABLE IF NOT EXISTS tkg_workspaces (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			slug VARCHAR(64) NOT NULL,
			name VARCHAR(128) NOT NULL,
			kind VARCHAR(32) NOT NULL DEFAULT 'team' CHECK (kind IN ('personal', 'team')),
			timezone VARCHAR(64) NOT NULL DEFAULT 'Asia/Shanghai',
			daily_capacity_min INT NOT NULL DEFAULT 360,
			workday_start_tick SMALLINT NOT NULL DEFAULT 36,
			workday_end_tick SMALLINT NOT NULL DEFAULT 74,
			break_start_tick SMALLINT NOT NULL DEFAULT 48,
			break_end_tick SMALLINT NOT NULL DEFAULT 54,
			is_default TINYINT NOT NULL DEFAULT 0 CHECK (is_default IN (0, 1)),
			rev BIGINT NOT NULL DEFAULT 1,
			acl_rev BIGINT NOT NULL DEFAULT 1,
			status VARCHAR(32) NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived')),
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			UNIQUE (tenant_id, slug),
			CONSTRAINT fk_tkg_workspaces_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_workspaces_tenant ON tkg_workspaces (tenant_id)`,
		`CREATE TABLE IF NOT EXISTS tkg_workspace_members (
			workspace_id VARCHAR(32) NOT NULL,
			user_id VARCHAR(32) NOT NULL,
			tenant_id VARCHAR(32) NOT NULL,
			role VARCHAR(32) NOT NULL DEFAULT 'member' CHECK (role IN ('owner', 'admin', 'member', 'viewer')),
			status VARCHAR(32) NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'removed')),
			joined_at_ms BIGINT NOT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			PRIMARY KEY (workspace_id, user_id),
			CONSTRAINT fk_tkg_wm_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_wm_workspace FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_wm_user FOREIGN KEY (user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_wm_user ON tkg_workspace_members (tenant_id, user_id, status)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_wm_user_fk ON tkg_workspace_members (user_id)`,
		`CREATE TABLE IF NOT EXISTS tkg_api_keys (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NULL DEFAULT NULL,
			creator_user_id VARCHAR(32) NOT NULL,
			name VARCHAR(128) NOT NULL,
			key_prefix VARCHAR(24) NOT NULL,
			secret_hash VARCHAR(64) NOT NULL UNIQUE,
			scopes_json TEXT NOT NULL,
			allow_private_vault TINYINT NOT NULL DEFAULT 0 CHECK (allow_private_vault IN (0, 1)),
			expires_at_ms BIGINT NULL DEFAULT NULL,
			last_used_at_ms BIGINT NULL DEFAULT NULL,
			revoked_at_ms BIGINT NULL DEFAULT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			CONSTRAINT fk_tkg_apikeys_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_apikeys_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_apikeys_creator FOREIGN KEY (creator_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_apikeys_ws_fk ON tkg_api_keys (workspace_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_apikeys_creator_fk ON tkg_api_keys (creator_user_id)`,
		`CREATE TABLE IF NOT EXISTS tkg_confirm_tokens (
			token_hash VARCHAR(64) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NULL DEFAULT NULL,
			actor_user_id VARCHAR(32) NOT NULL,
			action VARCHAR(64) NOT NULL,
			target_id VARCHAR(64) NOT NULL,
			params_hash VARCHAR(64) NOT NULL,
			expires_at_ms BIGINT NOT NULL,
			consumed_at_ms BIGINT NULL DEFAULT NULL,
			created_at_ms BIGINT NOT NULL,
			CONSTRAINT fk_tkg_cfm_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_cfm_actor FOREIGN KEY (actor_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_cfm_actor_fk ON tkg_confirm_tokens (actor_user_id)`,
		`CREATE TABLE IF NOT EXISTS tkg_idempotency_keys (
			tenant_id VARCHAR(32) NOT NULL,
			actor_user_id VARCHAR(32) NOT NULL,
			idempotency_key VARCHAR(64) NOT NULL,
			method VARCHAR(16) NOT NULL,
			route_path VARCHAR(191) NOT NULL,
			req_hash VARCHAR(64) NOT NULL,
			state VARCHAR(16) NOT NULL DEFAULT 'in_progress' CHECK (state IN ('in_progress', 'completed')),
			http_status INT NOT NULL DEFAULT 0,
			response_body_json TEXT NOT NULL,
			expires_at_ms BIGINT NOT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			PRIMARY KEY (tenant_id, actor_user_id, idempotency_key),
			CONSTRAINT fk_tkg_idem_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_idem_exp ON tkg_idempotency_keys (expires_at_ms)`,
	}
	return MigrationStep{Version: "0001_auth_foundation", SQLiteSQL: sqlite, MySQLSQL: mysql}
}

func migrationV02TaskDomain() MigrationStep {
	mysql := []string{
		`CREATE TABLE IF NOT EXISTS tkg_lists (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			owner_user_id VARCHAR(32) NOT NULL,
			name VARCHAR(128) NOT NULL,
			kind VARCHAR(32) NOT NULL CHECK (kind IN ('inbox', 'triage', 'personal', 'team')),
			visibility VARCHAR(16) NOT NULL CHECK (visibility IN ('private', 'team')),
			color_hex VARCHAR(16) NOT NULL DEFAULT '#4f46e5',
			icon_name VARCHAR(32) NOT NULL DEFAULT 'list-todo',
			sort_key VARCHAR(64) NOT NULL DEFAULT 'V',
			is_system_anchor TINYINT NOT NULL DEFAULT 0 CHECK (is_system_anchor IN (0, 1)),
			is_archived TINYINT NOT NULL DEFAULT 0 CHECK (is_archived IN (0, 1)),
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			KEY idx_tkg_lists_ws_vis (tenant_id, workspace_id, visibility, sort_key),
			KEY idx_tkg_lists_owner (owner_user_id),
			KEY idx_tkg_lists_ws_fk (workspace_id),
			CONSTRAINT fk_tkg_lists_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_lists_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_lists_owner FOREIGN KEY (owner_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,

		`CREATE TABLE IF NOT EXISTS tkg_templates (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NULL DEFAULT NULL,
			created_by_user_id VARCHAR(32) NULL DEFAULT NULL,
			slug VARCHAR(64) NOT NULL,
			title VARCHAR(160) NOT NULL,
			category VARCHAR(64) NOT NULL,
			role_tag VARCHAR(64) NOT NULL,
			summary VARCHAR(512) NOT NULL,
			target_scope VARCHAR(16) NOT NULL DEFAULT 'team' CHECK (target_scope IN ('private', 'team')),
			is_builtin TINYINT NOT NULL DEFAULT 0 CHECK (is_builtin IN (0, 1)),
			payload_json LONGTEXT NOT NULL,
			usage_count INT NOT NULL DEFAULT 0,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			UNIQUE KEY uk_tkg_templates_slug (tenant_id, slug),
			KEY idx_tkg_templates_cat (tenant_id, category),
			KEY idx_tkg_templates_ws_fk (workspace_id),
			CONSTRAINT fk_tkg_templates_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_templates_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,

		`CREATE TABLE IF NOT EXISTS tkg_tasks (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			list_id VARCHAR(32) NOT NULL,
			owner_user_id VARCHAR(32) NOT NULL,
			assignee_user_id VARCHAR(32) NULL DEFAULT NULL,
			source_template_id VARCHAR(32) NULL DEFAULT NULL,
			visibility VARCHAR(16) NOT NULL CHECK (visibility IN ('private', 'team')),
			title VARCHAR(255) NOT NULL,
			notes_md LONGTEXT NOT NULL,
			status VARCHAR(32) NOT NULL DEFAULT 'todo' CHECK (status IN ('triage', 'todo', 'doing', 'blocked', 'done', 'cancelled')),
			priority VARCHAR(16) NOT NULL DEFAULT 'p2' CHECK (priority IN ('p0', 'p1', 'p2', 'p3')),
			progress_pct SMALLINT NOT NULL DEFAULT 0 CHECK (progress_pct >= 0 AND progress_pct <= 100),
			drive_progress_by_checklist TINYINT NOT NULL DEFAULT 1 CHECK (drive_progress_by_checklist IN (0, 1)),
			estimate_min INT NOT NULL DEFAULT 30 CHECK (estimate_min >= 0 AND estimate_min <= 14400),
			min_chunk_min SMALLINT NOT NULL DEFAULT 30 CHECK (min_chunk_min >= 15 AND min_chunk_min <= 480),
			actual_focus_min INT NOT NULL DEFAULT 0,
			plan_day_ymd INT NOT NULL DEFAULT 0,
			due_at_ms BIGINT NULL DEFAULT NULL,
			due_tick SMALLINT NOT NULL DEFAULT -1,
			completed_at_ms BIGINT NULL DEFAULT NULL,
			blocked_reason VARCHAR(255) NOT NULL DEFAULT '',
			tags_json LONGTEXT NOT NULL,
			sort_key VARCHAR(64) NOT NULL DEFAULT 'V',
			hlc_ts BIGINT NOT NULL,
			hlc_map_json LONGTEXT NOT NULL,
			mutation_origin VARCHAR(32) NOT NULL DEFAULT 'local_user' CHECK (mutation_origin IN ('local_user', 'local_ai_confirmed', 'remote_phasegrid', 'system_recurrence')),
			remote_readonly_state VARCHAR(32) NOT NULL DEFAULT 'none' CHECK (remote_readonly_state IN ('none', 'remote_summary_readonly', 'remote_project_readonly', 'remote_deleted')),
			row_rev BIGINT NOT NULL DEFAULT 1,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			KEY idx_tkg_tasks_ws_vis_status (tenant_id, workspace_id, visibility, status, sort_key),
			KEY idx_tkg_tasks_list_sort (tenant_id, list_id, sort_key),
			KEY idx_tkg_tasks_owner (tenant_id, owner_user_id, visibility, status),
			KEY idx_tkg_tasks_assignee (assignee_user_id),
			KEY idx_tkg_tasks_list_fk (list_id),
			KEY idx_tkg_tasks_ws_fk (workspace_id),
			CONSTRAINT fk_tkg_tasks_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_tasks_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_tasks_list FOREIGN KEY (list_id) REFERENCES tkg_lists (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_tasks_owner FOREIGN KEY (owner_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_tasks_assignee FOREIGN KEY (assignee_user_id) REFERENCES tkg_users (id) ON DELETE SET NULL,
			CONSTRAINT fk_tkg_tasks_tpl FOREIGN KEY (source_template_id) REFERENCES tkg_templates (id) ON DELETE SET NULL
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,

		`CREATE TABLE IF NOT EXISTS tkg_checklists (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			task_id VARCHAR(32) NOT NULL,
			owner_user_id VARCHAR(32) NOT NULL,
			visibility VARCHAR(16) NOT NULL CHECK (visibility IN ('private', 'team')),
			title VARCHAR(255) NOT NULL,
			is_checked TINYINT NOT NULL DEFAULT 0 CHECK (is_checked IN (0, 1)),
			estimate_min SMALLINT NOT NULL DEFAULT 15,
			sort_key VARCHAR(64) NOT NULL DEFAULT 'V',
			hlc_ts BIGINT NOT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			KEY idx_tkg_chk_task_sort (tenant_id, task_id, sort_key),
			KEY idx_tkg_chk_task_fk (task_id),
			KEY idx_tkg_chk_ws_fk (workspace_id),
			CONSTRAINT fk_tkg_chk_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_chk_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_chk_task FOREIGN KEY (task_id) REFERENCES tkg_tasks (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,
	}

	sqlite := []string{
		`CREATE TABLE IF NOT EXISTS tkg_lists (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			owner_user_id VARCHAR(32) NOT NULL,
			name VARCHAR(128) NOT NULL,
			kind VARCHAR(32) NOT NULL CHECK (kind IN ('inbox', 'triage', 'personal', 'team')),
			visibility VARCHAR(16) NOT NULL CHECK (visibility IN ('private', 'team')),
			color_hex VARCHAR(16) NOT NULL DEFAULT '#4f46e5',
			icon_name VARCHAR(32) NOT NULL DEFAULT 'list-todo',
			sort_key VARCHAR(64) NOT NULL DEFAULT 'V',
			is_system_anchor TINYINT NOT NULL DEFAULT 0 CHECK (is_system_anchor IN (0, 1)),
			is_archived TINYINT NOT NULL DEFAULT 0 CHECK (is_archived IN (0, 1)),
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			CONSTRAINT fk_tkg_lists_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_lists_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_lists_owner FOREIGN KEY (owner_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_lists_ws_vis ON tkg_lists (tenant_id, workspace_id, visibility, sort_key)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_lists_ws_fk ON tkg_lists (workspace_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_lists_owner_fk ON tkg_lists (owner_user_id)`,

		`CREATE TABLE IF NOT EXISTS tkg_templates (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NULL DEFAULT NULL,
			created_by_user_id VARCHAR(32) NULL DEFAULT NULL,
			slug VARCHAR(64) NOT NULL,
			title VARCHAR(160) NOT NULL,
			category VARCHAR(64) NOT NULL,
			role_tag VARCHAR(64) NOT NULL,
			summary VARCHAR(512) NOT NULL,
			target_scope VARCHAR(16) NOT NULL DEFAULT 'team' CHECK (target_scope IN ('private', 'team')),
			is_builtin TINYINT NOT NULL DEFAULT 0 CHECK (is_builtin IN (0, 1)),
			payload_json TEXT NOT NULL,
			usage_count INT NOT NULL DEFAULT 0,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			UNIQUE (tenant_id, slug),
			CONSTRAINT fk_tkg_templates_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_templates_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_templates_ws_fk ON tkg_templates (workspace_id)`,

		`CREATE TABLE IF NOT EXISTS tkg_tasks (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			list_id VARCHAR(32) NOT NULL,
			owner_user_id VARCHAR(32) NOT NULL,
			assignee_user_id VARCHAR(32) NULL DEFAULT NULL,
			source_template_id VARCHAR(32) NULL DEFAULT NULL,
			visibility VARCHAR(16) NOT NULL CHECK (visibility IN ('private', 'team')),
			title VARCHAR(255) NOT NULL,
			notes_md TEXT NOT NULL,
			status VARCHAR(32) NOT NULL DEFAULT 'todo' CHECK (status IN ('triage', 'todo', 'doing', 'blocked', 'done', 'cancelled')),
			priority VARCHAR(16) NOT NULL DEFAULT 'p2' CHECK (priority IN ('p0', 'p1', 'p2', 'p3')),
			progress_pct SMALLINT NOT NULL DEFAULT 0 CHECK (progress_pct >= 0 AND progress_pct <= 100),
			drive_progress_by_checklist TINYINT NOT NULL DEFAULT 1 CHECK (drive_progress_by_checklist IN (0, 1)),
			estimate_min INT NOT NULL DEFAULT 30 CHECK (estimate_min >= 0 AND estimate_min <= 14400),
			min_chunk_min SMALLINT NOT NULL DEFAULT 30 CHECK (min_chunk_min >= 15 AND min_chunk_min <= 480),
			actual_focus_min INT NOT NULL DEFAULT 0,
			plan_day_ymd INT NOT NULL DEFAULT 0,
			due_at_ms BIGINT NULL DEFAULT NULL,
			due_tick SMALLINT NOT NULL DEFAULT -1,
			completed_at_ms BIGINT NULL DEFAULT NULL,
			blocked_reason VARCHAR(255) NOT NULL DEFAULT '',
			tags_json TEXT NOT NULL,
			sort_key VARCHAR(64) NOT NULL DEFAULT 'V',
			hlc_ts BIGINT NOT NULL,
			hlc_map_json TEXT NOT NULL,
			mutation_origin VARCHAR(32) NOT NULL DEFAULT 'local_user' CHECK (mutation_origin IN ('local_user', 'local_ai_confirmed', 'remote_phasegrid', 'system_recurrence')),
			remote_readonly_state VARCHAR(32) NOT NULL DEFAULT 'none' CHECK (remote_readonly_state IN ('none', 'remote_summary_readonly', 'remote_project_readonly', 'remote_deleted')),
			row_rev BIGINT NOT NULL DEFAULT 1,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			CONSTRAINT fk_tkg_tasks_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_tasks_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_tasks_list FOREIGN KEY (list_id) REFERENCES tkg_lists (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_tasks_owner FOREIGN KEY (owner_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_tasks_assignee FOREIGN KEY (assignee_user_id) REFERENCES tkg_users (id) ON DELETE SET NULL,
			CONSTRAINT fk_tkg_tasks_tpl FOREIGN KEY (source_template_id) REFERENCES tkg_templates (id) ON DELETE SET NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_tasks_ws_vis_status ON tkg_tasks (tenant_id, workspace_id, visibility, status, sort_key)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_tasks_list_sort ON tkg_tasks (tenant_id, list_id, sort_key)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_tasks_list_fk ON tkg_tasks (list_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_tasks_ws_fk ON tkg_tasks (workspace_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_tasks_owner_fk ON tkg_tasks (owner_user_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_tasks_assignee_fk ON tkg_tasks (assignee_user_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_tasks_tpl_fk ON tkg_tasks (source_template_id)`,

		`CREATE TABLE IF NOT EXISTS tkg_checklists (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			task_id VARCHAR(32) NOT NULL,
			owner_user_id VARCHAR(32) NOT NULL,
			visibility VARCHAR(16) NOT NULL CHECK (visibility IN ('private', 'team')),
			title VARCHAR(255) NOT NULL,
			is_checked TINYINT NOT NULL DEFAULT 0 CHECK (is_checked IN (0, 1)),
			estimate_min SMALLINT NOT NULL DEFAULT 15,
			sort_key VARCHAR(64) NOT NULL DEFAULT 'V',
			hlc_ts BIGINT NOT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			CONSTRAINT fk_tkg_chk_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_chk_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_chk_task FOREIGN KEY (task_id) REFERENCES tkg_tasks (id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_chk_task_sort ON tkg_checklists (tenant_id, task_id, sort_key)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_chk_task_fk ON tkg_checklists (task_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_chk_ws_fk ON tkg_checklists (workspace_id)`,
	}
	return MigrationStep{Version: "0002_task_domain", SQLiteSQL: sqlite, MySQLSQL: mysql}
}

func migrationV03FocusAndSched() MigrationStep {
	mysql := []string{
		`CREATE TABLE IF NOT EXISTS tkg_calendars (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NULL DEFAULT NULL,
			name VARCHAR(128) NOT NULL,
			timezone VARCHAR(64) NOT NULL DEFAULT 'Asia/Shanghai',
			workweek_mask SMALLINT NOT NULL DEFAULT 62,
			use_cn_statutory TINYINT NOT NULL DEFAULT 1 CHECK (use_cn_statutory IN (0, 1)),
			override_days_json LONGTEXT NOT NULL,
			is_default TINYINT NOT NULL DEFAULT 0 CHECK (is_default IN (0, 1)),
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			KEY idx_tkg_cal_tenant_ws (tenant_id, workspace_id),
			KEY idx_tkg_cal_ws_fk (workspace_id),
			CONSTRAINT fk_tkg_cal_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_cal_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,

		`CREATE TABLE IF NOT EXISTS tkg_recurrences (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			template_task_id VARCHAR(32) NOT NULL,
			last_trigger_task_id VARCHAR(32) NULL DEFAULT NULL,
			calendar_id VARCHAR(32) NULL DEFAULT NULL,
			rrule_expr VARCHAR(255) NOT NULL,
			workday_policy VARCHAR(32) NOT NULL DEFAULT 'all_days' CHECK (workday_policy IN ('all_days', 'workday_only', 'next_workday', 'prev_workday')),
			trigger_mode VARCHAR(32) NOT NULL DEFAULT 'fixed_schedule' CHECK (trigger_mode IN ('fixed_schedule', 'on_complete')),
			anchor_ymd INT NOT NULL,
			next_due_ymd INT NOT NULL DEFAULT 0,
			due_tick SMALLINT NOT NULL DEFAULT -1,
			emitted_count INT NOT NULL DEFAULT 0,
			max_count INT NOT NULL DEFAULT 0 CHECK (max_count >= 0 AND max_count <= 500),
			until_ymd INT NOT NULL DEFAULT 0,
			exdates_json LONGTEXT NOT NULL,
			rec_status VARCHAR(32) NOT NULL DEFAULT 'active' CHECK (rec_status IN ('active', 'paused', 'completed')),
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			UNIQUE KEY uk_tkg_rec_tpl_task (template_task_id),
			KEY idx_tkg_rec_scan (rec_status, trigger_mode, next_due_ymd),
			KEY idx_tkg_rec_ws_fk (workspace_id),
			KEY idx_tkg_rec_cal_fk (calendar_id),
			CONSTRAINT fk_tkg_rec_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_rec_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_rec_task FOREIGN KEY (template_task_id) REFERENCES tkg_tasks (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_rec_cal FOREIGN KEY (calendar_id) REFERENCES tkg_calendars (id) ON DELETE SET NULL
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,

		// NOTE: No CHECK constraint on task_id to strictly prevent MySQL 8.0 ERROR 3823 with ON DELETE CASCADE!
		`CREATE TABLE IF NOT EXISTS tkg_timeblocks (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			owner_user_id VARCHAR(32) NOT NULL,
			task_id VARCHAR(32) NULL DEFAULT NULL,
			block_kind VARCHAR(32) NOT NULL DEFAULT 'task_exec' CHECK (block_kind IN ('task_exec', 'fixed_event', 'focus_buffer')),
			visibility VARCHAR(16) NOT NULL DEFAULT 'private' CHECK (visibility IN ('private', 'team')),
			title VARCHAR(255) NOT NULL,
			day_ymd INT NOT NULL,
			start_tick SMALLINT NOT NULL CHECK (start_tick >= 0 AND start_tick < 96),
			end_tick SMALLINT NOT NULL CHECK (end_tick <= 96),
			color_hex VARCHAR(16) NOT NULL DEFAULT '#4f46e5',
			is_locked TINYINT NOT NULL DEFAULT 0 CHECK (is_locked IN (0, 1)),
			external_uid VARCHAR(191) NOT NULL DEFAULT '',
			hlc_ts BIGINT NOT NULL,
			mutation_origin VARCHAR(32) NOT NULL DEFAULT 'local_user' CHECK (mutation_origin IN ('local_user', 'local_ai_confirmed', 'remote_phasegrid', 'system_recurrence')),
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			CONSTRAINT chk_tkg_tbk_tick_order CHECK (end_tick > start_tick),
			KEY idx_tkg_tbk_user_day (tenant_id, workspace_id, owner_user_id, day_ymd, start_tick),
			KEY idx_tkg_tbk_ws_day_vis (tenant_id, workspace_id, day_ymd, visibility),
			KEY idx_tkg_tbk_task_fk (task_id),
			KEY idx_tkg_tbk_ws_fk (workspace_id),
			KEY idx_tkg_tbk_owner_fk (owner_user_id),
			CONSTRAINT fk_tkg_tbk_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_tbk_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_tbk_owner FOREIGN KEY (owner_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_tbk_task FOREIGN KEY (task_id) REFERENCES tkg_tasks (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,

		`CREATE TABLE IF NOT EXISTS tkg_focus_logs (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			owner_user_id VARCHAR(32) NOT NULL,
			task_id VARCHAR(32) NULL DEFAULT NULL,
			timeblock_id VARCHAR(32) NULL DEFAULT NULL,
			visibility VARCHAR(16) NOT NULL DEFAULT 'private' CHECK (visibility IN ('private', 'team')),
			mode VARCHAR(32) NOT NULL DEFAULT 'pomodoro' CHECK (mode IN ('pomodoro', 'stopwatch')),
			focus_status VARCHAR(32) NOT NULL DEFAULT 'running' CHECK (focus_status IN ('running', 'completed', 'aborted')),
			planned_min SMALLINT NOT NULL DEFAULT 25,
			actual_min SMALLINT NOT NULL DEFAULT 0,
			work_day_ymd INT NOT NULL,
			started_at_ms BIGINT NOT NULL,
			ended_at_ms BIGINT NULL DEFAULT NULL,
			note_text VARCHAR(512) NOT NULL DEFAULT '',
			synced_timesheet_at_ms BIGINT NULL DEFAULT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			KEY idx_tkg_fcs_user_day (tenant_id, workspace_id, owner_user_id, work_day_ymd),
			KEY idx_tkg_fcs_running (tenant_id, owner_user_id, focus_status),
			KEY idx_tkg_fcs_task_fk (task_id),
			KEY idx_tkg_fcs_tbk_fk (timeblock_id),
			KEY idx_tkg_fcs_ws_fk (workspace_id),
			CONSTRAINT fk_tkg_fcs_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_fcs_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_fcs_owner FOREIGN KEY (owner_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_fcs_task FOREIGN KEY (task_id) REFERENCES tkg_tasks (id) ON DELETE SET NULL,
			CONSTRAINT fk_tkg_fcs_tbk FOREIGN KEY (timeblock_id) REFERENCES tkg_timeblocks (id) ON DELETE SET NULL
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,
	}

	sqlite := []string{
		`CREATE TABLE IF NOT EXISTS tkg_calendars (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NULL DEFAULT NULL,
			name VARCHAR(128) NOT NULL,
			timezone VARCHAR(64) NOT NULL DEFAULT 'Asia/Shanghai',
			workweek_mask SMALLINT NOT NULL DEFAULT 62,
			use_cn_statutory TINYINT NOT NULL DEFAULT 1 CHECK (use_cn_statutory IN (0, 1)),
			override_days_json TEXT NOT NULL,
			is_default TINYINT NOT NULL DEFAULT 0 CHECK (is_default IN (0, 1)),
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			CONSTRAINT fk_tkg_cal_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_cal_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_cal_ws_fk ON tkg_calendars (workspace_id)`,

		`CREATE TABLE IF NOT EXISTS tkg_recurrences (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			template_task_id VARCHAR(32) NOT NULL UNIQUE,
			last_trigger_task_id VARCHAR(32) NULL DEFAULT NULL,
			calendar_id VARCHAR(32) NULL DEFAULT NULL,
			rrule_expr VARCHAR(255) NOT NULL,
			workday_policy VARCHAR(32) NOT NULL DEFAULT 'all_days' CHECK (workday_policy IN ('all_days', 'workday_only', 'next_workday', 'prev_workday')),
			trigger_mode VARCHAR(32) NOT NULL DEFAULT 'fixed_schedule' CHECK (trigger_mode IN ('fixed_schedule', 'on_complete')),
			anchor_ymd INT NOT NULL,
			next_due_ymd INT NOT NULL DEFAULT 0,
			due_tick SMALLINT NOT NULL DEFAULT -1,
			emitted_count INT NOT NULL DEFAULT 0,
			max_count INT NOT NULL DEFAULT 0 CHECK (max_count >= 0 AND max_count <= 500),
			until_ymd INT NOT NULL DEFAULT 0,
			exdates_json TEXT NOT NULL,
			rec_status VARCHAR(32) NOT NULL DEFAULT 'active' CHECK (rec_status IN ('active', 'paused', 'completed')),
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			CONSTRAINT fk_tkg_rec_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_rec_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_rec_task FOREIGN KEY (template_task_id) REFERENCES tkg_tasks (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_rec_cal FOREIGN KEY (calendar_id) REFERENCES tkg_calendars (id) ON DELETE SET NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_rec_scan ON tkg_recurrences (rec_status, trigger_mode, next_due_ymd)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_rec_ws_fk ON tkg_recurrences (workspace_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_rec_task_fk ON tkg_recurrences (template_task_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_rec_cal_fk ON tkg_recurrences (calendar_id)`,

		`CREATE TABLE IF NOT EXISTS tkg_timeblocks (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			owner_user_id VARCHAR(32) NOT NULL,
			task_id VARCHAR(32) NULL DEFAULT NULL,
			block_kind VARCHAR(32) NOT NULL DEFAULT 'task_exec' CHECK (block_kind IN ('task_exec', 'fixed_event', 'focus_buffer')),
			visibility VARCHAR(16) NOT NULL DEFAULT 'private' CHECK (visibility IN ('private', 'team')),
			title VARCHAR(255) NOT NULL,
			day_ymd INT NOT NULL,
			start_tick SMALLINT NOT NULL CHECK (start_tick >= 0 AND start_tick < 96),
			end_tick SMALLINT NOT NULL CHECK (end_tick > start_tick AND end_tick <= 96),
			color_hex VARCHAR(16) NOT NULL DEFAULT '#4f46e5',
			is_locked TINYINT NOT NULL DEFAULT 0 CHECK (is_locked IN (0, 1)),
			external_uid VARCHAR(191) NOT NULL DEFAULT '',
			hlc_ts BIGINT NOT NULL,
			mutation_origin VARCHAR(32) NOT NULL DEFAULT 'local_user' CHECK (mutation_origin IN ('local_user', 'local_ai_confirmed', 'remote_phasegrid', 'system_recurrence')),
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			CONSTRAINT fk_tkg_tbk_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_tbk_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_tbk_owner FOREIGN KEY (owner_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_tbk_task FOREIGN KEY (task_id) REFERENCES tkg_tasks (id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_tbk_user_day ON tkg_timeblocks (tenant_id, workspace_id, owner_user_id, day_ymd, start_tick)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_tbk_ws_day_vis ON tkg_timeblocks (tenant_id, workspace_id, day_ymd, visibility)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_tbk_task_fk ON tkg_timeblocks (task_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_tbk_ws_fk ON tkg_timeblocks (workspace_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_tbk_owner_fk ON tkg_timeblocks (owner_user_id)`,

		`CREATE TABLE IF NOT EXISTS tkg_focus_logs (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			owner_user_id VARCHAR(32) NOT NULL,
			task_id VARCHAR(32) NULL DEFAULT NULL,
			timeblock_id VARCHAR(32) NULL DEFAULT NULL,
			visibility VARCHAR(16) NOT NULL DEFAULT 'private' CHECK (visibility IN ('private', 'team')),
			mode VARCHAR(32) NOT NULL DEFAULT 'pomodoro' CHECK (mode IN ('pomodoro', 'stopwatch')),
			focus_status VARCHAR(32) NOT NULL DEFAULT 'running' CHECK (focus_status IN ('running', 'completed', 'aborted')),
			planned_min SMALLINT NOT NULL DEFAULT 25,
			actual_min SMALLINT NOT NULL DEFAULT 0,
			work_day_ymd INT NOT NULL,
			started_at_ms BIGINT NOT NULL,
			ended_at_ms BIGINT NULL DEFAULT NULL,
			note_text VARCHAR(512) NOT NULL DEFAULT '',
			synced_timesheet_at_ms BIGINT NULL DEFAULT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			CONSTRAINT fk_tkg_fcs_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_fcs_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_fcs_owner FOREIGN KEY (owner_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_fcs_task FOREIGN KEY (task_id) REFERENCES tkg_tasks (id) ON DELETE SET NULL,
			CONSTRAINT fk_tkg_fcs_tbk FOREIGN KEY (timeblock_id) REFERENCES tkg_timeblocks (id) ON DELETE SET NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_fcs_user_day ON tkg_focus_logs (tenant_id, workspace_id, owner_user_id, work_day_ymd)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_fcs_running ON tkg_focus_logs (tenant_id, owner_user_id, focus_status)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_fcs_task_fk ON tkg_focus_logs (task_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_fcs_tbk_fk ON tkg_focus_logs (timeblock_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_fcs_ws_fk ON tkg_focus_logs (workspace_id)`,
	}
	return MigrationStep{Version: "0003_focus_sched", SQLiteSQL: sqlite, MySQLSQL: mysql}
}

func migrationV04CollabAndCodec() MigrationStep {
	mysql := []string{
		`CREATE TABLE IF NOT EXISTS tkg_ical_feeds (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			owner_user_id VARCHAR(32) NOT NULL,
			name VARCHAR(128) NOT NULL,
			token_prefix VARCHAR(24) NOT NULL,
			token_hash VARCHAR(64) NOT NULL,
			include_private TINYINT NOT NULL DEFAULT 1 CHECK (include_private IN (0, 1)),
			private_mask_mode VARCHAR(32) NOT NULL DEFAULT 'busy_placeholder' CHECK (private_mask_mode IN ('busy_placeholder', 'full_title', 'exclude')),
			feed_status VARCHAR(32) NOT NULL DEFAULT 'active' CHECK (feed_status IN ('active', 'revoked')),
			last_pulled_at_ms BIGINT NULL DEFAULT NULL,
			revoked_at_ms BIGINT NULL DEFAULT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			UNIQUE KEY uk_tkg_ical_hash (token_hash),
			KEY idx_tkg_ical_ws_owner (tenant_id, workspace_id, owner_user_id, feed_status),
			KEY idx_tkg_ical_ws_fk (workspace_id),
			KEY idx_tkg_ical_owner_fk (owner_user_id),
			CONSTRAINT fk_tkg_ical_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_ical_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_ical_owner FOREIGN KEY (owner_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,
	}

	sqlite := []string{
		`CREATE TABLE IF NOT EXISTS tkg_ical_feeds (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			owner_user_id VARCHAR(32) NOT NULL,
			name VARCHAR(128) NOT NULL,
			token_prefix VARCHAR(24) NOT NULL,
			token_hash VARCHAR(64) NOT NULL UNIQUE,
			include_private TINYINT NOT NULL DEFAULT 1 CHECK (include_private IN (0, 1)),
			private_mask_mode VARCHAR(32) NOT NULL DEFAULT 'busy_placeholder' CHECK (private_mask_mode IN ('busy_placeholder', 'full_title', 'exclude')),
			feed_status VARCHAR(32) NOT NULL DEFAULT 'active' CHECK (feed_status IN ('active', 'revoked')),
			last_pulled_at_ms BIGINT NULL DEFAULT NULL,
			revoked_at_ms BIGINT NULL DEFAULT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			CONSTRAINT fk_tkg_ical_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_ical_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_ical_owner FOREIGN KEY (owner_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_ical_ws_owner ON tkg_ical_feeds (tenant_id, workspace_id, owner_user_id, feed_status)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_ical_ws_fk ON tkg_ical_feeds (workspace_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_ical_owner_fk ON tkg_ical_feeds (owner_user_id)`,
	}
	return MigrationStep{Version: "0004_collab_codec", SQLiteSQL: sqlite, MySQLSQL: mysql}
}

func migrationV05PhaseGridBridge() MigrationStep {
	mysql := []string{
		`CREATE TABLE IF NOT EXISTS tkg_phasegrid_connections (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			owner_user_id VARCHAR(32) NOT NULL,
			scope_visibility VARCHAR(16) NOT NULL DEFAULT 'team' CHECK (scope_visibility IN ('private', 'team')),
			name VARCHAR(128) NOT NULL,
			base_url VARCHAR(255) NOT NULL,
			remote_workspace_id VARCHAR(64) NOT NULL,
			remote_workspace_name VARCHAR(128) NOT NULL DEFAULT '',
			api_key_prefix VARCHAR(24) NOT NULL,
			api_key_enc VARCHAR(512) NOT NULL,
			webhook_secret_enc VARCHAR(512) NOT NULL,
			sync_mode VARCHAR(32) NOT NULL DEFAULT 'polling_active' CHECK (sync_mode IN ('polling_active', 'webhook_active', 'disabled')),
			project_cursors_json LONGTEXT NOT NULL,
			conn_status VARCHAR(32) NOT NULL DEFAULT 'active' CHECK (conn_status IN ('active', 'auth_error', 'disabled')),
			last_sync_at_ms BIGINT NULL DEFAULT NULL,
			last_error_msg VARCHAR(255) NOT NULL DEFAULT '',
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			KEY idx_tkg_pgc_ws (tenant_id, workspace_id, conn_status),
			KEY idx_tkg_pgc_ws_fk (workspace_id),
			KEY idx_tkg_pgc_owner_fk (owner_user_id),
			CONSTRAINT fk_tkg_pgc_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_pgc_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_pgc_owner FOREIGN KEY (owner_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,

		`CREATE TABLE IF NOT EXISTS tkg_phasegrid_task_links (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			connection_id VARCHAR(32) NOT NULL,
			local_task_id VARCHAR(32) NOT NULL,
			remote_project_id VARCHAR(64) NOT NULL,
			remote_project_code VARCHAR(32) NOT NULL DEFAULT '',
			remote_project_name VARCHAR(128) NOT NULL DEFAULT '',
			remote_task_id VARCHAR(64) NOT NULL,
			remote_wbs_breadcrumb VARCHAR(255) NOT NULL DEFAULT '',
			remote_status VARCHAR(32) NOT NULL DEFAULT 'todo',
			remote_progress_pct SMALLINT NOT NULL DEFAULT 0,
			remote_is_critical TINYINT NOT NULL DEFAULT 0 CHECK (remote_is_critical IN (0, 1)),
			remote_is_summary TINYINT NOT NULL DEFAULT 0 CHECK (remote_is_summary IN (0, 1)),
			remote_start_slot INT NOT NULL DEFAULT 0,
			remote_end_slot INT NOT NULL DEFAULT 0,
			last_remote_rev BIGINT NOT NULL DEFAULT 0,
			last_pushed_remote_rev BIGINT NOT NULL DEFAULT 0,
			last_synced_digest VARCHAR(64) NOT NULL DEFAULT '',
			outbound_dirty TINYINT NOT NULL DEFAULT 0 CHECK (outbound_dirty IN (0, 1)),
			sync_state VARCHAR(32) NOT NULL DEFAULT 'active' CHECK (sync_state IN ('active', 'remote_summary_readonly', 'remote_project_readonly', 'remote_deleted', 'conflict_pending', 'auth_error')),
			base_state_json LONGTEXT NOT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			UNIQUE KEY uk_tkg_pgl_local (local_task_id),
			UNIQUE KEY uk_tkg_pgl_conn_rem (connection_id, remote_project_id, remote_task_id),
			KEY idx_tkg_pgl_dirty (outbound_dirty, sync_state),
			KEY idx_tkg_pgl_conn_fk (connection_id),
			KEY idx_tkg_pgl_ws_fk (workspace_id),
			CONSTRAINT fk_tkg_pgl_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_pgl_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_pgl_conn FOREIGN KEY (connection_id) REFERENCES tkg_phasegrid_connections (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_pgl_task FOREIGN KEY (local_task_id) REFERENCES tkg_tasks (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,

		`CREATE TABLE IF NOT EXISTS tkg_sync_conflicts (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			link_id VARCHAR(32) NOT NULL,
			local_task_id VARCHAR(32) NOT NULL,
			conflict_fields_json LONGTEXT NOT NULL,
			local_patch_json LONGTEXT NOT NULL,
			remote_state_json LONGTEXT NOT NULL,
			resolution_status VARCHAR(32) NOT NULL DEFAULT 'pending' CHECK (resolution_status IN ('pending', 'accept_remote', 'force_local')),
			resolved_by_user_id VARCHAR(32) NULL DEFAULT NULL,
			resolved_at_ms BIGINT NULL DEFAULT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			KEY idx_tkg_scf_ws_status (tenant_id, workspace_id, resolution_status),
			KEY idx_tkg_scf_link_fk (link_id),
			KEY idx_tkg_scf_task_fk (local_task_id),
			CONSTRAINT fk_tkg_scf_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_scf_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_scf_link FOREIGN KEY (link_id) REFERENCES tkg_phasegrid_task_links (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_scf_task FOREIGN KEY (local_task_id) REFERENCES tkg_tasks (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_scf_resolver FOREIGN KEY (resolved_by_user_id) REFERENCES tkg_users (id) ON DELETE SET NULL
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,

		`CREATE TABLE IF NOT EXISTS tkg_webhooks (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			creator_user_id VARCHAR(32) NOT NULL,
			name VARCHAR(128) NOT NULL,
			target_url VARCHAR(512) NOT NULL,
			secret_enc VARCHAR(512) NOT NULL,
			events_json LONGTEXT NOT NULL,
			is_enabled TINYINT NOT NULL DEFAULT 1 CHECK (is_enabled IN (0, 1)),
			failure_count INT NOT NULL DEFAULT 0,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			KEY idx_tkg_wbh_ws (tenant_id, workspace_id, is_enabled),
			KEY idx_tkg_wbh_ws_fk (workspace_id),
			CONSTRAINT fk_tkg_wbh_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_wbh_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_wbh_creator FOREIGN KEY (creator_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,

		`CREATE TABLE IF NOT EXISTS tkg_webhook_deliveries (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			webhook_id VARCHAR(32) NOT NULL,
			event_type VARCHAR(64) NOT NULL,
			payload_json LONGTEXT NOT NULL,
			delivery_status VARCHAR(32) NOT NULL DEFAULT 'pending' CHECK (delivery_status IN ('pending', 'delivered', 'failed')),
			http_status INT NOT NULL DEFAULT 0,
			attempt_count SMALLINT NOT NULL DEFAULT 0,
			next_retry_at_ms BIGINT NULL DEFAULT NULL,
			last_error VARCHAR(255) NOT NULL DEFAULT '',
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			KEY idx_tkg_whd_retry (delivery_status, next_retry_at_ms),
			KEY idx_tkg_whd_wbh_fk (webhook_id),
			CONSTRAINT fk_tkg_whd_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_whd_wbh FOREIGN KEY (webhook_id) REFERENCES tkg_webhooks (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,
	}

	sqlite := []string{
		`CREATE TABLE IF NOT EXISTS tkg_phasegrid_connections (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			owner_user_id VARCHAR(32) NOT NULL,
			scope_visibility VARCHAR(16) NOT NULL DEFAULT 'team' CHECK (scope_visibility IN ('private', 'team')),
			name VARCHAR(128) NOT NULL,
			base_url VARCHAR(255) NOT NULL,
			remote_workspace_id VARCHAR(64) NOT NULL,
			remote_workspace_name VARCHAR(128) NOT NULL DEFAULT '',
			api_key_prefix VARCHAR(24) NOT NULL,
			api_key_enc VARCHAR(512) NOT NULL,
			webhook_secret_enc VARCHAR(512) NOT NULL,
			sync_mode VARCHAR(32) NOT NULL DEFAULT 'polling_active' CHECK (sync_mode IN ('polling_active', 'webhook_active', 'disabled')),
			project_cursors_json TEXT NOT NULL,
			conn_status VARCHAR(32) NOT NULL DEFAULT 'active' CHECK (conn_status IN ('active', 'auth_error', 'disabled')),
			last_sync_at_ms BIGINT NULL DEFAULT NULL,
			last_error_msg VARCHAR(255) NOT NULL DEFAULT '',
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			CONSTRAINT fk_tkg_pgc_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_pgc_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_pgc_owner FOREIGN KEY (owner_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_pgc_ws_fk ON tkg_phasegrid_connections (workspace_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_pgc_owner_fk ON tkg_phasegrid_connections (owner_user_id)`,

		`CREATE TABLE IF NOT EXISTS tkg_phasegrid_task_links (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			connection_id VARCHAR(32) NOT NULL,
			local_task_id VARCHAR(32) NOT NULL UNIQUE,
			remote_project_id VARCHAR(64) NOT NULL,
			remote_project_code VARCHAR(32) NOT NULL DEFAULT '',
			remote_project_name VARCHAR(128) NOT NULL DEFAULT '',
			remote_task_id VARCHAR(64) NOT NULL,
			remote_wbs_breadcrumb VARCHAR(255) NOT NULL DEFAULT '',
			remote_status VARCHAR(32) NOT NULL DEFAULT 'todo',
			remote_progress_pct SMALLINT NOT NULL DEFAULT 0,
			remote_is_critical TINYINT NOT NULL DEFAULT 0 CHECK (remote_is_critical IN (0, 1)),
			remote_is_summary TINYINT NOT NULL DEFAULT 0 CHECK (remote_is_summary IN (0, 1)),
			remote_start_slot INT NOT NULL DEFAULT 0,
			remote_end_slot INT NOT NULL DEFAULT 0,
			last_remote_rev BIGINT NOT NULL DEFAULT 0,
			last_pushed_remote_rev BIGINT NOT NULL DEFAULT 0,
			last_synced_digest VARCHAR(64) NOT NULL DEFAULT '',
			outbound_dirty TINYINT NOT NULL DEFAULT 0 CHECK (outbound_dirty IN (0, 1)),
			sync_state VARCHAR(32) NOT NULL DEFAULT 'active' CHECK (sync_state IN ('active', 'remote_summary_readonly', 'remote_project_readonly', 'remote_deleted', 'conflict_pending', 'auth_error')),
			base_state_json TEXT NOT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			UNIQUE (connection_id, remote_project_id, remote_task_id),
			CONSTRAINT fk_tkg_pgl_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_pgl_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_pgl_conn FOREIGN KEY (connection_id) REFERENCES tkg_phasegrid_connections (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_pgl_task FOREIGN KEY (local_task_id) REFERENCES tkg_tasks (id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_pgl_conn_fk ON tkg_phasegrid_task_links (connection_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_pgl_task_fk ON tkg_phasegrid_task_links (local_task_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_pgl_dirty ON tkg_phasegrid_task_links (outbound_dirty, sync_state)`,

		`CREATE TABLE IF NOT EXISTS tkg_sync_conflicts (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			link_id VARCHAR(32) NOT NULL,
			local_task_id VARCHAR(32) NOT NULL,
			conflict_fields_json TEXT NOT NULL,
			local_patch_json TEXT NOT NULL,
			remote_state_json TEXT NOT NULL,
			resolution_status VARCHAR(32) NOT NULL DEFAULT 'pending' CHECK (resolution_status IN ('pending', 'accept_remote', 'force_local')),
			resolved_by_user_id VARCHAR(32) NULL DEFAULT NULL,
			resolved_at_ms BIGINT NULL DEFAULT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			CONSTRAINT fk_tkg_scf_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_scf_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_scf_link FOREIGN KEY (link_id) REFERENCES tkg_phasegrid_task_links (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_scf_task FOREIGN KEY (local_task_id) REFERENCES tkg_tasks (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_scf_resolver FOREIGN KEY (resolved_by_user_id) REFERENCES tkg_users (id) ON DELETE SET NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_scf_link_fk ON tkg_sync_conflicts (link_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_scf_task_fk ON tkg_sync_conflicts (local_task_id)`,

		`CREATE TABLE IF NOT EXISTS tkg_webhooks (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			creator_user_id VARCHAR(32) NOT NULL,
			name VARCHAR(128) NOT NULL,
			target_url VARCHAR(512) NOT NULL,
			secret_enc VARCHAR(512) NOT NULL,
			events_json TEXT NOT NULL,
			is_enabled TINYINT NOT NULL DEFAULT 1 CHECK (is_enabled IN (0, 1)),
			failure_count INT NOT NULL DEFAULT 0,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			CONSTRAINT fk_tkg_wbh_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_wbh_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_wbh_creator FOREIGN KEY (creator_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_wbh_ws_fk ON tkg_webhooks (workspace_id)`,

		`CREATE TABLE IF NOT EXISTS tkg_webhook_deliveries (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			webhook_id VARCHAR(32) NOT NULL,
			event_type VARCHAR(64) NOT NULL,
			payload_json TEXT NOT NULL,
			delivery_status VARCHAR(32) NOT NULL DEFAULT 'pending' CHECK (delivery_status IN ('pending', 'delivered', 'failed')),
			http_status INT NOT NULL DEFAULT 0,
			attempt_count SMALLINT NOT NULL DEFAULT 0,
			next_retry_at_ms BIGINT NULL DEFAULT NULL,
			last_error VARCHAR(255) NOT NULL DEFAULT '',
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			CONSTRAINT fk_tkg_whd_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_whd_wbh FOREIGN KEY (webhook_id) REFERENCES tkg_webhooks (id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_whd_wbh_fk ON tkg_webhook_deliveries (webhook_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_whd_retry ON tkg_webhook_deliveries (delivery_status, next_retry_at_ms)`,
	}
	return MigrationStep{Version: "0005_phasegrid_bridge", SQLiteSQL: sqlite, MySQLSQL: mysql}
}

func migrationV06AICopilot() MigrationStep {
	mysql := []string{
		`CREATE TABLE IF NOT EXISTS tkg_ai_proposals (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			creator_user_id VARCHAR(32) NOT NULL,
			kind VARCHAR(32) NOT NULL CHECK (kind IN ('chaos_extract', 'auto_timebox', 'micro_breakdown', 'eod_reconcile', 'mcp_batch_mutation')),
			visibility_scope VARCHAR(16) NOT NULL DEFAULT 'private' CHECK (visibility_scope IN ('private', 'team')),
			source_principal VARCHAR(32) NOT NULL DEFAULT 'user_session',
			status VARCHAR(32) NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'applied', 'rejected', 'expired')),
			summary_title VARCHAR(255) NOT NULL,
			model_used VARCHAR(64) NOT NULL DEFAULT '',
			consumed_points BIGINT NOT NULL DEFAULT 0,
			proposal_payload_json LONGTEXT NOT NULL,
			applied_result_json LONGTEXT NOT NULL,
			expires_at_ms BIGINT NOT NULL,
			decided_at_ms BIGINT NULL DEFAULT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			KEY idx_tkg_prp_ws_creator (tenant_id, workspace_id, creator_user_id, status),
			KEY idx_tkg_prp_ws_fk (workspace_id),
			KEY idx_tkg_prp_creator_fk (creator_user_id),
			CONSTRAINT fk_tkg_prp_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_prp_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_prp_creator FOREIGN KEY (creator_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,

		`CREATE TABLE IF NOT EXISTS tkg_ai_settings (
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			provider_name VARCHAR(64) NOT NULL DEFAULT 'openai_compatible',
			base_url VARCHAR(255) NOT NULL DEFAULT '',
			model_name VARCHAR(64) NOT NULL DEFAULT '',
			api_key_enc VARCHAR(512) NOT NULL DEFAULT '',
			key_last4 VARCHAR(16) NOT NULL DEFAULT '',
			is_enabled TINYINT NOT NULL DEFAULT 0 CHECK (is_enabled IN (0, 1)),
			updated_by_user_id VARCHAR(32) NULL DEFAULT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			PRIMARY KEY (tenant_id, workspace_id),
			KEY idx_tkg_ais_ws_fk (workspace_id),
			CONSTRAINT fk_tkg_ais_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_ais_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,
	}

	sqlite := []string{
		`CREATE TABLE IF NOT EXISTS tkg_ai_proposals (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			creator_user_id VARCHAR(32) NOT NULL,
			kind VARCHAR(32) NOT NULL CHECK (kind IN ('chaos_extract', 'auto_timebox', 'micro_breakdown', 'eod_reconcile', 'mcp_batch_mutation')),
			visibility_scope VARCHAR(16) NOT NULL DEFAULT 'private' CHECK (visibility_scope IN ('private', 'team')),
			source_principal VARCHAR(32) NOT NULL DEFAULT 'user_session',
			status VARCHAR(32) NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'applied', 'rejected', 'expired')),
			summary_title VARCHAR(255) NOT NULL,
			model_used VARCHAR(64) NOT NULL DEFAULT '',
			consumed_points BIGINT NOT NULL DEFAULT 0,
			proposal_payload_json TEXT NOT NULL,
			applied_result_json TEXT NOT NULL,
			expires_at_ms BIGINT NOT NULL,
			decided_at_ms BIGINT NULL DEFAULT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			CONSTRAINT fk_tkg_prp_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_prp_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_prp_creator FOREIGN KEY (creator_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_prp_ws_creator ON tkg_ai_proposals (tenant_id, workspace_id, creator_user_id, status)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_prp_ws_fk ON tkg_ai_proposals (workspace_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_prp_creator_fk ON tkg_ai_proposals (creator_user_id)`,

		`CREATE TABLE IF NOT EXISTS tkg_ai_settings (
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			provider_name VARCHAR(64) NOT NULL DEFAULT 'openai_compatible',
			base_url VARCHAR(255) NOT NULL DEFAULT '',
			model_name VARCHAR(64) NOT NULL DEFAULT '',
			api_key_enc VARCHAR(512) NOT NULL DEFAULT '',
			key_last4 VARCHAR(16) NOT NULL DEFAULT '',
			is_enabled TINYINT NOT NULL DEFAULT 0 CHECK (is_enabled IN (0, 1)),
			updated_by_user_id VARCHAR(32) NULL DEFAULT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			PRIMARY KEY (tenant_id, workspace_id),
			CONSTRAINT fk_tkg_ais_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_ais_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_ais_ws_fk ON tkg_ai_settings (workspace_id)`,
	}
	return MigrationStep{Version: "0006_ai_copilot", SQLiteSQL: sqlite, MySQLSQL: mysql}
}

func migrationV08GovernanceAndAudit() MigrationStep {
	mysql := []string{
		`CREATE TABLE IF NOT EXISTS tkg_quota_usage (
			tenant_id VARCHAR(32) NOT NULL,
			period_ym INT NOT NULL,
			workspaces_count INT NOT NULL DEFAULT 0,
			active_tasks_count INT NOT NULL DEFAULT 0,
			ical_feeds_count INT NOT NULL DEFAULT 0,
			pg_connections_count INT NOT NULL DEFAULT 0,
			webhooks_count INT NOT NULL DEFAULT 0,
			pdf_exports_count INT NOT NULL DEFAULT 0,
			ai_calls_count INT NOT NULL DEFAULT 0,
			updated_at_ms BIGINT NOT NULL,
			PRIMARY KEY (tenant_id, period_ym),
			CONSTRAINT fk_tkg_quota_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,

		`CREATE TABLE IF NOT EXISTS tkg_offboarding_transfers (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			departing_user_id VARCHAR(32) NOT NULL,
			target_user_id VARCHAR(32) NOT NULL,
			actor_user_id VARCHAR(32) NOT NULL,
			confirm_token_hash VARCHAR(64) NOT NULL,
			transferred_tasks_count BIGINT NOT NULL DEFAULT 0,
			transferred_lists_count BIGINT NOT NULL DEFAULT 0,
			transferred_pg_links_count BIGINT NOT NULL DEFAULT 0,
			private_vault_untouched TINYINT NOT NULL DEFAULT 1 CHECK (private_vault_untouched IN (0, 1)),
			summary_json LONGTEXT NOT NULL,
			created_at_ms BIGINT NOT NULL,
			UNIQUE KEY uk_tkg_off_cfm (confirm_token_hash),
			KEY idx_tkg_off_ws (tenant_id, workspace_id, created_at_ms),
			CONSTRAINT fk_tkg_off_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,

		`CREATE TABLE IF NOT EXISTS tkg_audit_heads (
			tenant_id VARCHAR(32) NOT NULL PRIMARY KEY,
			last_seq_no BIGINT NOT NULL DEFAULT 0,
			last_entry_hash VARCHAR(64) NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			CONSTRAINT fk_tkg_audhead_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE RESTRICT
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,

		// NOTE: Historical snapshot columns (workspace_id, actor_user_id, actor_key_id) MUST NOT carry ON DELETE SET NULL/CASCADE
		// foreign keys, preserving immutable HMAC-SHA256 hash chain integrity across workspace/user lifecycle operations!
		`CREATE TABLE IF NOT EXISTS tkg_audit_logs (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NULL DEFAULT NULL,
			seq_no BIGINT NOT NULL,
			action VARCHAR(64) NOT NULL,
			actor_user_id VARCHAR(32) NULL DEFAULT NULL,
			actor_key_id VARCHAR(32) NULL DEFAULT NULL,
			target_type VARCHAR(32) NOT NULL,
			target_id VARCHAR(64) NOT NULL,
			client_ip VARCHAR(64) NOT NULL DEFAULT '',
			detail_json LONGTEXT NOT NULL,
			prev_hash VARCHAR(64) NOT NULL,
			entry_hash VARCHAR(64) NOT NULL,
			created_at_ms BIGINT NOT NULL,
			UNIQUE KEY uk_tkg_audit_seq (tenant_id, seq_no),
			KEY idx_tkg_audit_ws_time (tenant_id, workspace_id, seq_no),
			CONSTRAINT fk_tkg_audit_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE RESTRICT
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,

		`CREATE TABLE IF NOT EXISTS tkg_job_leases (
			job_name VARCHAR(64) NOT NULL PRIMARY KEY,
			holder_id VARCHAR(64) NOT NULL,
			fencing_epoch BIGINT NOT NULL DEFAULT 1,
			leased_until_ms BIGINT NOT NULL DEFAULT 0,
			updated_at_ms BIGINT NOT NULL
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,
	}

	sqlite := []string{
		`CREATE TABLE IF NOT EXISTS tkg_quota_usage (
			tenant_id VARCHAR(32) NOT NULL,
			period_ym INT NOT NULL,
			workspaces_count INT NOT NULL DEFAULT 0,
			active_tasks_count INT NOT NULL DEFAULT 0,
			ical_feeds_count INT NOT NULL DEFAULT 0,
			pg_connections_count INT NOT NULL DEFAULT 0,
			webhooks_count INT NOT NULL DEFAULT 0,
			pdf_exports_count INT NOT NULL DEFAULT 0,
			ai_calls_count INT NOT NULL DEFAULT 0,
			updated_at_ms BIGINT NOT NULL,
			PRIMARY KEY (tenant_id, period_ym),
			CONSTRAINT fk_tkg_quota_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE
		)`,

		`CREATE TABLE IF NOT EXISTS tkg_offboarding_transfers (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			departing_user_id VARCHAR(32) NOT NULL,
			target_user_id VARCHAR(32) NOT NULL,
			actor_user_id VARCHAR(32) NOT NULL,
			confirm_token_hash VARCHAR(64) NOT NULL UNIQUE,
			transferred_tasks_count BIGINT NOT NULL DEFAULT 0,
			transferred_lists_count BIGINT NOT NULL DEFAULT 0,
			transferred_pg_links_count BIGINT NOT NULL DEFAULT 0,
			private_vault_untouched TINYINT NOT NULL DEFAULT 1 CHECK (private_vault_untouched IN (0, 1)),
			summary_json TEXT NOT NULL,
			created_at_ms BIGINT NOT NULL,
			CONSTRAINT fk_tkg_off_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_off_ws ON tkg_offboarding_transfers (tenant_id, workspace_id, created_at_ms)`,

		`CREATE TABLE IF NOT EXISTS tkg_audit_heads (
			tenant_id VARCHAR(32) NOT NULL PRIMARY KEY,
			last_seq_no BIGINT NOT NULL DEFAULT 0,
			last_entry_hash VARCHAR(64) NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			CONSTRAINT fk_tkg_audhead_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE RESTRICT
		)`,

		`CREATE TABLE IF NOT EXISTS tkg_audit_logs (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NULL DEFAULT NULL,
			seq_no BIGINT NOT NULL,
			action VARCHAR(64) NOT NULL,
			actor_user_id VARCHAR(32) NULL DEFAULT NULL,
			actor_key_id VARCHAR(32) NULL DEFAULT NULL,
			target_type VARCHAR(32) NOT NULL,
			target_id VARCHAR(64) NOT NULL,
			client_ip VARCHAR(64) NOT NULL DEFAULT '',
			detail_json TEXT NOT NULL,
			prev_hash VARCHAR(64) NOT NULL,
			entry_hash VARCHAR(64) NOT NULL,
			created_at_ms BIGINT NOT NULL,
			UNIQUE (tenant_id, seq_no),
			CONSTRAINT fk_tkg_audit_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE RESTRICT
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_audit_ws_time ON tkg_audit_logs (tenant_id, workspace_id, seq_no)`,

		`CREATE TABLE IF NOT EXISTS tkg_job_leases (
			job_name VARCHAR(64) NOT NULL PRIMARY KEY,
			holder_id VARCHAR(64) NOT NULL,
			fencing_epoch BIGINT NOT NULL DEFAULT 1,
			leased_until_ms BIGINT NOT NULL DEFAULT 0,
			updated_at_ms BIGINT NOT NULL
		)`,
	}
	return MigrationStep{Version: "0008_governance_audit", SQLiteSQL: sqlite, MySQLSQL: mysql}
}

func migrationV09HabitsCheckin() MigrationStep {
	mysql := []string{
		`CREATE TABLE IF NOT EXISTS tkg_habits (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			owner_user_id VARCHAR(32) NOT NULL,
			title VARCHAR(120) NOT NULL,
			icon VARCHAR(32) NOT NULL DEFAULT 'sparkles',
			color_hex VARCHAR(16) NOT NULL DEFAULT '#4f46e5',
			freq_mask SMALLINT NOT NULL DEFAULT 127,
			goal_per_day SMALLINT NOT NULL DEFAULT 1,
			unit_label VARCHAR(24) NOT NULL DEFAULT '次',
			is_archived TINYINT NOT NULL DEFAULT 0 CHECK (is_archived IN (0, 1)),
			sort_key VARCHAR(32) NOT NULL DEFAULT 'M0',
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			KEY idx_tkg_hbt_ws_user (tenant_id, workspace_id, owner_user_id, is_archived),
			CONSTRAINT fk_tkg_hbt_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_hbt_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_hbt_owner FOREIGN KEY (owner_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,

		`CREATE TABLE IF NOT EXISTS tkg_habit_logs (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			habit_id VARCHAR(32) NOT NULL,
			owner_user_id VARCHAR(32) NOT NULL,
			day_ymd INT NOT NULL,
			done_count SMALLINT NOT NULL DEFAULT 1,
			note_text VARCHAR(255) NOT NULL DEFAULT '',
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			UNIQUE KEY uq_tkg_hbl_habit_day (habit_id, day_ymd),
			KEY idx_tkg_hbl_ws_day (tenant_id, workspace_id, owner_user_id, day_ymd),
			CONSTRAINT fk_tkg_hbl_habit FOREIGN KEY (habit_id) REFERENCES tkg_habits (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_hbl_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,
	}

	sqlite := []string{
		`CREATE TABLE IF NOT EXISTS tkg_habits (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			owner_user_id VARCHAR(32) NOT NULL,
			title VARCHAR(120) NOT NULL,
			icon VARCHAR(32) NOT NULL DEFAULT 'sparkles',
			color_hex VARCHAR(16) NOT NULL DEFAULT '#4f46e5',
			freq_mask SMALLINT NOT NULL DEFAULT 127,
			goal_per_day SMALLINT NOT NULL DEFAULT 1,
			unit_label VARCHAR(24) NOT NULL DEFAULT '次',
			is_archived TINYINT NOT NULL DEFAULT 0 CHECK (is_archived IN (0, 1)),
			sort_key VARCHAR(32) NOT NULL DEFAULT 'M0',
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			CONSTRAINT fk_tkg_hbt_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_hbt_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_hbt_owner FOREIGN KEY (owner_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_hbt_ws_user ON tkg_habits (tenant_id, workspace_id, owner_user_id, is_archived)`,

		`CREATE TABLE IF NOT EXISTS tkg_habit_logs (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			habit_id VARCHAR(32) NOT NULL,
			owner_user_id VARCHAR(32) NOT NULL,
			day_ymd INT NOT NULL,
			done_count SMALLINT NOT NULL DEFAULT 1,
			note_text VARCHAR(255) NOT NULL DEFAULT '',
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			UNIQUE (habit_id, day_ymd),
			CONSTRAINT fk_tkg_hbl_habit FOREIGN KEY (habit_id) REFERENCES tkg_habits (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_hbl_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_hbl_ws_day ON tkg_habit_logs (tenant_id, workspace_id, owner_user_id, day_ymd)`,
	}

	return MigrationStep{Version: "0009_habits_checkin", SQLiteSQL: sqlite, MySQLSQL: mysql}
}

func migrationV10WorkspaceInviteLinks() MigrationStep {
	mysql := []string{
		`CREATE TABLE IF NOT EXISTS tkg_workspace_invite_links (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			token_hash VARCHAR(64) NOT NULL,
			role VARCHAR(16) NOT NULL DEFAULT 'member' CHECK (role IN ('member', 'viewer')),
			created_by_user_id VARCHAR(32) NOT NULL,
			max_uses INT NOT NULL DEFAULT 0 CHECK (max_uses >= 0),
			use_count INT NOT NULL DEFAULT 0 CHECK (use_count >= 0),
			expires_at_ms BIGINT NULL DEFAULT NULL,
			revoked_at_ms BIGINT NULL DEFAULT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			UNIQUE KEY uk_tkg_inv_hash (token_hash),
			KEY idx_tkg_inv_ws (tenant_id, workspace_id, created_at_ms),
			CONSTRAINT fk_tkg_inv_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_inv_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_inv_creator FOREIGN KEY (created_by_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,
	}

	sqlite := []string{
		`CREATE TABLE IF NOT EXISTS tkg_workspace_invite_links (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			token_hash VARCHAR(64) NOT NULL UNIQUE,
			role VARCHAR(16) NOT NULL DEFAULT 'member' CHECK (role IN ('member', 'viewer')),
			created_by_user_id VARCHAR(32) NOT NULL,
			max_uses INT NOT NULL DEFAULT 0 CHECK (max_uses >= 0),
			use_count INT NOT NULL DEFAULT 0 CHECK (use_count >= 0),
			expires_at_ms BIGINT NULL DEFAULT NULL,
			revoked_at_ms BIGINT NULL DEFAULT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			CONSTRAINT fk_tkg_inv_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_inv_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_inv_creator FOREIGN KEY (created_by_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_inv_ws ON tkg_workspace_invite_links (tenant_id, workspace_id, created_at_ms)`,
	}

	return MigrationStep{Version: "0010_workspace_invite_links", SQLiteSQL: sqlite, MySQLSQL: mysql}
}

func migrationV11StickyNotes() MigrationStep {
	mysql := []string{
		`CREATE TABLE IF NOT EXISTS tkg_sticky_notes (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			owner_user_id VARCHAR(32) NOT NULL,
			visibility VARCHAR(16) NOT NULL DEFAULT 'private' CHECK (visibility IN ('private', 'team')),
			title VARCHAR(120) NOT NULL DEFAULT '',
			content LONGTEXT NOT NULL,
			style_kind VARCHAR(24) NOT NULL DEFAULT 'classic' CHECK (style_kind IN ('classic', 'washi', 'pushpin', 'polaroid', 'kraft', 'glass', 'illustrated')),
			shape_kind VARCHAR(24) NOT NULL DEFAULT 'square' CHECK (shape_kind IN ('square', 'torn', 'ticket', 'cloud', 'heart', 'arch', 'speech')),
			color_key VARCHAR(24) NOT NULL DEFAULT 'butter',
			bg_image_url LONGTEXT NOT NULL,
			font_style VARCHAR(24) NOT NULL DEFAULT 'hand',
			pos_x INT NOT NULL DEFAULT 40,
			pos_y INT NOT NULL DEFAULT 40,
			width SMALLINT NOT NULL DEFAULT 244,
			height SMALLINT NOT NULL DEFAULT 228,
			rotation SMALLINT NOT NULL DEFAULT 0,
			z_index INT NOT NULL DEFAULT 1,
			pinned TINYINT NOT NULL DEFAULT 0 CHECK (pinned IN (0, 1)),
			torn_at_ms BIGINT NULL DEFAULT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			KEY idx_tkg_stk_ws_vis (tenant_id, workspace_id, visibility, torn_at_ms, z_index),
			CONSTRAINT fk_tkg_stk_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_stk_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_stk_owner FOREIGN KEY (owner_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,
	}

	sqlite := []string{
		`CREATE TABLE IF NOT EXISTS tkg_sticky_notes (
			id VARCHAR(32) NOT NULL PRIMARY KEY,
			tenant_id VARCHAR(32) NOT NULL,
			workspace_id VARCHAR(32) NOT NULL,
			owner_user_id VARCHAR(32) NOT NULL,
			visibility VARCHAR(16) NOT NULL DEFAULT 'private' CHECK (visibility IN ('private', 'team')),
			title VARCHAR(120) NOT NULL DEFAULT '',
			content TEXT NOT NULL,
			style_kind VARCHAR(24) NOT NULL DEFAULT 'classic' CHECK (style_kind IN ('classic', 'washi', 'pushpin', 'polaroid', 'kraft', 'glass', 'illustrated')),
			shape_kind VARCHAR(24) NOT NULL DEFAULT 'square' CHECK (shape_kind IN ('square', 'torn', 'ticket', 'cloud', 'heart', 'arch', 'speech')),
			color_key VARCHAR(24) NOT NULL DEFAULT 'butter',
			bg_image_url TEXT NOT NULL,
			font_style VARCHAR(24) NOT NULL DEFAULT 'hand',
			pos_x INT NOT NULL DEFAULT 40,
			pos_y INT NOT NULL DEFAULT 40,
			width SMALLINT NOT NULL DEFAULT 244,
			height SMALLINT NOT NULL DEFAULT 228,
			rotation SMALLINT NOT NULL DEFAULT 0,
			z_index INT NOT NULL DEFAULT 1,
			pinned TINYINT NOT NULL DEFAULT 0 CHECK (pinned IN (0, 1)),
			torn_at_ms BIGINT NULL DEFAULT NULL,
			created_at_ms BIGINT NOT NULL,
			updated_at_ms BIGINT NOT NULL,
			CONSTRAINT fk_tkg_stk_tenant FOREIGN KEY (tenant_id) REFERENCES tkg_tenants (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_stk_ws FOREIGN KEY (workspace_id) REFERENCES tkg_workspaces (id) ON DELETE CASCADE,
			CONSTRAINT fk_tkg_stk_owner FOREIGN KEY (owner_user_id) REFERENCES tkg_users (id) ON DELETE CASCADE
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_stk_ws_vis ON tkg_sticky_notes (tenant_id, workspace_id, visibility, torn_at_ms, z_index)`,
	}

	return MigrationStep{Version: "0011_sticky_notes", SQLiteSQL: sqlite, MySQLSQL: mysql}
}

func migrationV12OAuth21() MigrationStep {
	sqlite := []string{
		`CREATE TABLE IF NOT EXISTS tkg_oauth_clients (
			client_id VARCHAR(96) PRIMARY KEY,
			client_secret_hash VARCHAR(128) NOT NULL DEFAULT '',
			client_name VARCHAR(255) NOT NULL,
			redirect_uris TEXT NOT NULL,
			grant_types VARCHAR(255) NOT NULL,
			token_endpoint_auth_method VARCHAR(64) NOT NULL DEFAULT 'none',
			scope VARCHAR(512) NOT NULL DEFAULT '',
			created_at_ms BIGINT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS tkg_oauth_codes (
			code_hash VARCHAR(64) PRIMARY KEY,
			client_id VARCHAR(96) NOT NULL,
			tenant_id VARCHAR(96) NOT NULL,
			user_id VARCHAR(96) NOT NULL,
			workspace_id VARCHAR(96) NOT NULL,
			redirect_uri VARCHAR(1024) NOT NULL,
			scopes VARCHAR(512) NOT NULL,
			code_challenge VARCHAR(255) NOT NULL,
			code_challenge_method VARCHAR(16) NOT NULL DEFAULT 'S256',
			resource VARCHAR(512) NOT NULL DEFAULT '',
			expires_at_ms BIGINT NOT NULL,
			used_at_ms BIGINT NULL,
			created_at_ms BIGINT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS tkg_oauth_tokens (
			id VARCHAR(96) PRIMARY KEY,
			family_id VARCHAR(96) NOT NULL,
			client_id VARCHAR(96) NOT NULL,
			tenant_id VARCHAR(96) NOT NULL,
			user_id VARCHAR(96) NOT NULL,
			workspace_id VARCHAR(96) NOT NULL,
			scopes VARCHAR(512) NOT NULL,
			resource VARCHAR(512) NOT NULL DEFAULT '',
			access_token_hash VARCHAR(64) NOT NULL UNIQUE,
			refresh_token_hash VARCHAR(64) NOT NULL UNIQUE,
			access_expires_at_ms BIGINT NOT NULL,
			refresh_expires_at_ms BIGINT NOT NULL,
			revoked_at_ms BIGINT NULL,
			created_at_ms BIGINT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_oauth_tokens_family ON tkg_oauth_tokens (family_id)`,
		`CREATE INDEX IF NOT EXISTS idx_tkg_oauth_tokens_user ON tkg_oauth_tokens (user_id, revoked_at_ms)`,
	}
	mysql := []string{
		`CREATE TABLE IF NOT EXISTS tkg_oauth_clients (
			client_id VARCHAR(96) NOT NULL PRIMARY KEY,
			client_secret_hash VARCHAR(128) NOT NULL DEFAULT '',
			client_name VARCHAR(255) NOT NULL,
			redirect_uris TEXT NOT NULL,
			grant_types VARCHAR(255) NOT NULL,
			token_endpoint_auth_method VARCHAR(64) NOT NULL DEFAULT 'none',
			scope VARCHAR(512) NOT NULL DEFAULT '',
			created_at_ms BIGINT NOT NULL
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,
		`CREATE TABLE IF NOT EXISTS tkg_oauth_codes (
			code_hash VARCHAR(64) NOT NULL PRIMARY KEY,
			client_id VARCHAR(96) NOT NULL,
			tenant_id VARCHAR(96) NOT NULL,
			user_id VARCHAR(96) NOT NULL,
			workspace_id VARCHAR(96) NOT NULL,
			redirect_uri VARCHAR(1024) NOT NULL,
			scopes VARCHAR(512) NOT NULL,
			code_challenge VARCHAR(255) NOT NULL,
			code_challenge_method VARCHAR(16) NOT NULL DEFAULT 'S256',
			resource VARCHAR(512) NOT NULL DEFAULT '',
			expires_at_ms BIGINT NOT NULL,
			used_at_ms BIGINT NULL DEFAULT NULL,
			created_at_ms BIGINT NOT NULL,
			KEY idx_tkg_oauth_codes_client (client_id)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,
		`CREATE TABLE IF NOT EXISTS tkg_oauth_tokens (
			id VARCHAR(96) NOT NULL PRIMARY KEY,
			family_id VARCHAR(96) NOT NULL,
			client_id VARCHAR(96) NOT NULL,
			tenant_id VARCHAR(96) NOT NULL,
			user_id VARCHAR(96) NOT NULL,
			workspace_id VARCHAR(96) NOT NULL,
			scopes VARCHAR(512) NOT NULL,
			resource VARCHAR(512) NOT NULL DEFAULT '',
			access_token_hash VARCHAR(64) NOT NULL,
			refresh_token_hash VARCHAR(64) NOT NULL,
			access_expires_at_ms BIGINT NOT NULL,
			refresh_expires_at_ms BIGINT NOT NULL,
			revoked_at_ms BIGINT NULL DEFAULT NULL,
			created_at_ms BIGINT NOT NULL,
			UNIQUE KEY uk_tkg_oauth_access (access_token_hash),
			UNIQUE KEY uk_tkg_oauth_refresh (refresh_token_hash),
			KEY idx_tkg_oauth_tokens_family (family_id),
			KEY idx_tkg_oauth_tokens_user (user_id, revoked_at_ms)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,
	}
	return MigrationStep{Version: "0012_oauth21", SQLiteSQL: sqlite, MySQLSQL: mysql}
}

