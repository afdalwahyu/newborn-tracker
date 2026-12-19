// Package service is the single use-case entry point for the tracker.
//
// The module boundaries are:
//
//	surface   internal/mcpserver (MCP tools), cmd/newborn (CLI), internal/httpapi (health)
//	  -> parses input, verifies caller identity, formats output
//	service   internal/service (this package)
//	  -> one method per use case, orchestrating store reads/writes and pure rules
//	rules     internal/{domain,age,immunization,milestone,checkup,guidance,growth,timeline,applicability}
//	  -> pure validation and schedule/status computation, no I/O or clock
//	store     internal/store
//	  -> SQLite persistence, migrations, reference-pack resolution, audit trail
//	ref data  seed/*.json (embedded via migrations/seed snapshot) and internal/growthdata
//
// Files mirror the module boundaries:
//
//	record.go  recording, idempotency-bearing writes and corrections
//	read.go    summaries, event queries, exports, baby profile and parents
//	status.go  reference/pack-driven status reads (immunisation, milestones,
//	           checkups, guidance, due timeline)
//	growth.go  WHO growth assessment and chart assembly
//	ops.go     operational commands: migrations, schema version, backups, verify
//
// The service layer is deliberately thin: business rules stay in the pure rule
// packages and persistence stays in internal/store. Adapters must call this
// package rather than reaching into the store so the same use case is shared by
// MCP and the CLI and is testable without either surface.
package service

import (
	"time"

	"github.com/afdalwahyu/newborn-tracker/internal/store"
)

// Service is the application service over one store handle.
type Service struct {
	st *store.Store
}

// New builds a Service over an opened store.
func New(st *store.Store) *Service { return &Service{st: st} }

// Location returns the household timezone used by the store.
func (s *Service) Location() *time.Location { return s.st.Location() }

// Now returns the current instant. Adapters that inject their own clock pass
// explicit times to the request structs instead of calling this.
func (s *Service) Now() time.Time { return time.Now() }

// NotFoundError is a not-found error with a use-case-specific message. The MCP
// adapter maps it to the stable not_found code while preserving the message.
type NotFoundError struct {
	Message string
}

func (e *NotFoundError) Error() string { return e.Message }
