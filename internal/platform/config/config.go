package config

import (
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const (
	ModeStandalone = "standalone"
	ModeCloud      = "cloud"
	ModeEnterprise = "enterprise"
)

type Config struct {
	Mode                   string
	Addr                   string
	DataDir                string
	DBDriver               string // sqlite | mysql
	DBDSN                  string
	PublicOrigin           string
	MasterKey              []byte
	DemoSeed               bool
	AllowLocalMultiAccount bool

	// Tokeny SSO & Managed AI Gateway
	SSOEnabled       bool
	SSOProviderName  string
	SSOAuthorizeURL  string
	SSOServerURL     string
	SSOWebURL        string
	SSOClientID      string
	SSOClientSecret  string
	SSORedirectURI   string
	DefaultAIModel   string
	ManagedAIOnly    bool
	EcoOpsToken      string
	MetricsToken     string
	TrustedProxyCIDR []string

	// Explicit host:port allowlist ONLY for PhaseGridBridge in standalone/enterprise
	PhaseGridAllowHosts []string
}

func (c Config) UseHostCookiePrefix() bool {
	return c.Mode == ModeCloud || strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.PublicOrigin)), "https://")
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	switch v {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func splitCSV(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func LoadFromEnv() Config {
	mode := strings.ToLower(envOr("TKG_MODE", ModeStandalone))
	if mode != ModeStandalone && mode != ModeEnterprise {
		mode = ModeStandalone
	}
	dbDriver := strings.ToLower(envOr("TKG_DB_DRIVER", "sqlite"))
	dataDir := envOr("TKG_DATA_DIR", "./data")
	dsn := strings.TrimSpace(os.Getenv("TKG_DB_DSN"))
	if dsn == "" && dbDriver == "sqlite" {
		dsn = filepath.Join(dataDir, "taskgrid.db")
	}

	var mk []byte
	if rawHex := strings.TrimSpace(os.Getenv("TKG_MASTER_KEY")); rawHex != "" {
		if b, err := hex.DecodeString(rawHex); err == nil && len(b) >= 32 {
			mk = b
		} else if len(rawHex) >= 32 {
			mk = []byte(rawHex)
		}
	}

	return Config{
		Mode:                   mode,
		Addr:                   envOr("TKG_ADDR", "127.0.0.1:8096"),
		DataDir:                dataDir,
		DBDriver:               dbDriver,
		DBDSN:                  dsn,
		PublicOrigin:           envOr("TKG_PUBLIC_ORIGIN", "http://127.0.0.1:8096"),
		MasterKey:              mk,
		DemoSeed:               envBool("TKG_DEMO_SEED", mode == ModeStandalone),
		AllowLocalMultiAccount: envBool("TKG_ALLOW_LOCAL_AUTH", true),
		DefaultAIModel:         envOr("TKG_DEFAULT_AI_MODEL", "deepseek-chat"),
		MetricsToken:           strings.TrimSpace(os.Getenv("TKG_METRICS_TOKEN")),
		TrustedProxyCIDR:       splitCSV(os.Getenv("TKG_TRUSTED_PROXIES")),
		PhaseGridAllowHosts:    splitCSV(os.Getenv("TKG_PHASEGRID_ALLOW_HOSTS")),
	}
}

func (c *Config) Validate() error {
	if c.DBDriver != "sqlite" && c.DBDriver != "mysql" {
		return fmt.Errorf("unsupported TKG_DB_DRIVER %q (must be sqlite or mysql)", c.DBDriver)
	}
	c.SSOEnabled = false
	c.ManagedAIOnly = false
	_ = url.Parse
	return nil
}
