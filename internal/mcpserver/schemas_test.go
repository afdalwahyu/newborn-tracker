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

// Optional properties must accept an explicit JSON null as well as omission:
// the Go handlers decode both to a nil pointer (not recorded), but a client-side
// JSON Schema validator rejects null for a plain "type": "string" and with it the
// whole call (e.g. record_feeding with "breast_side": null). Required properties
// stay non-nullable so a missing value is still an error.
func TestOptionalPropertiesAreNullable(t *testing.T) {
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
		"get_immunization_status": getImmunizationStatusSchema,
		"record_milestone":        recordMilestoneSchema,
		"get_milestone_status":    getMilestoneStatusSchema,
		"record_checkup":          recordCheckupSchema,
		"get_checkup_status":      getCheckupStatusSchema,
		"get_due_timeline":        getDueTimelineSchema,
		"get_guidance":            getGuidanceSchema,
	}
	allowsNull := func(schema map[string]any) bool {
		switch ty := schema["type"].(type) {
		case []any:
			for _, part := range ty {
				if part == nil {
					return true
				}
			}
		}
		return false
	}
	for name, raw := range schemas {
		var v struct {
			Properties map[string]map[string]any `json:"properties"`
			Required   []string                  `json:"required"`
		}
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		required := map[string]bool{}
		for _, r := range v.Required {
			required[r] = true
		}
		for prop, schema := range v.Properties {
			if prop == "_identity" {
				continue
			}
			nullable := allowsNull(schema)
			switch {
			case required[prop] && nullable:
				t.Errorf("%s.%s is required but nullable", name, prop)
			case !required[prop] && !nullable:
				t.Errorf("%s.%s is optional but its schema rejects null", name, prop)
			}
			if enum, ok := schema["enum"].([]any); ok && !required[prop] {
				hasNull := false
				for _, e := range enum {
					if e == nil {
						hasNull = true
					}
				}
				if !hasNull {
					t.Errorf("%s.%s has an enum without null — an explicit null would still fail", name, prop)
				}
			}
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
