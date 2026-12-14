package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	mysql "github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"
)

const (
	DriverSQLite = "sqlite"
	DriverMySQL  = "mysql"

	SystemGuestTenantID        = "tnt_00000000000000000000"
	SystemCatalogTenantID      = "tnt_00000000000000000001"
	SystemGuestUserID          = "usr_00000000000000000000"
	SystemGuestWorkspaceID     = "wsp_00000000000000000000" // standalone guest default personal space
	SystemGuestTeamWorkspaceID = "wsp_00000000000000000001" // standalone guest demo team space
	SystemChinaCalendarID      = "cal_00000000000000000001"
)

// Executor abstracts *sql.DB and *sql.Tx so repositories seamlessly reuse active transactions.
type Executor interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type txCtxKey struct{}

func ContextWithTx(ctx context.Context, tx *sql.Tx) context.Context {
	return context.WithValue(ctx, txCtxKey{}, tx)
}

func TxFromContext(ctx context.Context) (*sql.Tx, bool) {
	if ctx == nil {
		return nil, false
	}
	tx, ok := ctx.Value(txCtxKey{}).(*sql.Tx)
	return tx, ok && tx != nil
}

// DB manages dual-engine SQLite WAL (single-writer + concurrent-reader) and MySQL 8.0 pools.
type DB struct {
	driver          string
	writePool       *sql.DB
	readPool        *sql.DB
	sqliteBusyCount atomic.Int64
}

func Open(driver, dsn string) (*DB, error) {
	driver = strings.ToLower(strings.TrimSpace(driver))
	switch driver {
	case DriverSQLite:
		return openSQLite(dsn)
	case DriverMySQL:
		return openMySQL(dsn)
	default:
		return nil, fmt.Errorf("unsupported db driver %q", driver)
	}
}

func openSQLite(dbPath string) (*DB, error) {
	if dbPath == "" {
		dbPath = "./data/taskgrid.db"
	}
	isMem := dbPath == ":memory:" || strings.Contains(dbPath, "mode=memory")
	if !isMem {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, fmt.Errorf("mkdir sqlite data dir: %w", err)
		}
	}

	writeDSN := buildSQLiteDSN(dbPath, true, isMem)
	writePool, err := sql.Open("sqlite", writeDSN)
	if err != nil {
		return nil, fmt.Errorf("open sqlite write pool: %w", err)
	}
	writePool.SetMaxOpenConns(1)
	writePool.SetMaxIdleConns(1)
	writePool.SetConnMaxLifetime(0)

	var readPool *sql.DB
	if isMem {
		readPool = writePool
	} else {
		readDSN := buildSQLiteDSN(dbPath, false, false)
		readPool, err = sql.Open("sqlite", readDSN)
		if err != nil {
			_ = writePool.Close()
			return nil, fmt.Errorf("open sqlite read pool: %w", err)
		}
		readPool.SetMaxOpenConns(4)
		readPool.SetMaxIdleConns(4)
		readPool.SetConnMaxLifetime(0)
	}

	d := &DB{
		driver:    DriverSQLite,
		writePool: writePool,
		readPool:  readPool,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := d.Ping(ctx); err != nil {
		_ = d.Close()
		return nil, err
	}
	return d, nil
}

func buildSQLiteDSN(path string, isWriter, isMem bool) string {
	if strings.HasPrefix(path, "file:") {
		return path
	}
	u := url.Values{}
	u.Add("_pragma", "busy_timeout(5000)")
	u.Add("_pragma", "foreign_keys(1)")
	if !isMem {
		u.Add("_pragma", "journal_mode(WAL)")
		u.Add("_pragma", "synchronous(NORMAL)")
	}
	if isWriter {
		u.Set("_txlock", "immediate")
	} else {
		u.Add("_pragma", "query_only(1)")
	}
	normalized := filepath.ToSlash(path)
	return "file:" + normalized + "?" + u.Encode()
}

func openMySQL(dsn string) (*DB, error) {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return nil, errors.New("mysql DSN cannot be empty")
	}
	if cfg, err := mysql.ParseDSN(dsn); err == nil {
		// Enforce binary utf8mb4_bin collation & parseTime=false for 100% SQLite Base62 sort_key / case-sensitive parity.
		cfg.Collation = "utf8mb4_bin"
		cfg.ParseTime = false
		cfg.Loc = time.UTC
		if cfg.Params == nil {
			cfg.Params = map[string]string{}
		}
		cfg.Params["charset"] = "utf8mb4"
		dsn = cfg.FormatDSN()
	} else if !strings.Contains(dsn, "collation=") {
		sep := "?"
		if strings.Contains(dsn, "?") {
			sep = "&"
		}
		dsn += sep + "charset=utf8mb4&collation=utf8mb4_bin&parseTime=false"
	}
	pool, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("open mysql pool: %w", err)
	}
	pool.SetMaxOpenConns(24)
	pool.SetMaxIdleConns(12)
	pool.SetConnMaxLifetime(5 * time.Minute)

	d := &DB{
		driver:    DriverMySQL,
		writePool: pool,
		readPool:  pool,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := d.Ping(ctx); err != nil {
		_ = d.Close()
		return nil, err
	}
	return d, nil
}

func (d *DB) Driver() string { return d.driver }

func (d *DB) SQLiteBusyCount() int64 { return d.sqliteBusyCount.Load() }

func (d *DB) recordErr(err error) {
	if err != nil && strings.Contains(strings.ToUpper(err.Error()), "SQLITE_BUSY") {
		d.sqliteBusyCount.Add(1)
	}
}

func (d *DB) Ping(ctx context.Context) error {
	if err := d.writePool.PingContext(ctx); err != nil {
		return err
	}
	if d.readPool != d.writePool {
		return d.readPool.PingContext(ctx)
	}
	return nil
}

func (d *DB) Close() error {
	var err1, err2 error
	if d.readPool != nil && d.readPool != d.writePool {
		err1 = d.readPool.Close()
	}
	if d.writePool != nil {
		err2 = d.writePool.Close()
	}
	return errors.Join(err1, err2)
}

func (d *DB) WriteExec(ctx context.Context) Executor {
	if tx, ok := TxFromContext(ctx); ok {
		return tx
	}
	return d.writePool
}

func (d *DB) ReadExec(ctx context.Context) Executor {
	if tx, ok := TxFromContext(ctx); ok {
		return tx
	}
	return d.readPool
}

// RunInTx executes fn inside a single write transaction, automatically reusing an outer tx if already in one.
// Uses a panic-safe defer rollback so SQLite's single-writer connection pool can never deadlock on panic.
func (d *DB) RunInTx(ctx context.Context, fn func(txCtx context.Context) error) error {
	if _, ok := TxFromContext(ctx); ok {
		return fn(ctx)
	}
	tx, err := d.writePool.BeginTx(ctx, nil)
	if err != nil {
		d.recordErr(err)
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	txCtx := ContextWithTx(ctx, tx)
	if err := fn(txCtx); err != nil {
		d.recordErr(err)
		return err
	}
	if err := tx.Commit(); err != nil {
		d.recordErr(err)
		return err
	}
	committed = true
	return nil
}

// LockParentRow serializes MVCC write-skew sensitive operations (dual-owner demotion, running focus timer, member quota)
// on MySQL using a zero-gap-lock primary-key record lock; no-op on SQLite under _txlock=immediate (D01/D08 v1.1.0).
func (d *DB) LockParentRow(ctx context.Context, table, tenantID, id string) error {
	if d.driver != DriverMySQL {
		return nil
	}
	if _, ok := TxFromContext(ctx); !ok {
		return errors.New("db: LockParentRow must be called inside RunInTx")
	}
	switch table {
	case "tkg_workspaces", "tkg_users", "tkg_tenants":
	default:
		return fmt.Errorf("unsupported parent lock table %q", table)
	}
	exec := d.WriteExec(ctx)
	var dummy int
	q := "SELECT 1 FROM " + table + " WHERE tenant_id = ? AND id = ? FOR UPDATE"
	if table == "tkg_tenants" {
		q = "SELECT 1 FROM tkg_tenants WHERE id = ? AND ? <> '' FOR UPDATE"
	}
	err := exec.QueryRowContext(ctx, q, tenantID, id).Scan(&dummy)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

// LockAndReadAuditHead locks the tenant's audit chain head WITHOUT causing MySQL InnoDB S->X lock upgrade deadlocks (ERROR 1213).
// Normal path executes SELECT ... FOR UPDATE directly; genesis row is created via ON DUPLICATE KEY UPDATE (X-lock) ONLY on ErrNoRows.
func (d *DB) LockAndReadAuditHead(ctx context.Context, tenantID, genesisHash string, nowMs int64) (int64, string, error) {
	if d.driver == DriverMySQL {
		if _, ok := TxFromContext(ctx); !ok {
			return 0, "", errors.New("db: LockAndReadAuditHead must be called inside RunInTx")
		}
	}
	exec := d.WriteExec(ctx)
	selectQ := `SELECT last_seq_no, last_entry_hash FROM tkg_audit_heads WHERE tenant_id = ?`
	if d.driver == DriverMySQL {
		selectQ += ` FOR UPDATE`
	}

	var seq int64
	var hash string
	err := exec.QueryRowContext(ctx, selectQ, tenantID).Scan(&seq, &hash)
	if err == nil {
		return seq, hash, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		d.recordErr(err)
		return 0, "", err
	}

	// First audit record for this tenant: create genesis head safely
	if d.driver == DriverMySQL {
		_, err = exec.ExecContext(ctx,
			`INSERT INTO tkg_audit_heads (tenant_id, last_seq_no, last_entry_hash, updated_at_ms)
			 VALUES (?, 0, ?, ?)
			 ON DUPLICATE KEY UPDATE tenant_id = tenant_id`,
			tenantID, genesisHash, nowMs,
		)
	} else {
		_, err = exec.ExecContext(ctx,
			`INSERT OR IGNORE INTO tkg_audit_heads (tenant_id, last_seq_no, last_entry_hash, updated_at_ms)
			 VALUES (?, 0, ?, ?)`,
			tenantID, genesisHash, nowMs,
		)
	}
	if err != nil {
		d.recordErr(err)
		return 0, "", err
	}
	if err := exec.QueryRowContext(ctx, selectQ, tenantID).Scan(&seq, &hash); err != nil {
		d.recordErr(err)
		return 0, "", err
	}
	return seq, hash, nil
}

// IsUniqueViolation detects primary-key / unique-index constraint errors across SQLite and MySQL.
func IsUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToUpper(err.Error())
	return strings.Contains(msg, "UNIQUE CONSTRAINT FAILED") ||
		strings.Contains(msg, "PRIMARY KEY CONSTRAINT FAILED") ||
		strings.Contains(msg, "ERROR 1062") ||
		strings.Contains(msg, "DUPLICATE ENTRY")
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
