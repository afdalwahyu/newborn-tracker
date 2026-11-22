// Package config loads and validates the tracker's runtime configuration from
// the environment. Every knob has a documented default so the container can run
// with only the secrets supplied.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultTZ is the household timezone. Every local-day boundary and every
	// human-facing timestamp uses it unless NEWBORN_TZ overrides.
	DefaultTZ = "Asia/Jakarta"
)

// ParentSeed is an authorized parent, seeded from the environment.
//
// AltWaIDs carries the other forms the same person appears under (phone-number
// JID vs privacy LID); matching is exact, never fuzzy.
type ParentSeed struct {
	WaID        string   `json:"wa_id"`
	AltWaIDs    []string `json:"alt_wa_ids"`
	DisplayName string   `json:"display_name"`
	Role        string   `json:"role"`
}

// Config is the fully resolved runtime configuration.
type Config struct {
	DBPath          string
	Location        *time.Location
	TZName          string
	IdentitySecret  string
	IdentityMaxSkew time.Duration
	FutureTolerance time.Duration
	MaxBackfill     time.Duration
	BackupDir       string
	BackupInterval  time.Duration
	BackupRetention int
	HTTPAddr        string
	LogLevel        string
	Parents         []ParentSeed
}

// Load reads the environment. It does not require the identity secret: the
// `mcp` subcommand insists on it, `serve`/`backup` do not need it.
func Load() (*Config, error) {
	cfg := &Config{
		DBPath:          env("NEWBORN_DB_PATH", "/data/newborn.db"),
		TZName:          env("NEWBORN_TZ", DefaultTZ),
		IdentitySecret:  os.Getenv("NEWBORN_IDENTITY_SECRET"),
		BackupDir:       env("NEWBORN_BACKUP_DIR", "/backup"),
		HTTPAddr:        env("NEWBORN_HTTP_ADDR", "127.0.0.1:8899"),
		LogLevel:        env("NEWBORN_LOG_LEVEL", "info"),
		BackupRetention: 14,
	}

	loc, err := time.LoadLocation(cfg.TZName)
	if err != nil {
		return nil, fmt.Errorf("NEWBORN_TZ=%q: %w", cfg.TZName, err)
	}
	cfg.Location = loc

	if cfg.IdentityMaxSkew, err = envDuration("NEWBORN_IDENTITY_MAX_SKEW", 5*time.Minute); err != nil {
		return nil, err
	}
	if cfg.FutureTolerance, err = envDuration("NEWBORN_FUTURE_TOLERANCE", 10*time.Minute); err != nil {
		return nil, err
	}
	if cfg.MaxBackfill, err = envDuration("NEWBORN_MAX_BACKFILL", 30*24*time.Hour); err != nil {
		return nil, err
	}
	if cfg.BackupInterval, err = envDuration("NEWBORN_BACKUP_INTERVAL", 24*time.Hour); err != nil {
		return nil, err
	}
	if n, err := envInt("NEWBORN_BACKUP_RETENTION", 14); err != nil {
		return nil, err
	} else {
		cfg.BackupRetention = n
	}

	cfg.Parents, err = parseParents(os.Getenv("NEWBORN_PARENTS"))
	if err != nil {
		return nil, err
	}
	return cfg, nil
}

// parseParents accepts a JSON array, e.g.
//
//	[{"wa_id":"628111@s.whatsapp.net","display_name":"Afdal","role":"father"}]
//
// The role is optional and defaults to "parent"; it must be mother, father or
// parent.
func parseParents(raw string) ([]ParentSeed, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var seeds []ParentSeed
	if err := json.Unmarshal([]byte(raw), &seeds); err != nil {
		return nil, fmt.Errorf("NEWBORN_PARENTS must be a JSON array of parent objects: %w", err)
	}
	for i := range seeds {
		s := &seeds[i]
		s.WaID = strings.TrimSpace(s.WaID)
		s.DisplayName = strings.TrimSpace(s.DisplayName)
		s.Role = strings.ToLower(strings.TrimSpace(s.Role))
		if s.Role == "" {
			s.Role = "parent"
		}
		if s.WaID == "" || !strings.Contains(s.WaID, "@") {
			return nil, fmt.Errorf("NEWBORN_PARENTS[%d]: wa_id must be a full WhatsApp JID like 628123@s.whatsapp.net", i)
		}
		if s.DisplayName == "" {
			return nil, fmt.Errorf("NEWBORN_PARENTS[%d]: display_name is required", i)
		}
		switch s.Role {
		case "mother", "father", "parent":
		default:
			return nil, fmt.Errorf("NEWBORN_PARENTS[%d]: role must be mother, father or parent", i)
		}
		for j, alt := range s.AltWaIDs {
			alt = strings.TrimSpace(alt)
			if alt == "" || !strings.Contains(alt, "@") {
				return nil, fmt.Errorf("NEWBORN_PARENTS[%d].alt_wa_ids[%d] must be a full WhatsApp JID", i, j)
			}
			s.AltWaIDs[j] = alt
		}
	}
	return seeds, nil
}

// ValidateForMCP enforces the requirements of the MCP transport.
func (c *Config) ValidateForMCP() error {
	if len(c.IdentitySecret) < 16 {
		return fmt.Errorf("NEWBORN_IDENTITY_SECRET must be set (>=16 chars) for MCP mode: " +
			"it signs the caller identity injected by the Hermes adapter")
	}
	return nil
}

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer (got %q)", key, raw)
	}
	return n, nil
}

func envDuration(key string, def time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s must be a Go duration like 5m or 24h (got %q)", key, raw)
	}
	return d, nil
}
