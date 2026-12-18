// Package httpapi serves the container's liveness/readiness endpoints and a
// read-only status page. It deliberately exposes no tracker data and no
// unauthenticated write path.
package httpapi

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/store"
)

// Handler builds the status mux.
func Handler(st *store.Store, version string) http.Handler {
	mux := http.NewServeMux()

	health := func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		ver, err := st.SchemaVersion(ctx)
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			json.NewEncoder(w).Encode(map[string]any{"status": "error", "error": "database unavailable"})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"status":         "ok",
			"version":        version,
			"schema_version": ver,
			"timezone":       st.Location().String(),
		})
	}
	mux.HandleFunc("/healthz", health)
	mux.HandleFunc("/readyz", health)

	// Root: no data, just a pointer so a human poking at the port learns what it is.
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("newborn-tracker: MCP over stdio. No data endpoints are exposed here.\n"))
	})
	return mux
}

// Server returns an http.Server bound to addr with sane timeouts.
func Server(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
}

// LoopbackOnly reports whether addr binds only to loopback.
func LoopbackOnly(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}
