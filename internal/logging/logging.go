// Package logging configures the process logger.
//
// Two hard rules:
//   - logs go to stderr; stdout belongs to the MCP JSON-RPC stream in `mcp` mode;
//   - no clinical free text is logged. Callers log identifiers, kinds and
//     enumerations only (event ids, tool names, outcome codes), never notes,
//     observations or amounts.
package logging

import (
	"log/slog"
	"os"
	"strings"
)

// New returns a JSON logger on stderr at the requested level.
func New(level string) *slog.Logger {
	var lvl slog.Level
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn", "warning":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: lvl}))
}
