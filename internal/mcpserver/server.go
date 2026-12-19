// Package mcpserver exposes the tracker over the Model Context Protocol.
//
// Transport is stdio, launched inside the container by an MCP host or gateway
// adapter (`docker exec -i newborn-tracker /app/newborn mcp`). Stdio needs no
// network listener, HTTP auth or TLS: there is no public endpoint to defend.
// See docs/INTEGRATIONS.md for the host and identity-adapter contract.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/afdalwahyu/newborn-tracker/internal/config"
	"github.com/afdalwahyu/newborn-tracker/internal/domain"
	"github.com/afdalwahyu/newborn-tracker/internal/identity"
	"github.com/afdalwahyu/newborn-tracker/internal/store"
)

// Version is the MCP implementation version reported to clients.
const Version = "1.0.0"

// Server wires the store and identity policy into MCP tools.
type Server struct {
	store *store.Store
	cfg   *config.Config
	mcp   *server.MCPServer
	now   func() time.Time
	logf  func(format string, args ...any)
}

// Options for New.
type Options struct {
	Config *config.Config
	Store  *store.Store
	Now    func() time.Time
	Logf   func(format string, args ...any)
}

// New builds the MCP server with all seventeen tools registered.
func New(opt Options) *Server {
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.Logf == nil {
		opt.Logf = func(string, ...any) {}
	}
	s := &Server{store: opt.Store, cfg: opt.Config, now: opt.Now, logf: opt.Logf}

	s.mcp = server.NewMCPServer(
		"newborn-tracker",
		Version,
		server.WithToolCapabilities(true),
		server.WithRecovery(),
		server.WithInstructions(
			"Newborn tracking for one baby shared by two parents. Use record_feeding, "+
				"record_diaper, record_measurement, record_immunization, record_milestone and record_checkup to store what a parent reports, "+
				"get_daily_summary and query_events to read records back, correct_event to amend a record with an audit trail, get_baby_profile for "+
				"profile facts, assess_growth/get_growth_chart for WHO growth position, get_immunization_status for the "+
				"immunisation schedule, get_milestone_status for the developmental milestone "+
				"checklist, get_checkup_status for the visit/checkup schedule, get_due_timeline for one date-ordered list across immunisation, checkups and milestone bands, and get_guidance for age-matched parent guidance cards. "+
				"Every status tool takes an optional pack argument: omit it for the active household reference pack, name a pack id to select another pack, or pass pack=\"all\" to merge every seeded source. "+
				"Status keys are descriptive and the notes quote the non-diagnostic guidance, while official source terms are kept verbatim: not_observed means 'belum terlihat — sampaikan saat kontrol berikutnya', and a closed "+
				"window with no record is not_recorded, never done and never silently overdue. Never invent clinical thresholds or judge feeding adequacy: "+
				"record and report, and refer questions about intake or output to the family's paediatric team."),
	)

	s.mcp.AddTool(s.tool("record_feeding", descRecordFeeding, recordFeedingSchema), s.handler("record_feeding", s.handleRecordFeeding))
	s.mcp.AddTool(s.tool("record_diaper", descRecordDiaper, recordDiaperSchema), s.handler("record_diaper", s.handleRecordDiaper))
	s.mcp.AddTool(s.tool("record_measurement", descRecordMeasurement, recordMeasurementSchema), s.handler("record_measurement", s.handleRecordMeasurement))
	s.mcp.AddTool(s.tool("record_immunization", descRecordImmunization, recordImmunizationSchema), s.handler("record_immunization", s.handleRecordImmunization))
	s.mcp.AddTool(s.tool("get_daily_summary", descDailySummary, getDailySummarySchema), s.handler("get_daily_summary", s.handleDailySummary))
	s.mcp.AddTool(s.tool("query_events", descQueryEvents, queryEventsSchema), s.handler("query_events", s.handleQueryEvents))
	s.mcp.AddTool(s.tool("correct_event", descCorrectEvent, correctEventSchema), s.handler("correct_event", s.handleCorrectEvent))
	s.mcp.AddTool(s.tool("get_baby_profile", descBabyProfile, getBabyProfileSchema), s.handler("get_baby_profile", s.handleBabyProfile))
	s.mcp.AddTool(s.tool("assess_growth", descAssessGrowth, assessGrowthSchema), s.handler("assess_growth", s.handleAssessGrowth))
	s.mcp.AddTool(s.tool("get_growth_chart", descGrowthChart, getGrowthChartSchema), s.handler("get_growth_chart", s.handleGrowthChart))
	s.mcp.AddTool(s.tool("get_immunization_status", descImmunizationStatus, getImmunizationStatusSchema), s.handler("get_immunization_status", s.handleImmunizationStatus))
	s.mcp.AddTool(s.tool("record_milestone", descRecordMilestone, recordMilestoneSchema), s.handler("record_milestone", s.handleRecordMilestone))
	s.mcp.AddTool(s.tool("get_milestone_status", descMilestoneStatus, getMilestoneStatusSchema), s.handler("get_milestone_status", s.handleMilestoneStatus))
	s.mcp.AddTool(s.tool("record_checkup", descRecordCheckup, recordCheckupSchema), s.handler("record_checkup", s.handleRecordCheckup))
	s.mcp.AddTool(s.tool("get_checkup_status", descCheckupStatus, getCheckupStatusSchema), s.handler("get_checkup_status", s.handleCheckupStatus))
	s.mcp.AddTool(s.tool("get_due_timeline", descDueTimeline, getDueTimelineSchema), s.handler("get_due_timeline", s.handleDueTimeline))
	s.mcp.AddTool(s.tool("get_guidance", descGuidance, getGuidanceSchema), s.handler("get_guidance", s.handleGuidance))

	return s
}

// MCPServer exposes the underlying server (used by tests).
func (s *Server) MCPServer() *server.MCPServer { return s.mcp }

// Serve blocks serving MCP over stdin/stdout until the client disconnects.
func (s *Server) Serve() error {
	return server.ServeStdio(s.mcp,
		server.WithStdioContextFunc(func(ctx context.Context) context.Context { return ctx }))
}

func (s *Server) tool(name, description, schema string) mcp.Tool {
	return mcp.Tool{
		Name:           name,
		Description:    description,
		RawInputSchema: json.RawMessage(schema),
		Annotations: mcp.ToolAnnotation{
			ReadOnlyHint: mcp.ToBoolPtr(strings.HasPrefix(name, "get_") || name == "query_events" || name == "assess_growth"),
		},
	}
}

// ---------------------------------------------------------------------------
// Authentication
// ---------------------------------------------------------------------------

// caller is the verified context of one tool call.
type caller struct {
	actor    store.Actor
	envelope identity.Envelope
	now      time.Time
}

// authenticate verifies the signed envelope and resolves the parent. Every tool
// — including reads — passes through here, so an unknown sender in a family group
// gets no data at all.
func (s *Server) authenticate(ctx context.Context, req mcp.CallToolRequest) (*caller, *toolError) {
	if s.cfg.AuthMode == config.AuthModeLocal {
		return s.localCaller(ctx)
	}
	args := req.GetArguments()
	raw, has := args["_identity"]
	if !has || raw == nil {
		return nil, errUnauthenticated(
			"this tool needs the signed caller identity that a trusted gateway adapter injects; " +
				"no _identity was provided")
	}
	rawJSON, err := json.Marshal(raw)
	if err != nil {
		return nil, errUnauthenticated("_identity could not be read")
	}

	now := s.now()
	env, err := identity.Verify(s.cfg.IdentitySecret, rawJSON, now, s.cfg.IdentityMaxSkew)
	if err != nil {
		switch {
		case errors.Is(err, identity.ErrMissing):
			return nil, errUnauthenticated(err.Error())
		case errors.Is(err, identity.ErrExpired):
			return nil, errUnauthenticated("the caller identity has expired; retry the call (" + err.Error() + ")")
		case errors.Is(err, identity.ErrBadSignature), errors.Is(err, identity.ErrMalformed):
			return nil, errUnauthenticated("the caller identity could not be verified (" + err.Error() + ")")
		default:
			return nil, errInternal(err)
		}
	}

	parent, err := s.store.LookupParent(ctx, env.ActorWaID)
	switch {
	case errors.Is(err, store.ErrUnknownSender):
		return nil, &toolError{
			Code:    "unauthorized_sender",
			Message: "this WhatsApp sender is not an authorized parent for this baby's records.",
			Hint:    "Only the two configured parents can read or record. If this is a parent, ask the administrator to add their WhatsApp id to NEWBORN_PARENTS.",
		}
	case errors.Is(err, store.ErrInactive):
		return nil, &toolError{
			Code:    "unauthorized_sender",
			Message: "this parent's access has been deactivated.",
		}
	case err != nil:
		return nil, errInternal(err)
	}

	return &caller{
		actor: store.Actor{
			Parent:      parent,
			ChatID:      env.ChatID,
			ChatType:    env.ChatType,
			MessageID:   env.MessageID,
			DisplayName: env.ActorName,
		},
		envelope: env,
		now:      now,
	}, nil
}

// localCaller resolves the single trusted local operator (NEWBORN_AUTH_MODE=local).
// The stdio process is the trust boundary: no envelope is checked, the actor is
// the configured parent (or the first one), and there is no message id so the
// idempotency key is per-call rather than per-message.
func (s *Server) localCaller(ctx context.Context) (*caller, *toolError) {
	waID := s.cfg.LocalActor
	if waID == "" {
		if len(s.cfg.Parents) == 0 {
			return nil, errUnauthenticated("NEWBORN_AUTH_MODE=local has no parent in NEWBORN_PARENTS")
		}
		waID = s.cfg.Parents[0].WaID
	}
	parent, err := s.store.LookupParent(ctx, waID)
	if err != nil {
		if errors.Is(err, store.ErrUnknownSender) || errors.Is(err, store.ErrInactive) {
			return nil, &toolError{Code: "unauthorized_sender", Message: err.Error()}
		}
		return nil, errInternal(err)
	}
	return &caller{
		actor: store.Actor{
			Parent:   parent,
			ChatID:   "stdio",
			ChatType: "local",
		},
		now: s.now(),
	}, nil
}

// ---------------------------------------------------------------------------
// Responses
// ---------------------------------------------------------------------------

type toolError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Field   string `json:"field,omitempty"`
	Hint    string `json:"hint,omitempty"`
}

func errUnauthenticated(msg string) *toolError {
	return &toolError{Code: "unauthenticated", Message: msg}
}

func errInternal(err error) *toolError {
	return &toolError{Code: "internal", Message: "the tracker hit an internal error", Hint: err.Error()}
}

// toToolError maps domain/store errors onto stable codes.
func toToolError(err error) *toolError {
	if ve, ok := domain.AsValidationError(err); ok {
		return &toolError{Code: "invalid_argument", Message: ve.Message, Field: ve.Field}
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		return &toolError{Code: "not_found", Message: "no record matches that identifier."}
	case errors.Is(err, store.ErrConflict):
		return &toolError{Code: "conflict", Message: err.Error(),
			Hint: "Create the baby profile once (newborn-profile init / a profile tool call), then record events against it."}
	case errors.Is(err, store.ErrUnknownSender), errors.Is(err, store.ErrInactive):
		return &toolError{Code: "unauthorized_sender", Message: err.Error()}
	default:
		return errInternal(err)
	}
}

func okResult(data any) *mcp.CallToolResult {
	body := map[string]any{"ok": true, "data": data}
	text, err := json.Marshal(body)
	if err != nil {
		return failResult(&toolError{Code: "internal", Message: "could not encode response"})
	}
	return &mcp.CallToolResult{
		Content:           []mcp.Content{mcp.NewTextContent(string(text))},
		StructuredContent: body,
	}
}

func failResult(te *toolError) *mcp.CallToolResult {
	body := map[string]any{"ok": false, "error": te}
	text, err := json.Marshal(body)
	if err != nil {
		text = []byte(`{"ok":false,"error":{"code":"internal","message":"encoding failure"}}`)
	}
	return &mcp.CallToolResult{
		IsError:           true,
		Content:           []mcp.Content{mcp.NewTextContent(string(text))},
		StructuredContent: body,
	}
}

// handler adapts an authenticated tool body to the MCP handler signature.
func (s *Server) handler(name string,
	fn func(ctx context.Context, c *caller, req mcp.CallToolRequest) (any, *toolError),
) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		started := time.Now()
		c, te := s.authenticate(ctx, req)
		if te != nil {
			s.logf("mcp tool=%s outcome=denied code=%s dur_ms=%d", name, te.Code, time.Since(started).Milliseconds())
			return failResult(te), nil
		}
		data, te := fn(ctx, c, req)
		if te != nil {
			s.logf("mcp tool=%s outcome=error code=%s parent=%s chat_type=%s dur_ms=%d",
				name, te.Code, c.actor.Parent.ID, c.actor.ChatType, time.Since(started).Milliseconds())
			return failResult(te), nil
		}
		s.logf("mcp tool=%s outcome=ok parent=%s chat_type=%s dur_ms=%d",
			name, c.actor.Parent.ID, c.actor.ChatType, time.Since(started).Milliseconds())
		return okResult(data), nil
	}
}

// parseOccurredAt accepts RFC3339 with an offset, or local wall-clock forms in
// the household timezone.
func parseOccurredAt(raw string, loc *time.Location, now time.Time) (time.Time, *toolError) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return now, nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, nil
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02T15:04", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, raw, loc); err == nil {
			return t, nil
		}
	}
	for _, layout := range []string{"15:04:05", "15:04"} {
		if t, err := time.ParseInLocation(layout, raw, loc); err == nil {
			return time.Date(now.In(loc).Year(), now.In(loc).Month(), now.In(loc).Day(),
				t.Hour(), t.Minute(), t.Second(), 0, loc), nil
		}
	}
	return time.Time{}, &toolError{
		Code:    "invalid_argument",
		Field:   "occurred_at",
		Message: fmt.Sprintf("could not parse occurred_at %q", raw),
		Hint:    "use RFC3339 with offset (2026-11-22T03:10:00+07:00) or a local time like 2026-11-22T03:10, 2026-11-22 03:10, or 03:10 for today",
	}
}
