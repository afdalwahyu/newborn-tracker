package mcpserver

import (
	"encoding/json"
	"testing"
)

// Every tool schema is hand-written JSON. A syntax error here does not fail
// loudly at build time: the MCP SDK marshals the tool list lazily, and a bad
// schema makes tools/list produce no response at all (the client just hangs).
// So the schemas get their own test.
func TestSchemasAreValidJSON(t *testing.T) {
	schemas := map[string]string{
		"record_feeding":          recordFeedingSchema,
		"record_diaper":           recordDiaperSchema,
		"record_measurement":      recordMeasurementSchema,
		"record_immunization":     recordImmunizationSchema,
		"get_daily_summary":       getDailySummarySchema,
		"query_events":            queryEventsSchema,
		"correct_event":           correctEventSchema,
		"get_baby_profile":        getBabyProfileSchema,
		"assess_growth":           assessGrowthSchema,
		"get_growth_chart":        getGrowthChartSchema,
		"get_immunization_status": getImmunizationStatusSchema,
		"record_milestone":        recordMilestoneSchema,
		"get_milestone_status":    getMilestoneStatusSchema,
		"record_checkup":          recordCheckupSchema,
		"get_checkup_status":      getCheckupStatusSchema,
		"get_due_timeline":        getDueTimelineSchema,
		"get_guidance":            getGuidanceSchema,
	}
	for name, raw := range schemas {
		var v any
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			t.Errorf("%s: invalid JSON schema: %v", name, err)
			continue
		}
		obj, ok := v.(map[string]any)
		if !ok {
			t.Errorf("%s: schema must be a JSON object", name)
			continue
		}
		if obj["type"] != "object" {
			t.Errorf("%s: schema type must be object, got %v", name, obj["type"])
		}
		if _, ok := obj["properties"].(map[string]any); !ok {
			t.Errorf("%s: schema must declare properties", name)
		}
	}
}

// The adapter injects _identity on every call; if it is not declared the SDK's
// schema validation rejects the call before the handler can explain itself.
func TestEverySchemaDeclaresIdentity(t *testing.T) {
	schemas := map[string]string{
		"record_feeding":          recordFeedingSchema,
		"record_diaper":           recordDiaperSchema,
		"record_measurement":      recordMeasurementSchema,
		"record_immunization":     recordImmunizationSchema,
		"get_daily_summary":       getDailySummarySchema,
		"query_events":            queryEventsSchema,
		"correct_event":           correctEventSchema,
		"get_baby_profile":        getBabyProfileSchema,
		"assess_growth":           assessGrowthSchema,
		"get_growth_chart":        getGrowthChartSchema,
		"get_immunization_status": getImmunizationStatusSchema,
		"record_milestone":        recordMilestoneSchema,
		"get_milestone_status":    getMilestoneStatusSchema,
		"record_checkup":          recordCheckupSchema,
		"get_checkup_status":      getCheckupStatusSchema,
		"get_due_timeline":        getDueTimelineSchema,
		"get_guidance":            getGuidanceSchema,
	}
	for name, raw := range schemas {
		var v struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, ok := v.Properties["_identity"]; !ok {
			t.Errorf("%s: _identity is not declared in properties", name)
		}
	}
}
