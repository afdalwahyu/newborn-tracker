package mcpserver_test

// End-to-end tests: they build the real binary, launch it as an MCP host does
// (`newborn mcp` over stdio) and speak MCP to it. Nothing is stubbed, so schema
// validation, authentication and SQLite all run for real.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"

	"github.com/afdalwahyu/newborn-tracker/internal/identity"
)

const testSecret = "e2e-secret-0123456789abcdef"

var (
	binaryPath string
	dbDir      string
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "newborn-e2e")
	if err != nil {
		panic(err)
	}
	dbDir = dir
	binaryPath = filepath.Join(dir, "newborn")

	build := exec.Command("go", "build", "-o", binaryPath, "github.com/afdalwahyu/newborn-tracker/cmd/newborn")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build failed: %v\n%s\n", err, out)
		os.Exit(1)
	}

	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// dbPathFor keeps every test on its own database so one test's records cannot
// change another test's counts.
func dbPathFor(t *testing.T) string {
	name := strings.NewReplacer("/", "_", " ", "_").Replace(t.Name())
	return filepath.Join(dbDir, name+".db")
}

func serverEnv(t *testing.T) []string {
	t.Helper()
	return append(os.Environ(),
		"NEWBORN_DB_PATH="+dbPathFor(t),
		"NEWBORN_TZ=Asia/Jakarta",
		"NEWBORN_IDENTITY_SECRET="+testSecret,
		"NEWBORN_IDENTITY_MAX_SKEW=5m",
		"NEWBORN_PARENTS="+`[{"wa_id":"628111@s.whatsapp.net","display_name":"Parent One","role":"father"},`+
			`{"wa_id":"628222@s.whatsapp.net","display_name":"Parent Two","role":"mother"}]`,
		"NEWBORN_LOG_LEVEL=error",
		"NEWBORN_PACK=",
	)
}

func newClient(t *testing.T) *client.Client {
	t.Helper()
	return newClientWithEnv(t, serverEnv(t))
}

func newClientWithEnv(t *testing.T, env []string) *client.Client {
	t.Helper()
	c, err := client.NewStdioMCPClient(binaryPath, env, "mcp")
	if err != nil {
		t.Fatalf("start client: %v", err)
	}
	t.Cleanup(func() { c.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := c.Initialize(ctx, mcp.InitializeRequest{
		Params: mcp.InitializeParams{
			// Negotiate the newest revision the SDK offers. Do not downgrade this to
			// mask a server-side bug: an earlier hang here was an invalid JSON tool
			// schema, not a protocol mismatch.
			ProtocolVersion: mcp.LATEST_PROTOCOL_VERSION,
			ClientInfo:      mcp.Implementation{Name: "e2e-test", Version: "0.0.1"},
		},
	}); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	return c
}

// seedProfile creates the baby profile the way an operator would, once.
func seedProfile(t *testing.T) {
	t.Helper()
	seedProfileWithEnv(t, serverEnv(t))
}

func seedProfileWithEnv(t *testing.T, env []string) {
	t.Helper()
	cmd := exec.Command(binaryPath, "profile", "init",
		"--name", "Alta",
		"--birth-at", "2026-11-18T21:40:00+07:00",
		"--birth-weight-g", "3100",
		"--birth-length-mm", "490",
		"--head-circumference-mm", "340",
		"--gestational-age", "38w3d",
		"--delivery-mode", "vaginal",
		"--sex", "male")
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("profile init: %v\n%s", err, out)
	}
}

func envelope(waID, name, chatID, chatType, messageID string) map[string]any {
	env := identity.SignEnvelope(testSecret, identity.Envelope{
		Version:   identity.EnvelopeVersion,
		ActorWaID: waID,
		ActorName: name,
		ChatID:    chatID,
		ChatType:  chatType,
		MessageID: messageID,
		IssuedAt:  time.Now().Unix(),
	})
	b, _ := json.Marshal(env)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}

func call(t *testing.T, c *client.Client, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := c.CallTool(ctx, mcp.CallToolRequest{
		Params: mcp.CallToolParams{Name: name, Arguments: args},
	})
	if err != nil {
		t.Fatalf("call %s: %v", name, err)
	}
	return res
}

func structured(t *testing.T, res *mcp.CallToolResult) map[string]any {
	t.Helper()
	var body map[string]any
	switch sc := res.StructuredContent.(type) {
	case map[string]any:
		body = sc
	default:
		raw, _ := json.Marshal(sc)
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatalf("structured content not usable: %v (%T)", err, res.StructuredContent)
		}
	}
	return body
}

func dataOf(t *testing.T, res *mcp.CallToolResult) map[string]any {
	t.Helper()
	body := structured(t, res)
	if res.IsError {
		t.Fatalf("expected success, got error: %v", body["error"])
	}
	data, ok := body["data"].(map[string]any)
	if !ok {
		t.Fatalf("missing data object: %#v", body)
	}
	return data
}

func errorOf(t *testing.T, res *mcp.CallToolResult) map[string]any {
	t.Helper()
	body := structured(t, res)
	if !res.IsError {
		t.Fatalf("expected an error result, got success: %#v", body)
	}
	e, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("missing error object: %#v", body)
	}
	return e
}

func TestToolsAreListedWithDescriptions(t *testing.T) {
	c := newClient(t)
	ctx := context.Background()
	list, err := c.ListTools(ctx, mcp.ListToolsRequest{})
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	want := []string{"record_feeding", "record_diaper", "record_measurement", "record_immunization",
		"record_milestone", "record_checkup", "get_daily_summary", "query_events", "correct_event",
		"get_baby_profile", "assess_growth", "get_immunization_status",
		"get_milestone_status", "get_checkup_status", "get_due_timeline", "get_guidance"}
	got := map[string]bool{}
	for _, tool := range list.Tools {
		got[tool.Name] = true
		if len(tool.Description) < 40 {
			t.Errorf("tool %s has a too-short description", tool.Name)
		}
	}
	for _, w := range want {
		if !got[w] {
			t.Errorf("missing tool %s", w)
		}
	}
	if len(list.Tools) != len(want) {
		t.Errorf("expected exactly %d tools, got %d", len(want), len(list.Tools))
	}
}

func TestCallWithoutIdentityIsRejected(t *testing.T) {
	seedProfile(t)
	c := newClient(t)
	res := call(t, c, "record_diaper", map[string]any{"classification": "wet"})
	if code := errorOf(t, res)["code"]; code != "unauthenticated" {
		t.Fatalf("expected unauthenticated, got %v", code)
	}
}

func TestForgedSignatureIsRejected(t *testing.T) {
	seedProfile(t)
	c := newClient(t)

	env := envelope("628111@s.whatsapp.net", "Parent One", "dm-1", "dm", "MSG-FORGE")
	env["sig"] = strings.Repeat("0", 64)

	res := call(t, c, "record_diaper", map[string]any{
		"classification": "wet",
		"_identity":      env,
	})
	if code := errorOf(t, res)["code"]; code != "unauthenticated" {
		t.Fatalf("expected unauthenticated for a forged signature, got %v", code)
	}
}

func TestUnknownSenderIsRejected(t *testing.T) {
	seedProfile(t)
	c := newClient(t)

	// Correctly signed by the shared secret, but the actor is not a parent —
	// e.g. another member of the family group.
	res := call(t, c, "record_diaper", map[string]any{
		"classification": "wet",
		"_identity":      envelope("628999@s.whatsapp.net", "Cousin", "120@g.us", "group", "MSG-X"),
	})
	e := errorOf(t, res)
	if e["code"] != "unauthorized_sender" {
		t.Fatalf("expected unauthorized_sender, got %v", e["code"])
	}
	if e["hint"] == nil {
		t.Fatal("expected a hint explaining how to authorize a parent")
	}
}

func TestReadToolsAlsoRequireIdentity(t *testing.T) {
	seedProfile(t)
	c := newClient(t)
	for _, tool := range []string{"get_baby_profile", "get_daily_summary", "query_events"} {
		res := call(t, c, tool, map[string]any{})
		if code := errorOf(t, res)["code"]; code != "unauthenticated" {
			t.Fatalf("%s without identity: expected unauthenticated, got %v", tool, code)
		}
	}
}

func TestFatherAndMotherShareRecordsWithAttribution(t *testing.T) {
	seedProfile(t)
	c := newClient(t)

	father := envelope("628111@s.whatsapp.net", "Parent One", "120@g.us", "group", "MSG-F1")
	feedArgs := map[string]any{
		"mode":             "breastfeeding",
		"breast_side":      "left",
		"duration_min":     12,
		"swallow_observed": true,
		"transfer_status":  "effective",
		"_identity":        father,
	}
	feed := call(t, c, "record_feeding", feedArgs)
	feedData := dataOf(t, feed)
	if dup, _ := feedData["duplicate"].(bool); dup {
		t.Fatal("first record flagged duplicate")
	}
	eventID, _ := feedData["event"].(map[string]any)["event_id"].(string)
	if eventID == "" {
		t.Fatal("no event id returned")
	}

	// The same WhatsApp message delivered twice — with the same content — must not
	// create a second record.
	again := dataOf(t, call(t, c, "record_feeding", feedArgs))
	if dup, _ := again["duplicate"].(bool); !dup {
		t.Fatal("replaying the same message created a second feeding")
	}

	mother := envelope("628222@s.whatsapp.net", "Parent Two", "120@g.us", "group", "MSG-M1")
	diaper := dataOf(t, call(t, c, "record_diaper", map[string]any{
		"classification": "wet", "_identity": mother,
	}))
	if got := diaper["event"].(map[string]any)["recorded_by"].(map[string]any)["display_name"]; got != "Parent Two" {
		t.Fatalf("diaper attributed to %v, want Parent Two", got)
	}

	// Both parents read the same day.
	today := time.Now().In(mustJakarta(t)).Format("2006-01-02")
	for _, who := range []map[string]any{father, mother} {
		sum := dataOf(t, call(t, c, "get_daily_summary", map[string]any{"date": today, "_identity": who}))
		feeding := sum["feeding"].(map[string]any)
		if feeding["attempts"].(float64) != 1 || feeding["effective_breastfeeding_sessions"].(float64) != 1 {
			t.Fatalf("feeding summary wrong: %#v", feeding)
		}
		diaperSummary := sum["diaper"].(map[string]any)
		if diaperSummary["wet"].(float64) != 1 {
			t.Fatalf("diaper summary wrong: %#v", diaperSummary)
		}
	}

	hist := dataOf(t, call(t, c, "query_events", map[string]any{
		"from_date": today, "to_date": today, "_identity": mother,
	}))
	if hist["total_matching"].(float64) != 2 {
		t.Fatalf("shared history should contain 2 events, got %v", hist["total_matching"])
	}
}

func TestEffectiveTransferWithoutObservationIsRejected(t *testing.T) {
	seedProfile(t)
	c := newClient(t)
	res := call(t, c, "record_feeding", map[string]any{
		"mode":            "breastfeeding",
		"duration_min":    20,
		"transfer_status": "effective",
		"_identity":       envelope("628111@s.whatsapp.net", "Parent One", "dm-1", "dm", "MSG-OBS"),
	})
	e := errorOf(t, res)
	if e["code"] != "invalid_argument" || e["field"] != "transfer_status" {
		t.Fatalf("expected invalid_argument on transfer_status, got %#v", e)
	}
	if !strings.Contains(e["message"].(string), "duration alone") {
		t.Fatalf("error should explain why: %v", e["message"])
	}
}

// An LLM often spells "not recorded" as an explicit JSON null. The handler must
// decode that exactly like an omitted field (nil = unrecorded), not as a value and
// not as an error: a record must never be lost to a trailing "breast_side": null.
func TestExplicitNullForOptionalFieldsIsTreatedAsOmitted(t *testing.T) {
	seedProfile(t)
	c := newClient(t)
	res := call(t, c, "record_feeding", map[string]any{
		"mode":            "breastfeeding",
		"breast_side":     nil,
		"duration_min":    nil,
		"transfer_status": nil,
		"latch_observed":  nil,
		"occurred_at":     nil,
		"note":            nil,
		"amounts":         nil,
		"_identity":       envelope("628111@s.whatsapp.net", "Parent One", "dm-1", "dm", "MSG-NULLS"),
	})
	data := dataOf(t, res)
	if dup, _ := data["duplicate"].(bool); dup {
		t.Fatal("first record flagged duplicate")
	}
	feeding, ok := data["event"].(map[string]any)["feeding"].(map[string]any)
	if !ok {
		t.Fatalf("event has no feeding payload: %#v", data)
	}
	for _, field := range []string{"breast_side", "duration_min", "latch_observed"} {
		if v, present := feeding[field]; present && v != nil {
			t.Errorf("%s = %v, want null (unrecorded)", field, v)
		}
	}
	if got := feeding["transfer_status"]; got != "unknown" {
		t.Errorf("transfer_status = %v, want unknown (the schema default)", got)
	}
}

func TestUnknownAmountStaysUnknownThroughSummary(t *testing.T) {
	seedProfile(t)
	c := newClient(t)
	today := time.Now().In(mustJakarta(t)).Format("2006-01-02")
	who := envelope("628111@s.whatsapp.net", "Parent One", "dm-1", "dm", "MSG-AMT")

	dataOf(t, call(t, c, "record_feeding", map[string]any{
		"mode": "bottle",
		"amounts": []any{map[string]any{
			"kind": "expressed_breast_milk", "amount_ml": nil,
		}},
		"_identity": who,
	}))

	sum := dataOf(t, call(t, c, "get_daily_summary", map[string]any{"date": today, "_identity": who}))
	feeding := sum["feeding"].(map[string]any)
	amounts := feeding["amounts"].(map[string]any)
	ebm := amounts["expressed_breast_milk"].(map[string]any)
	if ebm["unknown_amount_records"].(float64) != 1 {
		t.Fatalf("unknown amount not counted: %#v", ebm)
	}
	if ebm["known_total_ml"] != nil {
		t.Fatalf("unknown amount must not produce a total, got %v", ebm["known_total_ml"])
	}
	if feeding["supplement_known_total_ml"] != nil {
		t.Fatalf("no measured amount exists, yet a total was reported: %v", feeding["supplement_known_total_ml"])
	}
	dq := sum["data_quality"].(map[string]any)
	if dq["adequacy_assessment"] != "not_provided" {
		t.Fatalf("tracker must not assess adequacy: %v", dq["adequacy_assessment"])
	}
}

func TestCorrectionIsAuditable(t *testing.T) {
	seedProfile(t)
	c := newClient(t)
	who := envelope("628111@s.whatsapp.net", "Parent One", "120@g.us", "group", "MSG-COR1")

	created := dataOf(t, call(t, c, "record_feeding", map[string]any{
		"mode":      "bottle",
		"amounts":   []any{map[string]any{"kind": "formula", "amount_ml": 30}},
		"_identity": who,
	}))
	eventID := created["event"].(map[string]any)["event_id"].(string)

	corrector := envelope("628222@s.whatsapp.net", "Parent Two", "120@g.us", "group", "MSG-COR2")
	fixed := dataOf(t, call(t, c, "correct_event", map[string]any{
		"event_id": eventID,
		"reason":   "bottle was actually 45ml, I typed 30",
		"feeding": map[string]any{
			"mode":    "bottle",
			"amounts": []any{map[string]any{"kind": "formula", "amount_ml": 45}},
		},
		"_identity": corrector,
	}))
	event := fixed["event"].(map[string]any)
	if event["revision"].(float64) != 2 {
		t.Fatalf("expected revision 2, got %v", event["revision"])
	}
	amounts := event["feeding"].(map[string]any)["amounts"].([]any)
	if got := amounts[0].(map[string]any)["amount_ml"].(float64); got != 45 {
		t.Fatalf("amount not corrected: %v", got)
	}
	history := fixed["history"].([]any)
	if len(history) != 1 {
		t.Fatalf("expected 1 revision entry, got %d", len(history))
	}
	if history[0].(map[string]any)["changed_by_name"] != "Parent Two" {
		t.Fatalf("correction not attributed: %#v", history[0])
	}
}

func TestCorrectEventNestedPayloadValidation(t *testing.T) {
	seedProfile(t)
	c := newClient(t)
	who := envelope("628111@s.whatsapp.net", "Parent One", "dm-1", "dm", "MSG-CV1")
	idOf := func(data map[string]any) string {
		t.Helper()
		ev, ok := data["event"].(map[string]any)
		if !ok {
			t.Fatalf("missing event in %#v", data)
		}
		id, _ := ev["event_id"].(string)
		if id == "" {
			t.Fatalf("missing event_id in %#v", ev)
		}
		return id
	}

	fedID := idOf(dataOf(t, call(t, c, "record_feeding", map[string]any{
		"mode": "bottle", "_identity": who,
	})))
	diaID := idOf(dataOf(t, call(t, c, "record_diaper", map[string]any{
		"classification": "wet", "_identity": who,
	})))
	measID := idOf(dataOf(t, call(t, c, "record_measurement", map[string]any{
		"weight_g": 4500, "_identity": who,
	})))
	immID := idOf(dataOf(t, call(t, c, "record_immunization", map[string]any{
		"vaccine_code": "hepb", "dose_no": 0, "_identity": who,
	})))
	msID := idOf(dataOf(t, call(t, c, "record_milestone", map[string]any{
		"milestone_code": "cdc:02m:01", "_identity": who,
	})))
	chkID := idOf(dataOf(t, call(t, c, "record_checkup", map[string]any{
		"checkup_code": "kemenkes_kn1", "occurred_at": "2026-12-10 09:00", "_identity": who,
	})))

	cases := []struct {
		name    string
		eventID string
		key     string
		payload map[string]any
		field   string
	}{
		{"feeding", fedID, "feeding", map[string]any{"mode": "bogus"}, "mode"},
		{"diaper", diaID, "diaper", map[string]any{"classification": "bogus"}, "classification"},
		{"measurement", measID, "measurement", map[string]any{"note": "nothing measured"}, "weight_g"},
		{"immunization", immID, "immunization", map[string]any{"vaccine_code": "", "dose_no": 0}, "vaccine_code"},
		{"milestone", msID, "milestone", map[string]any{"milestone_code": "cdc:99m:99"}, "milestone_code"},
		{"checkup", chkID, "checkup", map[string]any{"checkup_code": "does_not_exist"}, "checkup_code"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := call(t, c, "correct_event", map[string]any{
				"event_id":  tc.eventID,
				"reason":    "verify nested payload validation",
				tc.key:      tc.payload,
				"_identity": envelope("628111@s.whatsapp.net", "Parent One", "dm-1", "dm", fmt.Sprintf("MSG-CV-%d", i+2)),
			})
			e := errorOf(t, res)
			if e["code"] != "invalid_argument" || e["field"] != tc.field {
				t.Errorf("%s bad payload = %#v, want invalid_argument/%s", tc.name, e, tc.field)
			}
		})
	}
}

func TestHistoricalQueryReturnsRealRows(t *testing.T) {
	seedProfile(t)
	c := newClient(t)
	who := envelope("628111@s.whatsapp.net", "Parent One", "dm-1", "dm", "MSG-H1")

	yesterday := time.Now().In(mustJakarta(t)).AddDate(0, 0, -1).Format("2006-01-02")
	dataOf(t, call(t, c, "record_feeding", map[string]any{
		"mode":        "bottle",
		"amounts":     []any{map[string]any{"kind": "donor_milk", "amount_ml": 20}},
		"occurred_at": yesterday + "T09:15",
		"_identity":   who,
	}))

	out := dataOf(t, call(t, c, "query_events", map[string]any{
		"from_date": yesterday, "to_date": yesterday, "kind": "feeding", "_identity": who,
	}))
	events := out["events"].([]any)
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}
	ev := events[0].(map[string]any)
	occurred := ev["occurred_at"].(string)
	if !strings.HasPrefix(occurred, yesterday+"T09:15") {
		t.Fatalf("occurrence time wrong: %s", occurred)
	}
	if ev["feeding"].(map[string]any)["mode"] != "bottle" {
		t.Fatalf("event detail missing: %#v", ev)
	}
}

func TestBabyProfileIsShared(t *testing.T) {
	seedProfile(t)
	c := newClient(t)
	for _, who := range []map[string]any{
		envelope("628111@s.whatsapp.net", "Parent One", "dm-1", "dm", "MSG-P1"),
		envelope("628222@s.whatsapp.net", "Parent Two", "dm-2", "dm", "MSG-P2"),
	} {
		out := dataOf(t, call(t, c, "get_baby_profile", map[string]any{"_identity": who}))
		profile := out["profile"].(map[string]any)
		if profile["baby_id"] == "" || profile["name"] != "Alta" {
			t.Fatalf("profile wrong: %#v", profile)
		}
		if profile["birth_weight_g"].(float64) != 3100 {
			t.Fatalf("birth weight wrong: %#v", profile["birth_weight_g"])
		}
		parents := out["authorized_parents"].([]any)
		if len(parents) != 2 {
			t.Fatalf("expected 2 authorized parents, got %d", len(parents))
		}
	}
}

func TestMeasurementRecordedAndCorrected(t *testing.T) {
	seedProfile(t)
	c := newClient(t)
	who := envelope("628111@s.whatsapp.net", "Parent One", "dm-1", "dm", "MSG-M1")

	created := dataOf(t, call(t, c, "record_measurement", map[string]any{
		"weight_g":    4320,
		"length_mm":   540,
		"occurred_at": "2026-11-21T10:00",
		"note":        "kontrol 1 bulan",
		"_identity":   who,
	}))
	ev := created["event"].(map[string]any)
	m := ev["measurement"].(map[string]any)
	if ev["kind"] != "measurement" || m["weight_g"].(float64) != 4320 || m["length_mm"].(float64) != 540 {
		t.Fatalf("measurement not stored: %#v", ev)
	}
	if m["head_circumference_mm"] != nil {
		t.Fatalf("unmeasured field must stay null, got %#v", m["head_circumference_mm"])
	}
	eventID := ev["event_id"].(string)

	// Omitting every measurement is rejected.
	res := call(t, c, "record_measurement", map[string]any{"note": "nothing measured", "_identity": who})
	if code := errorOf(t, res)["code"]; code != "invalid_argument" {
		t.Fatalf("expected invalid_argument, got %v", code)
	}

	// Correcting the weight keeps history and leaves length untouched.
	corr := dataOf(t, call(t, c, "correct_event", map[string]any{
		"event_id":    eventID,
		"reason":      "timbangan salah baca",
		"measurement": map[string]any{"weight_g": 4325, "length_mm": 540},
		"_identity":   envelope("628111@s.whatsapp.net", "Parent One", "dm-1", "dm", "MSG-M2"),
	}))
	rev := corr["event"].(map[string]any)
	if rev["revision"].(float64) != 2 {
		t.Fatalf("expected revision 2, got %v", rev["revision"])
	}
	if rev["measurement"].(map[string]any)["weight_g"].(float64) != 4325 {
		t.Fatalf("weight not corrected: %#v", rev["measurement"])
	}

	out := dataOf(t, call(t, c, "query_events", map[string]any{
		"from_date": "2026-11-21", "to_date": "2026-11-21", "kind": "measurement", "_identity": who,
	}))
	if len(out["events"].([]any)) != 1 {
		t.Fatalf("expected 1 measurement event, got %v", out["events"])
	}
}

func TestLocalAuthModeNeedsNoEnvelope(t *testing.T) {
	env := serverEnv(t)
	filtered := env[:0]
	for _, kv := range env {
		if strings.HasPrefix(kv, "NEWBORN_IDENTITY_SECRET=") || strings.HasPrefix(kv, "NEWBORN_AUTH_MODE=") {
			continue
		}
		filtered = append(filtered, kv)
	}
	env = append(filtered, "NEWBORN_AUTH_MODE=local")

	seedProfileWithEnv(t, env)
	c := newClientWithEnv(t, env)

	// No _identity at all: local mode resolves the first parent.
	dataOf(t, call(t, c, "record_diaper", map[string]any{"classification": "wet"}))

	out := dataOf(t, call(t, c, "get_baby_profile", map[string]any{}))
	if out["profile"].(map[string]any)["name"] != "Alta" {
		t.Fatalf("profile missing in local mode: %#v", out["profile"])
	}
	sum := dataOf(t, call(t, c, "get_daily_summary", map[string]any{}))
	if sum["diaper"].(map[string]any)["wet"].(float64) != 1 {
		t.Fatalf("expected 1 wet diaper today, got %#v", sum["diaper"])
	}
	events := dataOf(t, call(t, c, "query_events", map[string]any{}))["events"].([]any)
	if len(events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(events))
	}
	if events[0].(map[string]any)["recorded_by"].(map[string]any)["display_name"] != "Parent One" {
		t.Fatalf("local actor must be the first parent: %#v", events[0])
	}
}

// Immunization recording and schedule status work end to end: the write is
// idempotent, matched against the default Kemenkes schedule, and the status
// tool reports the given/next-due doses and the optional list.
func TestRecordImmunizationAndStatus(t *testing.T) {
	seedProfile(t)
	c := newClient(t)
	who := envelope("628111@s.whatsapp.net", "Parent One", "dm-1", "dm", "MSG-IMM1")

	args := map[string]any{
		"vaccine_code": "hepb",
		"dose_no":      0,
		"occurred_at":  "2026-12-10 09:00",
		"facility":     "Puskesmas Tebet",
		"batch_no":     "HB-123",
		"note":         "HB-0",
		"_identity":    who,
	}
	created := dataOf(t, call(t, c, "record_immunization", args))
	if dup, _ := created["duplicate"].(bool); dup {
		t.Fatal("first immunization flagged duplicate")
	}
	if created["matched"] != true || created["off_schedule"] != false {
		t.Fatalf("match flags wrong: %#v", created)
	}
	ev := created["event"].(map[string]any)
	if ev["kind"] != "immunization" {
		t.Fatalf("event kind = %v", ev["kind"])
	}
	im := ev["immunization"].(map[string]any)
	if im["vaccine_code"] != "hepb" || im["dose_no"].(float64) != 0 || im["off_schedule"] != false {
		t.Fatalf("immunization detail wrong: %#v", im)
	}
	if im["facility"] != "Puskesmas Tebet" || im["batch_no"] != "HB-123" {
		t.Errorf("facility/batch not stored: %#v", im)
	}

	again := dataOf(t, call(t, c, "record_immunization", args))
	if dup, _ := again["duplicate"].(bool); !dup {
		t.Fatal("identical retry created a second immunization")
	}

	status := dataOf(t, call(t, c, "get_immunization_status", map[string]any{
		"as_of": "2026-12-18", "_identity": who,
	}))
	if sched := status["schedule"].(map[string]any); sched["id"] != "kemenkes_2024_amended_2026" {
		t.Fatalf("default schedule = %v", sched["id"])
	}
	doses := status["doses"].([]any)
	statusByKey := map[string]string{}
	doseByKey := map[string]map[string]any{}
	for _, raw := range doses {
		d := raw.(map[string]any)
		key := d["vaccine_code"].(string) + "#" + strings.TrimSuffix(strings.TrimSuffix(
			jsonNumber(d["dose_no"]), ".0"), ".")
		statusByKey[key] = d["status"].(string)
		doseByKey[key] = d
	}
	if statusByKey["hepb#0"] != "given" {
		t.Errorf("hepb#0 status = %q, want given", statusByKey["hepb#0"])
	}
	if statusByKey["bcg#1"] != "due" {
		t.Errorf("bcg#1 status = %q, want due on 2026-12-18", statusByKey["bcg#1"])
	}
	if ai, ok := doseByKey["dpthbhibipv#1"]["applicable_if"].([]any); !ok || len(ai) != 1 || ai[0] != "hexavalent_available" {
		t.Errorf("dpthbhibipv#1 applicable_if = %v, want [hexavalent_available]", doseByKey["dpthbhibipv#1"]["applicable_if"])
	}
	if ai, ok := doseByKey["dpthib#4"]["applicable_if"].([]any); !ok || len(ai) != 1 || ai[0] != "hexavalent_fallback" {
		t.Errorf("dpthib#4 applicable_if = %v, want [hexavalent_fallback]", doseByKey["dpthib#4"]["applicable_if"])
	}
	if v, has := doseByKey["bcg#1"]["applicable_if"]; has {
		t.Errorf("untagged bcg#1 emitted applicable_if = %v", v)
	}
	if status["next_due_date"] != "2026-12-18" {
		t.Errorf("next_due_date = %v, want 2026-12-18", status["next_due_date"])
	}
	if opt, _ := status["optional"].([]any); len(opt) != 1 {
		t.Errorf("optional list = %v, want JE only", opt)
	}

	idai := dataOf(t, call(t, c, "get_immunization_status", map[string]any{
		"schedule_id": "idai_2027", "as_of": "2026-12-18", "_identity": who,
	}))
	if sched := idai["schedule"].(map[string]any); sched["id"] != "idai_2027" {
		t.Fatalf("IDAI schedule = %v", sched["id"])
	}
	if opt, _ := idai["optional"].([]any); len(opt) != 11 {
		t.Errorf("IDAI optional list = %d, want 11", len(opt))
	}

	bad := call(t, c, "get_immunization_status", map[string]any{
		"schedule_id": "does_not_exist", "_identity": who,
	})
	if code := errorOf(t, bad)["code"]; code != "not_found" {
		t.Errorf("unknown schedule error = %v, want not_found", code)
	}
}

func jsonNumber(v any) string {
	if f, ok := v.(float64); ok {
		return fmt.Sprintf("%.0f", f)
	}
	return fmt.Sprint(v)
}

func mustJakarta(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Asia/Jakarta")
	if err != nil {
		t.Fatalf("load tz: %v", err)
	}
	return loc
}

// Milestone, checkup and guidance tools work end to end: milestone record is
// idempotent and surfaces as observed, checkup record turns the row to done,
// and guidance cards are selected for the child's completed age.
func TestMilestoneCheckupGuidanceTools(t *testing.T) {
	seedProfile(t)
	c := newClient(t)
	who := envelope("628111@s.whatsapp.net", "Parent One", "dm-1", "dm", "MSG-MCP-P3")

	args := map[string]any{
		"milestone_code": "cdc:02m:01",
		"achieved_at":    "2026-12-10",
		"observed_by":    "parent",
		"note":           "does it at home",
		"_identity":      who,
	}
	created := dataOf(t, call(t, c, "record_milestone", args))
	if dup, _ := created["duplicate"].(bool); dup {
		t.Fatal("first milestone flagged duplicate")
	}
	ev := created["event"].(map[string]any)
	if ev["kind"] != "milestone" {
		t.Fatalf("event kind = %v", ev["kind"])
	}
	m := ev["milestone"].(map[string]any)
	if m["milestone_code"] != "cdc:02m:01" || m["observed_by"] != "parent" || m["achieved_at"] != "2026-12-10" {
		t.Fatalf("milestone detail wrong: %#v", m)
	}
	again := dataOf(t, call(t, c, "record_milestone", args))
	if dup, _ := again["duplicate"].(bool); !dup {
		t.Fatal("identical milestone retry created a second row")
	}

	// Default (active indonesia_default pack) milestone status is KPSP only:
	// the CDC observation recorded above is not part of the packet.
	status := dataOf(t, call(t, c, "get_milestone_status", map[string]any{
		"as_of": "2027-02-18", "_identity": who,
	}))
	if obs := status["counts"].(map[string]any)["observed"].(float64); obs != 0 {
		t.Errorf("default milestone pack picked up the CDC observation: %v", obs)
	}
	milestoneItems := status["items"].([]any)
	if len(milestoneItems) != 10 {
		t.Errorf("default milestone items = %d, want 10 (kpsp 3-month band)", len(milestoneItems))
	}
	for _, raw := range milestoneItems {
		if ss := raw.(map[string]any)["source_set"]; ss != "kpsp" {
			t.Errorf("default milestone pack leaked source_set %v", ss)
		}
	}

	// Explicit source=cdc (alias for cdc2022) surfaces the CDC observation.
	cdcStatus := dataOf(t, call(t, c, "get_milestone_status", map[string]any{
		"as_of": "2027-02-18", "source": "cdc", "_identity": who,
	}))
	foundObserved := false
	for _, raw := range cdcStatus["items"].([]any) {
		it := raw.(map[string]any)
		if it["source_set"] != "cdc2022" {
			t.Errorf("source=cdc leaked source_set %v", it["source_set"])
		}
		if it["code"] == "cdc:02m:01" {
			foundObserved = it["status"] == "observed"
			if it["text_orig"] == "" || it["text_id"] == nil {
				t.Errorf("CDC item missing original/translation: %#v", it)
			}
		}
	}
	if !foundObserved {
		t.Fatal("cdc:02m:01 not observed in source=cdc status")
	}

	// pack=all merges every seeded milestone source set.
	allStatus := dataOf(t, call(t, c, "get_milestone_status", map[string]any{
		"as_of": "2027-02-18", "pack": "all", "_identity": who,
	}))
	msSets := map[string]bool{}
	for _, raw := range allStatus["items"].([]any) {
		msSets[raw.(map[string]any)["source_set"].(string)] = true
	}
	if !msSets["cdc2022"] || !msSets["kpsp"] {
		t.Fatalf("pack=all milestone sets = %v, want cdc2022 and kpsp", msSets)
	}
	if obs := allStatus["counts"].(map[string]any)["observed"].(float64); obs < 1 {
		t.Errorf("pack=all observed = %v, want the CDC observation included", obs)
	}

	chkArgs := map[string]any{
		"checkup_code": "kemenkes_kn1",
		"occurred_at":  "2026-12-10 09:00",
		"facility":     "Puskesmas",
		"_identity":    who,
	}
	chk := dataOf(t, call(t, c, "record_checkup", chkArgs))
	chkEv := chk["event"].(map[string]any)
	if chkEv["kind"] != "checkup" || chkEv["checkup"].(map[string]any)["checkup_code"] != "kemenkes_kn1" {
		t.Fatalf("checkup detail wrong: %#v", chkEv)
	}

	// Default (active pack) checkup status is Buku KIA 2024 only.
	chkStatus := dataOf(t, call(t, c, "get_checkup_status", map[string]any{
		"as_of": "2026-12-18", "_identity": who,
	}))
	if rows := chkStatus["checkups"].([]any); len(rows) != 21 {
		t.Errorf("default checkup rows = %d, want 21 (buku_kia_2024)", len(rows))
	}
	foundDone := false
	chkByCode := map[string]map[string]any{}
	for _, raw := range chkStatus["checkups"].([]any) {
		row := raw.(map[string]any)
		chkByCode[row["code"].(string)] = row
		if row["source_set"] != "buku_kia_2024" {
			t.Errorf("default checkup pack leaked source_set %v (%v)", row["source_set"], row["code"])
		}
		if row["code"] == "kemenkes_kn1" {
			foundDone = row["status"] == "done"
			if row["window_start_at"] != "2026-11-19T03:40:00+07:00" || row["window_end_at"] != "2026-11-20T21:40:00+07:00" {
				t.Errorf("KN1 window instants = %v / %v", row["window_start_at"], row["window_end_at"])
			}
		}
	}
	if !foundDone {
		t.Fatal("kemenkes_kn1 not done after record")
	}
	if ai, ok := chkByCode["kemenkes_deworm_12m"]["applicable_if"].([]any); !ok || len(ai) != 1 || ai[0] != "district_prevalence" {
		t.Errorf("kemenkes_deworm_12m applicable_if = %v, want [district_prevalence]", chkByCode["kemenkes_deworm_12m"]["applicable_if"])
	}
	if v, has := chkByCode["kemenkes_kn1"]["applicable_if"]; has {
		t.Errorf("untagged kemenkes_kn1 emitted applicable_if = %v", v)
	}

	// pack=all includes Bright Futures rows and the tracker-convention windows.
	chkAll := dataOf(t, call(t, c, "get_checkup_status", map[string]any{
		"as_of": "2026-12-18", "pack": "all", "_identity": who,
	}))
	if rows := chkAll["checkups"].([]any); len(rows) != 36 {
		t.Errorf("pack=all checkup rows = %d, want 36", len(rows))
	}
	foundBF, foundBF35 := false, false
	for _, raw := range chkAll["checkups"].([]any) {
		row := raw.(map[string]any)
		if row["source_set"] == "bright_futures_2025" {
			foundBF = true
			if row["window_source"] != "tracker_convention" {
				t.Errorf("BF row %v window_source = %v", row["code"], row["window_source"])
			}
		}
		if row["code"] == "bf_3_5d" {
			foundBF35 = true
			if row["window_source"] != "tracker_convention" || row["due_date"] != "2026-11-21" || row["window_start"] != "2026-11-21" {
				t.Errorf("bf_3_5d = due %v window_start %v source %v, want 2026-11-21 tracker_convention",
					row["due_date"], row["window_start"], row["window_source"])
			}
			if _, has := row["window_start_at"]; has {
				t.Errorf("bf_3_5d emitted window_start_at = %v", row["window_start_at"])
			}
		}
	}
	if !foundBF || !foundBF35 {
		t.Fatalf("pack=all checkups missing Bright Futures rows: bf=%v bf_3_5d=%v", foundBF, foundBF35)
	}

	// Explicit source filter narrows to one source_set.
	bfStatus := dataOf(t, call(t, c, "get_checkup_status", map[string]any{
		"as_of": "2026-12-18", "source": "bright_futures_2025", "_identity": who,
	}))
	if rows := bfStatus["checkups"].([]any); len(rows) != 15 {
		t.Errorf("source=bright_futures_2025 rows = %d, want 15", len(rows))
	}
	for _, raw := range bfStatus["checkups"].([]any) {
		if ss := raw.(map[string]any)["source_set"]; ss != "bright_futures_2025" {
			t.Errorf("source=bright_futures_2025 leaked %v", ss)
		}
	}

	// At birth the next open item under the default Buku KIA pack is SHK
	// (KN1 was already recorded above); bf_3_5d becomes due on day 3 when the
	// merged pack is requested.
	birthStatus := dataOf(t, call(t, c, "get_checkup_status", map[string]any{
		"as_of": "2026-11-18", "_identity": who,
	}))
	if next, ok := birthStatus["next"].(map[string]any); !ok || next["code"] != "kemenkes_shk" || next["source_set"] != "buku_kia_2024" {
		t.Errorf("next at birth under default pack = %v, want kemenkes_shk (buku_kia_2024)", birthStatus["next"])
	}
	day3 := dataOf(t, call(t, c, "get_checkup_status", map[string]any{
		"as_of": "2026-11-21", "pack": "all", "_identity": who,
	}))
	bf35Found := false
	for _, raw := range day3["checkups"].([]any) {
		row := raw.(map[string]any)
		if row["code"] == "bf_3_5d" {
			bf35Found = true
			if row["status"] != "due" || row["window_source"] != "tracker_convention" {
				t.Errorf("bf_3_5d on day 3 = status %v source %v, want due/tracker_convention",
					row["status"], row["window_source"])
			}
		}
	}
	if !bf35Found {
		t.Fatal("bf_3_5d not in day-3 pack=all checkups")
	}

	// Guidance: default pack member is '*', so the same cards as pack=all.
	g := dataOf(t, call(t, c, "get_guidance", map[string]any{
		"as_of": "2026-12-18", "_identity": who,
	}))
	if g["age_months"].(float64) != 1 {
		t.Errorf("age_months = %v, want 1", g["age_months"])
	}
	sleepCards := 0
	gCards := map[float64]map[string]any{}
	for _, raw := range g["cards"].([]any) {
		card := raw.(map[string]any)
		gCards[card["id"].(float64)] = card
		if card["topic"] == "sleep" {
			sleepCards++
		}
		if card["source_ref"] == "" || card["source"].(map[string]any)["title"] == "" {
			t.Errorf("guidance card missing source line: %#v", card)
		}
	}
	if sleepCards != 2 {
		t.Errorf("sleep cards at 1 month = %d, want 2", sleepCards)
	}
	if ai, ok := gCards[11]["applicable_if"].([]any); !ok || len(ai) != 2 || ai[0] != "idai_only" || ai[1] != "prescriber_dependent" {
		t.Errorf("card 11 applicable_if = %v, want [idai_only prescriber_dependent]", gCards[11]["applicable_if"])
	}
	if v, has := gCards[1]["applicable_if"]; has {
		t.Errorf("untagged card 1 emitted applicable_if = %v", v)
	}

	// At 6 months the new IDAI iron card 13 appears alongside the AAP iron card.
	g6 := dataOf(t, call(t, c, "get_guidance", map[string]any{
		"as_of": "2027-05-18", "_identity": who,
	}))
	foundCard13 := false
	for _, raw := range g6["cards"].([]any) {
		card := raw.(map[string]any)
		if card["id"].(float64) != 13 {
			continue
		}
		foundCard13 = true
		if card["topic"] != "iron" || card["source"].(map[string]any)["id"] != "S_IDAI_IRON" {
			t.Errorf("card 13 topic/source = %v/%v", card["topic"], card["source"])
		}
		if ai, ok := card["applicable_if"].([]any); !ok || len(ai) != 2 || ai[0] != "idai_only" || ai[1] != "prescriber_dependent" {
			t.Errorf("card 13 applicable_if = %v, want [idai_only prescriber_dependent]", card["applicable_if"])
		}
		if card["conflict_note"] == nil || card["conflict_note"] == "" {
			t.Error("card 13 missing conflict_note")
		}
	}
	if !foundCard13 {
		t.Fatal("IDAI iron card 13 missing from get_guidance at 6 months")
	}
	gAll := dataOf(t, call(t, c, "get_guidance", map[string]any{
		"as_of": "2026-12-18", "pack": "all", "_identity": who,
	}))
	if len(gAll["cards"].([]any)) != len(g["cards"].([]any)) {
		t.Errorf("guidance pack=all cards = %d, default = %d; '*' should equal all",
			len(gAll["cards"].([]any)), len(g["cards"].([]any)))
	}

	// Explicit source narrows the guidance cards to that ref_source.
	gSleep := dataOf(t, call(t, c, "get_guidance", map[string]any{
		"as_of": "2026-12-18", "source": "S_AAP_SLEEP", "_identity": who,
	}))
	if cards := gSleep["cards"].([]any); len(cards) != 2 {
		t.Errorf("source=S_AAP_SLEEP cards = %d, want 2", len(cards))
	} else {
		for _, raw := range cards {
			card := raw.(map[string]any)
			if card["source"].(map[string]any)["id"] != "S_AAP_SLEEP" {
				t.Errorf("source=S_AAP_SLEEP leaked %v", card["source"])
			}
		}
	}
}

// Phase 3 argument validation and nested correction payloads at the MCP layer.
func TestPhase3ArgumentValidationAndCorrection(t *testing.T) {
	seedProfile(t)
	c := newClient(t)
	who := envelope("628111@s.whatsapp.net", "Parent One", "dm-1", "dm", "MSG-VAL1")

	// Bad achieved_at on record_milestone.
	res := call(t, c, "record_milestone", map[string]any{
		"milestone_code": "cdc:02m:01", "achieved_at": "not-a-date", "_identity": who,
	})
	if e := errorOf(t, res); e["code"] != "invalid_argument" || e["field"] != "achieved_at" {
		t.Errorf("bad achieved_at = %#v, want invalid_argument/achieved_at", e)
	}

	// Unknown milestone code.
	res = call(t, c, "record_milestone", map[string]any{
		"milestone_code": "cdc:99m:99", "_identity": who,
	})
	if e := errorOf(t, res); e["code"] != "invalid_argument" || e["field"] != "milestone_code" {
		t.Errorf("unknown milestone code = %#v, want invalid_argument/milestone_code", e)
	}

	// Bad source filter on get_milestone_status.
	res = call(t, c, "get_milestone_status", map[string]any{
		"source": "bogus", "_identity": who,
	})
	if e := errorOf(t, res); e["code"] != "invalid_argument" || e["field"] != "source" {
		t.Errorf("bad source = %#v, want invalid_argument/source", e)
	}

	// Valid source filter works and returns only that source set.
	kpsp := dataOf(t, call(t, c, "get_milestone_status", map[string]any{
		"source": "kpsp", "as_of": "2027-02-18", "_identity": who,
	}))
	items, _ := kpsp["items"].([]any)
	if len(items) == 0 {
		t.Fatal("kpsp status returned no items")
	}
	for _, raw := range items {
		if it := raw.(map[string]any); it["source_set"] != "kpsp" {
			t.Errorf("source=kpsp leaked item %v", it["code"])
		}
	}

	// Missing occurred_at on record_checkup.
	res = call(t, c, "record_checkup", map[string]any{
		"checkup_code": "kemenkes_kn1", "_identity": who,
	})
	if e := errorOf(t, res); e["code"] != "invalid_argument" || e["field"] != "occurred_at" {
		t.Errorf("missing occurred_at = %#v, want invalid_argument/occurred_at", e)
	}

	// Unknown checkup code.
	res = call(t, c, "record_checkup", map[string]any{
		"checkup_code": "does_not_exist", "occurred_at": "2026-12-10 09:00", "_identity": who,
	})
	if e := errorOf(t, res); e["code"] != "invalid_argument" || e["field"] != "checkup_code" {
		t.Errorf("unknown checkup code = %#v, want invalid_argument/checkup_code", e)
	}

	// Invalid as_of on the two read tools.
	for _, tool := range []string{"get_checkup_status", "get_guidance"} {
		res = call(t, c, tool, map[string]any{"as_of": "not-a-date", "_identity": who})
		if e := errorOf(t, res); e["code"] != "invalid_argument" || e["field"] != "as_of" {
			t.Errorf("%s bad as_of = %#v, want invalid_argument/as_of", tool, e)
		}
	}

	// Nested milestone correction payload.
	ms := dataOf(t, call(t, c, "record_milestone", map[string]any{
		"milestone_code": "cdc:02m:01", "achieved_at": "2026-12-10",
		"observed_by": "parent", "_identity": who,
	}))
	msID := ms["event"].(map[string]any)["event_id"].(string)
	msCorr := dataOf(t, call(t, c, "correct_event", map[string]any{
		"event_id": msID,
		"reason":   "observed by the clinician",
		"milestone": map[string]any{
			"milestone_code": "cdc:02m:01", "observed_by": "clinician", "achieved_at": "2026-12-09",
		},
		"_identity": envelope("628222@s.whatsapp.net", "Parent Two", "120@g.us", "group", "MSG-VAL2"),
	}))
	rev := msCorr["event"].(map[string]any)
	if rev["revision"].(float64) != 2 {
		t.Errorf("milestone correction revision = %v, want 2", rev["revision"])
	}
	detail := rev["milestone"].(map[string]any)
	if detail["observed_by"] != "clinician" || detail["achieved_at"] != "2026-12-09" {
		t.Errorf("milestone correction detail = %#v", detail)
	}

	// Nested checkup correction payload.
	chk := dataOf(t, call(t, c, "record_checkup", map[string]any{
		"checkup_code": "kemenkes_kn1", "occurred_at": "2026-12-10 09:00",
		"facility": "Puskesmas", "_identity": who,
	}))
	chkID := chk["event"].(map[string]any)["event_id"].(string)
	chkCorr := dataOf(t, call(t, c, "correct_event", map[string]any{
		"event_id": chkID,
		"reason":   "wrong facility",
		"checkup": map[string]any{
			"checkup_code": "kemenkes_kn1", "facility": "Klinik",
		},
		"_identity": envelope("628222@s.whatsapp.net", "Parent Two", "120@g.us", "group", "MSG-VAL3"),
	}))
	rev = chkCorr["event"].(map[string]any)
	if rev["revision"].(float64) != 2 {
		t.Errorf("checkup correction revision = %v, want 2", rev["revision"])
	}
	chkDetail := rev["checkup"].(map[string]any)
	if chkDetail["facility"] != "Klinik" {
		t.Errorf("checkup correction detail = %#v", chkDetail)
	}
}

// Growth assessment must work end to end for a profile with a recorded sex.
// The full growth chart is CLI/service-only and is covered at the service
// layer; the MCP surface exposes assess_growth only.
func TestAssessGrowth(t *testing.T) {
	env := serverEnv(t)
	seedProfileWithEnv(t, env)
	c := newClientWithEnv(t, env)

	res := call(t, c, "record_measurement", map[string]any{
		"weight_g": 4500, "length_mm": 550, "head_circumference_mm": 380,
		"occurred_at": "2026-12-10 09:00",
		"_identity":   envelope("628111@s.whatsapp.net", "Parent One", "dm-1", "dm", "MSG-GROW1"),
	})
	dataOf(t, res)

	data := dataOf(t, call(t, c, "assess_growth", map[string]any{
		"_identity": envelope("628111@s.whatsapp.net", "Parent One", "dm-1", "dm", "MSG-GROW2"),
	}))
	as, ok := data["assessment"].(map[string]any)
	if !ok {
		t.Fatalf("no assessment in %#v", data)
	}
	if as["sex"] != "male" {
		t.Errorf("assessment sex = %v, want male", as["sex"])
	}
	inds, _ := as["indicators"].([]any)
	if len(inds) != 5 {
		t.Fatalf("expected 5 indicators, got %d", len(inds))
	}
	foundWAZ := false
	for _, raw := range inds {
		ind := raw.(map[string]any)
		if ind["indicator"] == "weight_for_age" {
			foundWAZ = true
			if ind["z"] == nil {
				t.Errorf("weight_for_age has no z: %#v", ind)
			}
		}
	}
	if !foundWAZ {
		t.Fatal("weight_for_age missing")
	}
}

// get_due_timeline merges the three schedules into one date-ordered list for
// the active pack, with source provenance, limit handling, pack selection and
// milestone band folding.
func TestDueTimelineTool(t *testing.T) {
	seedProfile(t)
	c := newClient(t)
	who := envelope("628111@s.whatsapp.net", "Parent One", "dm-1", "dm", "MSG-DUE1")

	res := dataOf(t, call(t, c, "get_due_timeline", map[string]any{
		"as_of": "2026-12-19", "limit": 50, "_identity": who,
	}))
	items := res["items"].([]any)
	if len(items) == 0 {
		t.Fatal("default timeline returned no items")
	}
	domains := map[string]bool{}
	prevDue := ""
	hasCheckup := false
	for _, raw := range items {
		it := raw.(map[string]any)
		domain, _ := it["domain"].(string)
		domains[domain] = true
		due, _ := it["due_date"].(string)
		if len(due) != 10 {
			t.Errorf("item %v due_date = %q, want YYYY-MM-DD", it["code"], due)
		}
		if prevDue != "" && due < prevDue {
			t.Errorf("timeline not sorted by due_date: %q after %q", due, prevDue)
		}
		prevDue = due
		if it["code"] == "" || it["title"] == "" || it["status"] == "" ||
			it["status_text"] == "" || it["status_text_id"] == "" {
			t.Errorf("item missing descriptive fields: %#v", it)
		}
		src, ok := it["source"].(map[string]any)
		if !ok || src["id"] == "" || src["title"] == "" {
			t.Errorf("item %v missing source provenance: %#v", it["code"], it["source"])
		}
		if it["source_ref"] == "" {
			t.Errorf("item %v missing source_ref", it["code"])
		}
		if domain == "checkup" {
			hasCheckup = true
			code := it["code"].(string)
			if strings.HasPrefix(code, "bf_") || src["id"] == "S_BF2025" {
				t.Errorf("default pack timeline leaked Bright Futures checkup %s (%v)", code, src["id"])
			}
			if src["id"] != "S_KIA2024" && src["id"] != "S_KPSP" {
				t.Errorf("default pack checkup %s source = %v, want S_KIA2024 or the KPSP screening row S_KPSP", code, src["id"])
			}
		}
	}
	if len(domains) < 2 {
		t.Errorf("default timeline domains = %v, want at least two (checkup + immunization)", domains)
	}
	if !hasCheckup {
		t.Error("default timeline has no checkup rows")
	}
	next, ok := res["next"].(map[string]any)
	if !ok {
		t.Fatalf("timeline missing next: %#v", res)
	}
	switch next["status"] {
	case "due", "overdue", "window_open", "upcoming":
	default:
		t.Errorf("next status = %v, want due/overdue/window_open/upcoming", next["status"])
	}
	if res["as_of"] != "2026-12-19" {
		t.Errorf("as_of = %v, want 2026-12-19", res["as_of"])
	}
	if len(res["notes"].([]any)) == 0 || len(res["notes_id"].([]any)) != len(res["notes"].([]any)) {
		t.Errorf("notes/notes_id missing or mismatched: %v / %v", res["notes"], res["notes_id"])
	}

	// A recently closed checkup window with no record is included and labelled;
	// the same row drops out once its window end is older than the 14-day window.
	for _, raw := range items {
		if code, _ := raw.(map[string]any)["code"].(string); code == "kemenkes_kn1" {
			t.Error("stale not_recorded kemenkes_kn1 (window ended 2026-11-20) is still on the 2026-12-19 timeline")
		}
	}
	recent := dataOf(t, call(t, c, "get_due_timeline", map[string]any{
		"as_of": "2026-11-25", "limit": 100, "_identity": who,
	}))
	foundRecent := false
	for _, raw := range recent["items"].([]any) {
		it := raw.(map[string]any)
		if it["code"] == "kemenkes_kn1" {
			foundRecent = it["status"] == "not_recorded" && it["status_text_id"] != ""
		}
	}
	if !foundRecent {
		t.Error("recently closed kemenkes_kn1 was not included as not_recorded on 2026-11-25")
	}

	// limit truncates items but Next stays the same, computed from the full list.
	limited := dataOf(t, call(t, c, "get_due_timeline", map[string]any{
		"as_of": "2026-12-19", "limit": 2, "_identity": who,
	}))
	if got := len(limited["items"].([]any)); got != 2 {
		t.Errorf("limit=2 items = %d", got)
	}
	limNext, ok := limited["next"].(map[string]any)
	if !ok || limNext["code"] != next["code"] {
		t.Errorf("next with limit=2 = %v, want same as full-list next %v", limited["next"], next["code"])
	}

	// pack=all merges Bright Futures checkup rows on top of Buku KIA.
	all := dataOf(t, call(t, c, "get_due_timeline", map[string]any{
		"as_of": "2026-12-19", "pack": "all", "limit": 200, "_identity": who,
	}))
	foundBF := false
	for _, raw := range all["items"].([]any) {
		it := raw.(map[string]any)
		if it["domain"] != "checkup" {
			continue
		}
		code, _ := it["code"].(string)
		src, _ := it["source"].(map[string]any)
		if strings.HasPrefix(code, "bf_") && src["id"] == "S_BF2025" {
			foundBF = true
		}
	}
	if !foundBF {
		t.Error("pack=all timeline did not include a Bright Futures (bf_*) checkup row")
	}

	// At 3 months the KPSP 3-month band is one milestone row with pending_items
	// and S_KPSP provenance (never one row per item).
	ms := dataOf(t, call(t, c, "get_due_timeline", map[string]any{
		"as_of": "2027-02-18", "limit": 100, "_identity": who,
	}))
	foundBand := false
	for _, raw := range ms["items"].([]any) {
		it := raw.(map[string]any)
		if it["domain"] == "milestone" {
			if it["code"] != "kpsp:03m" {
				t.Errorf("unexpected milestone band row %v at 3 months", it["code"])
				continue
			}
			foundBand = true
			if it["status"] != "due" {
				t.Errorf("kpsp:03m status = %v, want due", it["status"])
			}
			if pending, _ := it["pending_items"].(float64); pending < 1 {
				t.Errorf("kpsp:03m pending_items = %v, want >= 1", it["pending_items"])
			}
			src, _ := it["source"].(map[string]any)
			if src["id"] != "S_KPSP" {
				t.Errorf("kpsp:03m source = %v, want S_KPSP", src["id"])
			}
		}
	}
	if !foundBand {
		t.Error("3-month timeline has no kpsp:03m band row")
	}

	// Unknown pack is invalid_argument/pack listing the valid ids.
	e := errorOf(t, call(t, c, "get_due_timeline", map[string]any{
		"as_of": "2026-12-19", "pack": "does_not_exist", "_identity": who,
	}))
	if e["code"] != "invalid_argument" || e["field"] != "pack" {
		t.Errorf("unknown pack = %#v, want invalid_argument/pack", e)
	}
	if msg, _ := e["message"].(string); !strings.Contains(msg, "does_not_exist") || !strings.Contains(msg, "indonesia_default") {
		t.Errorf("unknown pack message = %q, want requested pack and valid ids", msg)
	}
}

// Reference pack selection is first-class on all four status tools: omitted
// returns the active pack only, pack=all reproduces the merged output, an
// explicit source/schedule wins over pack, and unknown values are rejected as
// invalid_argument with the valid values listed.
func TestReferencePacksAcrossStatusTools(t *testing.T) {
	seedProfile(t)
	c := newClient(t)
	who := envelope("628111@s.whatsapp.net", "Parent One", "dm-1", "dm", "MSG-PACK1")
	asOf := "2026-12-18"

	// Omitted pack = active indonesia_default per tool.
	ms := dataOf(t, call(t, c, "get_milestone_status", map[string]any{
		"as_of": "2027-02-18", "_identity": who,
	}))
	if len(ms["items"].([]any)) == 0 {
		t.Fatal("default milestone pack returned no items at 3 months")
	}
	for _, raw := range ms["items"].([]any) {
		if ss := raw.(map[string]any)["source_set"]; ss != "kpsp" {
			t.Fatalf("default milestone pack leaked source_set %v", ss)
		}
	}
	ck := dataOf(t, call(t, c, "get_checkup_status", map[string]any{
		"as_of": asOf, "_identity": who,
	}))
	for _, raw := range ck["checkups"].([]any) {
		if ss := raw.(map[string]any)["source_set"]; ss != "buku_kia_2024" {
			t.Fatalf("default checkup pack leaked source_set %v", ss)
		}
	}
	imm := dataOf(t, call(t, c, "get_immunization_status", map[string]any{
		"as_of": asOf, "_identity": who,
	}))
	if sched := imm["schedule"].(map[string]any); sched["id"] != "kemenkes_2024_amended_2026" {
		t.Fatalf("default immunization schedule = %v", sched["id"])
	}
	g := dataOf(t, call(t, c, "get_guidance", map[string]any{
		"as_of": asOf, "_identity": who,
	}))
	if len(g["cards"].([]any)) != 5 {
		t.Fatalf("default guidance cards at 1 month = %d, want 5", len(g["cards"].([]any)))
	}

	// pack=all merges every seeded source (guidance '*' already is every source).
	msAll := dataOf(t, call(t, c, "get_milestone_status", map[string]any{
		"as_of": "2027-02-18", "pack": "all", "_identity": who,
	}))
	msSets := map[string]bool{}
	for _, raw := range msAll["items"].([]any) {
		msSets[raw.(map[string]any)["source_set"].(string)] = true
	}
	if !msSets["cdc2022"] || !msSets["kpsp"] {
		t.Fatalf("pack=all milestone sets = %v, want cdc2022 and kpsp", msSets)
	}
	ckAll := dataOf(t, call(t, c, "get_checkup_status", map[string]any{
		"as_of": asOf, "pack": "all", "_identity": who,
	}))
	ckSets := map[string]bool{}
	for _, raw := range ckAll["checkups"].([]any) {
		ckSets[raw.(map[string]any)["source_set"].(string)] = true
	}
	if !ckSets["buku_kia_2024"] || !ckSets["bright_futures_2025"] {
		t.Fatalf("pack=all checkup sets = %v, want buku_kia_2024 and bright_futures_2025", ckSets)
	}
	immAll := dataOf(t, call(t, c, "get_immunization_status", map[string]any{
		"as_of": asOf, "pack": "all", "_identity": who,
	}))
	if sched := immAll["schedule"].(map[string]any); sched["id"] != "kemenkes_2024_amended_2026" {
		t.Fatalf("pack=all immunization schedule = %v, want the default kemenkes_2024_amended_2026", sched["id"])
	}

	// Explicit domain arguments win over pack.
	msExplicit := dataOf(t, call(t, c, "get_milestone_status", map[string]any{
		"as_of": "2027-02-18", "pack": "all", "source": "kpsp", "_identity": who,
	}))
	if len(msExplicit["items"].([]any)) == 0 {
		t.Fatal("explicit source=kpsp over pack returned no items")
	}
	for _, raw := range msExplicit["items"].([]any) {
		if ss := raw.(map[string]any)["source_set"]; ss != "kpsp" {
			t.Fatalf("explicit source over pack leaked %v", ss)
		}
	}
	ckExplicit := dataOf(t, call(t, c, "get_checkup_status", map[string]any{
		"as_of": asOf, "pack": "all", "source": "buku_kia_2024", "_identity": who,
	}))
	for _, raw := range ckExplicit["checkups"].([]any) {
		if ss := raw.(map[string]any)["source_set"]; ss != "buku_kia_2024" {
			t.Fatalf("explicit checkup source over pack leaked %v", ss)
		}
	}
	gExplicit := dataOf(t, call(t, c, "get_guidance", map[string]any{
		"as_of": asOf, "pack": "all", "source": "S_WHO_IYCF", "_identity": who,
	}))
	for _, raw := range gExplicit["cards"].([]any) {
		if id := raw.(map[string]any)["source"].(map[string]any)["id"]; id != "S_WHO_IYCF" {
			t.Fatalf("explicit guidance source over pack leaked %v", id)
		}
	}
	immExplicit := dataOf(t, call(t, c, "get_immunization_status", map[string]any{
		"as_of": asOf, "pack": "all", "schedule_id": "idai_2027", "_identity": who,
	}))
	if sched := immExplicit["schedule"].(map[string]any); sched["id"] != "idai_2027" {
		t.Fatalf("explicit schedule over pack = %v, want idai_2027", sched["id"])
	}

	// Unknown pack is invalid_argument on every status tool.
	for _, tool := range []string{"get_immunization_status", "get_milestone_status", "get_checkup_status", "get_guidance"} {
		res := call(t, c, tool, map[string]any{"pack": "does_not_exist", "_identity": who})
		e := errorOf(t, res)
		if e["code"] != "invalid_argument" || e["field"] != "pack" {
			t.Errorf("%s unknown pack = %#v, want invalid_argument/pack", tool, e)
			continue
		}
		msg, _ := e["message"].(string)
		if !strings.Contains(msg, "does_not_exist") || !strings.Contains(msg, "indonesia_default") {
			t.Errorf("%s unknown pack message = %q, want the requested pack and valid ids", tool, msg)
		}
	}

	// Unknown source is invalid_argument with the valid values listed.
	for _, tc := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"get_milestone_status", map[string]any{"source": "bogus"}, "cdc2022"},
		{"get_checkup_status", map[string]any{"source": "bogus"}, "bright_futures_2025"},
		{"get_guidance", map[string]any{"source": "S_BOGUS"}, "S_WHO_IYCF"},
	} {
		tc.args["_identity"] = who
		e := errorOf(t, call(t, c, tc.tool, tc.args))
		if e["code"] != "invalid_argument" || e["field"] != "source" {
			t.Errorf("%s bad source = %#v, want invalid_argument/source", tc.tool, e)
			continue
		}
		if msg, _ := e["message"].(string); !strings.Contains(msg, tc.want) {
			t.Errorf("%s bad source message = %q, want it to list %s", tc.tool, msg, tc.want)
		}
	}
}

// NEWBORN_PACK selects the active pack; a bad value fails clearly on an
// omitted-pack call instead of silently merging every source.
func TestReferencePackEnvSelectsActivePack(t *testing.T) {
	env := append(serverEnv(t), "NEWBORN_PACK=does_not_exist")
	seedProfileWithEnv(t, env)
	c := newClientWithEnv(t, env)
	who := envelope("628111@s.whatsapp.net", "Parent One", "dm-1", "dm", "MSG-PACKENV")

	e := errorOf(t, call(t, c, "get_milestone_status", map[string]any{"_identity": who}))
	if e["code"] != "invalid_argument" || e["field"] != "pack" {
		t.Fatalf("omitted pack with NEWBORN_PACK=does_not_exist = %#v, want invalid_argument/pack", e)
	}
	if msg, _ := e["message"].(string); !strings.Contains(msg, "does_not_exist") {
		t.Errorf("message = %q, want it to name the bad pack", msg)
	}

	// An explicit source still works even when the configured pack is broken.
	kpsp := dataOf(t, call(t, c, "get_milestone_status", map[string]any{
		"source": "kpsp", "as_of": "2027-02-18", "_identity": who,
	}))
	if len(kpsp["items"].([]any)) != 10 {
		t.Errorf("explicit source with bad configured pack returned %d items, want 10", len(kpsp["items"].([]any)))
	}
}
