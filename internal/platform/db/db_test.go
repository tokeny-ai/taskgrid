package db

import (
	"context"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestMigrateUp_All30TablesAndDualEngineDDLParity(t *testing.T) {
	ctx := context.Background()
	dbFile := filepath.Join(t.TempDir(), "taskgrid_test.db")
	d, err := Open(DriverSQLite, dbFile)
	if err != nil {
		t.Fatalf("Open sqlite: %v", err)
	}
	defer func() { _ = d.Close() }()

	if err := d.MigrateUp(ctx); err != nil {
		t.Fatalf("MigrateUp first run: %v", err)
	}
	// Second run must be 100% idempotent
	if err := d.MigrateUp(ctx); err != nil {
		t.Fatalf("MigrateUp idempotent second run: %v", err)
	}

	rows, err := d.ReadExec(ctx).QueryContext(ctx,
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name LIKE 'tkg_%' ORDER BY name`,
	)
	if err != nil {
		t.Fatalf("query sqlite_master: %v", err)
	}
	defer func() { _ = rows.Close() }()

	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	if len(tables) != 34 {
		t.Fatalf("expected exactly 34 tkg_* physical tables, got %d: %v", len(tables), tables)
	}

	// Verify MySQL 8.0 DDL structural invariants across all migrations
	createTableRe := regexp.MustCompile(`(?i)CREATE\s+TABLE\s+IF\s+NOT\s+EXISTS\s+(tkg_[a-z0-9_]+)`)
	mysqlTables := map[string]bool{}
	for _, step := range AllMigrations() {
		for _, stmt := range step.MySQLSQL {
			if m := createTableRe.FindStringSubmatch(stmt); len(m) == 2 {
				mysqlTables[m[1]] = true
			}
			if !strings.Contains(stmt, "ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin") {
				t.Fatalf("MySQL statement missing InnoDB utf8mb4_bin clause:\n%s", stmt)
			}
			if regexp.MustCompile(`(?i)(LONGTEXT|TEXT)\s+NOT\s+NULL\s+DEFAULT`).MatchString(stmt) {
				t.Fatalf("MySQL ERROR 1101 hazard (TEXT/LONGTEXT literal default) in:\n%s", stmt)
			}
			if strings.Contains(stmt, "tkg_audit_logs") && strings.Contains(strings.ToUpper(stmt), "ON DELETE SET NULL") {
				t.Fatalf("tkg_audit_logs must NEVER have ON DELETE SET NULL foreign keys:\n%s", stmt)
			}
		}
	}
	// +1 for tkg_schema_migrations created in MigrateUp bootstrap
	if len(mysqlTables)+1 != 34 {
		t.Fatalf("expected 33 step MySQL tables + 1 bootstrap = 34, got %d + 1", len(mysqlTables))
	}
}
