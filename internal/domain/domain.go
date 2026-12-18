// Package domain holds the tracker's vocabulary and the validation rules that
// guard it. Nothing here touches the database or the network, so every rule is
// unit-testable in isolation.
package domain

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Kind is the event kind.
type Kind string

const (
	KindFeeding      Kind = "feeding"
	KindDiaper       Kind = "diaper"
	KindMeasurement  Kind = "measurement"
	KindImmunization Kind = "immunization"
	KindMilestone    Kind = "milestone"
	KindCheckup      Kind = "checkup"
)

func (k Kind) Valid() bool {
	switch k {
	case KindFeeding, KindDiaper, KindMeasurement, KindImmunization, KindMilestone, KindCheckup:
		return true
	}
	return false
}

// FeedingMode describes how the feed was delivered.
type FeedingMode string

const (
	ModeBreastfeeding          FeedingMode = "breastfeeding"
	ModeBottle                 FeedingMode = "bottle"
	ModeBreastfeedingAndBottle FeedingMode = "breastfeeding_and_bottle"
)

func (m FeedingMode) Valid() bool {
	switch m {
	case ModeBreastfeeding, ModeBottle, ModeBreastfeedingAndBottle:
		return true
	}
	return false
}

// BreastSide is the side offered during a breastfeeding attempt.
type BreastSide string

const (
	SideLeft    BreastSide = "left"
	SideRight   BreastSide = "right"
	SideBoth    BreastSide = "both"
	SideUnknown BreastSide = "unknown"
)

func (s BreastSide) Valid() bool {
	switch s {
	case SideLeft, SideRight, SideBoth, SideUnknown:
		return true
	}
	return false
}

// TransferStatus records what was *observed* about milk transfer. It is never
// derived from duration, and it defaults to unknown.
type TransferStatus string

const (
	TransferEffective TransferStatus = "effective"
	TransferUncertain TransferStatus = "uncertain"
	TransferUnknown   TransferStatus = "unknown"
)

func (t TransferStatus) Valid() bool {
	switch t {
	case TransferEffective, TransferUncertain, TransferUnknown:
		return true
	}
	return false
}

// AmountKind is a supplementation / expressed-milk type.
type AmountKind string

const (
	AmountColostrum   AmountKind = "hand_expressed_colostrum"
	AmountExpressedBM AmountKind = "expressed_breast_milk"
	AmountFormula     AmountKind = "formula"
	AmountDonorMilk   AmountKind = "donor_milk"
)

func (a AmountKind) Valid() bool {
	switch a {
	case AmountColostrum, AmountExpressedBM, AmountFormula, AmountDonorMilk:
		return true
	}
	return false
}

// bottleOnly reports whether the amount kind implies a bottle/spoon feed rather
// than a direct breastfeed.
func (a AmountKind) bottleOnly() bool {
	return a == AmountExpressedBM || a == AmountFormula || a == AmountDonorMilk
}

// DiaperClass is the diaper result classification.
type DiaperClass string

const (
	DiaperWet          DiaperClass = "wet"
	DiaperMeconium     DiaperClass = "meconium"
	DiaperTransitional DiaperClass = "transitional"
	DiaperMixed        DiaperClass = "mixed"
	DiaperUnknown      DiaperClass = "unknown"
)

func (d DiaperClass) Valid() bool {
	switch d {
	case DiaperWet, DiaperMeconium, DiaperTransitional, DiaperMixed, DiaperUnknown:
		return true
	}
	return false
}

// IsStool reports whether the classification involves stool.
func (d DiaperClass) IsStool() bool {
	switch d {
	case DiaperMeconium, DiaperTransitional, DiaperMixed:
		return true
	}
	return false
}

// DeliveryMode for the baby profile.
type DeliveryMode string

const (
	DeliveryVaginal  DeliveryMode = "vaginal"
	DeliveryCesarean DeliveryMode = "cesarean"
	DeliveryAssisted DeliveryMode = "assisted"
	DeliveryUnknown  DeliveryMode = "unknown"
)

func (d DeliveryMode) Valid() bool {
	switch d {
	case DeliveryVaginal, DeliveryCesarean, DeliveryAssisted, DeliveryUnknown:
		return true
	}
	return false
}

// Sex is the child's sex as used by the WHO growth standards. "unknown" is an
// explicit recorded answer; NULL means not recorded at all. Growth z-scores
// cannot be computed without male or female.
type Sex string

const (
	SexMale    Sex = "male"
	SexFemale  Sex = "female"
	SexUnknown Sex = "unknown"
)

func (s Sex) Valid() bool {
	switch s {
	case SexMale, SexFemale, SexUnknown:
		return true
	}
	return false
}

// ---------------------------------------------------------------------------
// Errors
// ---------------------------------------------------------------------------

// MeasurementInput is one growth measurement (a visit or a home weighing).
// Each field is independently optional: NULL means "not measured", never zero
// and never a value carried over from an earlier visit. At least one is required.
type MeasurementInput struct {
	WeightG             *int
	LengthMM            *int
	HeadCircumferenceMM *int
	Note                string
}

// ValidateMeasurement rejects empty records, non-positive values and values
// outside a generous human range (the bounds are sanity limits, not growth
// percentiles — this tracker never judges whether a measurement is normal).
func ValidateMeasurement(in MeasurementInput) error {
	if in.WeightG == nil && in.LengthMM == nil && in.HeadCircumferenceMM == nil {
		return verr("weight_g", "required",
			"a measurement needs at least one of weight_g, length_mm or head_circumference_mm")
	}
	if in.WeightG != nil && (*in.WeightG < 300 || *in.WeightG > 30000) {
		return verr("weight_g", "out_of_range", "weight_g must be between 300 and 30000 grams")
	}
	if in.LengthMM != nil && (*in.LengthMM < 150 || *in.LengthMM > 1500) {
		return verr("length_mm", "out_of_range", "length_mm must be between 150 and 1500 millimetres")
	}
	if in.HeadCircumferenceMM != nil && (*in.HeadCircumferenceMM < 150 || *in.HeadCircumferenceMM > 700) {
		return verr("head_circumference_mm", "out_of_range",
			"head_circumference_mm must be between 150 and 700 millimetres")
	}
	return nil
}

// ValidationError is a field-scoped input error. MCP responses surface Code and
// Field so a caller can correct the call instead of guessing.
type ValidationError struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *ValidationError) Error() string {
	if e.Field == "" {
		return fmt.Sprintf("%s: %s", e.Code, e.Message)
	}
	return fmt.Sprintf("%s: %s (%s)", e.Field, e.Message, e.Code)
}

func verr(field, code, format string, args ...any) *ValidationError {
	return &ValidationError{Field: field, Code: code, Message: fmt.Sprintf(format, args...)}
}

// AsValidationError extracts a *ValidationError from err.
func AsValidationError(err error) (*ValidationError, bool) {
	var ve *ValidationError
	if errors.As(err, &ve) {
		return ve, true
	}
	return nil, false
}

// ---------------------------------------------------------------------------
// Feeding input
// ---------------------------------------------------------------------------

// AmountInput is one supplementation line. AmountML nil means "given, amount
// unknown"; 0 means "explicitly none taken".
type AmountInput struct {
	Kind     AmountKind
	AmountML *float64
	Notes    string
}

// FeedingInput is a validated-on-submit feeding record.
type FeedingInput struct {
	Mode            FeedingMode
	BreastSide      *BreastSide
	DurationMin     *int
	TransferStatus  TransferStatus
	LatchObserved   *bool
	SwallowObserved *bool
	Observations    string
	Amounts         []AmountInput
	Note            string
}

// NormalizeFeeding defaults unset fields and returns a cleaned copy.
func NormalizeFeeding(in FeedingInput) FeedingInput {
	out := in
	if out.TransferStatus == "" {
		out.TransferStatus = TransferUnknown
	}
	out.Observations = strings.TrimSpace(out.Observations)
	out.Note = strings.TrimSpace(out.Note)
	for i := range out.Amounts {
		out.Amounts[i].Notes = strings.TrimSpace(out.Amounts[i].Notes)
	}
	return out
}

// ValidateFeeding enforces the clinical-honesty rules:
//
//   - an "effective" transfer claim needs an explicit latch or swallow observation;
//   - a pure breastfeeding record cannot carry bottle amounts;
//   - duration is never treated as intake, so it is not required for a feed;
//   - amount_ml is either a real measurement or absent (unknown), never guessed.
func ValidateFeeding(in FeedingInput) error {
	if !in.Mode.Valid() {
		return verr("mode", "invalid_value",
			"mode must be one of breastfeeding, bottle, breastfeeding_and_bottle (got %q)", in.Mode)
	}
	if in.BreastSide != nil && !in.BreastSide.Valid() {
		return verr("breast_side", "invalid_value", "breast_side must be left, right, both or unknown")
	}
	if in.DurationMin != nil {
		if *in.DurationMin < 0 || *in.DurationMin > 240 {
			return verr("duration_min", "out_of_range", "duration_min must be between 0 and 240 minutes")
		}
	}
	if !in.TransferStatus.Valid() {
		return verr("transfer_status", "invalid_value",
			"transfer_status must be effective, uncertain or unknown")
	}

	if in.Mode == ModeBottle {
		if in.BreastSide != nil {
			return verr("breast_side", "not_applicable", "breast_side does not apply to a bottle feed")
		}
		if in.DurationMin != nil {
			return verr("duration_min", "not_applicable", "duration_min does not apply to a bottle feed")
		}
		if in.TransferStatus != TransferUnknown {
			return verr("transfer_status", "not_applicable",
				"transfer_status does not apply to a bottle feed; bottle feeds have a known amount or an unknown amount")
		}
		if in.LatchObserved != nil || in.SwallowObserved != nil {
			return verr("latch_observed", "not_applicable",
				"latch/swallow observations do not apply to a bottle feed")
		}
	}

	if in.TransferStatus == TransferEffective {
		latch := in.LatchObserved != nil && *in.LatchObserved
		swallow := in.SwallowObserved != nil && *in.SwallowObserved
		if !latch && !swallow {
			return verr("transfer_status", "observation_required",
				"transfer_status=effective requires an explicit latch_observed or swallow_observed=true observation; "+
					"duration alone is not evidence of milk transfer — use uncertain or unknown instead")
		}
	}

	seen := map[AmountKind]bool{}
	for i, a := range in.Amounts {
		field := fmt.Sprintf("amounts[%d]", i)
		if !a.Kind.Valid() {
			return verr(field+".kind", "invalid_value",
				"kind must be hand_expressed_colostrum, expressed_breast_milk, formula or donor_milk")
		}
		if seen[a.Kind] {
			return verr(field+".kind", "duplicate",
				"only one %s amount is allowed per feeding record", a.Kind)
		}
		seen[a.Kind] = true
		if a.AmountML != nil {
			v := *a.AmountML
			if v < 0 || v > 500 {
				return verr(field+".amount_ml", "out_of_range", "amount_ml must be between 0 and 500")
			}
			if v != float64(int64(v*10))/10 {
				return verr(field+".amount_ml", "invalid_value", "amount_ml supports at most one decimal place")
			}
		}
		if in.Mode == ModeBreastfeeding && a.Kind.bottleOnly() {
			return verr(field+".kind", "not_applicable",
				"%s cannot be recorded inside a pure breastfeeding record", a.Kind)
		}
	}
	return nil
}

// HasBottle reports whether the feed included any amount record.
func (in FeedingInput) HasBottle() bool { return len(in.Amounts) > 0 }

// SortedAmountKinds returns the amount kinds in canonical order (deterministic
// output for tests and diffs).
func SortedAmountKinds(amounts []AmountInput) []AmountKind {
	kinds := make([]AmountKind, 0, len(amounts))
	for _, a := range amounts {
		kinds = append(kinds, a.Kind)
	}
	sort.Slice(kinds, func(i, j int) bool { return kinds[i] < kinds[j] })
	return kinds
}

// ---------------------------------------------------------------------------
// Diaper input
// ---------------------------------------------------------------------------

// DiaperInput is a diaper record.
type DiaperInput struct {
	Classification DiaperClass
	Note           string
}

// ValidateDiaper requires an explicit classification; "unknown" is a legitimate
// recorded answer and is stored as such rather than guessed at.
func ValidateDiaper(in DiaperInput) error {
	if !in.Classification.Valid() {
		return verr("classification", "invalid_value",
			"classification must be one of wet, meconium, transitional, mixed, unknown")
	}
	return nil
}

// ---------------------------------------------------------------------------
// Immunization input
// ---------------------------------------------------------------------------

// ImmunizationInput is one recorded vaccination. dose_no is explicit, never
// inferred from order, and vaccine_code is a stable lowercase slug shared with
// the reference schedule (e.g. hepb, bcg, bopv, dpthbhibipv, pcv, rv, mr).
type ImmunizationInput struct {
	VaccineCode string
	DoseNo      int
	Facility    string
	BatchNo     string
	Route       string
	Site        string
	Provider    string
	Note        string
}

// NormalizeImmunization trims every free-text field and returns a cleaned copy.
// Blank optional fields become "", which the store maps to SQL NULL.
func NormalizeImmunization(in ImmunizationInput) ImmunizationInput {
	out := in
	out.VaccineCode = strings.ToLower(strings.TrimSpace(out.VaccineCode))
	out.Facility = strings.TrimSpace(out.Facility)
	out.BatchNo = strings.TrimSpace(out.BatchNo)
	out.Route = strings.TrimSpace(out.Route)
	out.Site = strings.TrimSpace(out.Site)
	out.Provider = strings.TrimSpace(out.Provider)
	out.Note = strings.TrimSpace(out.Note)
	return out
}

// ValidateImmunization requires a non-empty lowercase slug vaccine_code and a
// non-negative dose number. Facility, batch, route, site and provider are
// optional; when supplied they are trimmed and bounded to a sane length.
func ValidateImmunization(in ImmunizationInput) error {
	code := strings.TrimSpace(in.VaccineCode)
	if code == "" {
		return verr("vaccine_code", "required", "vaccine_code is required (e.g. hepb, bcg, bopv, dpthbhibipv, pcv, rv, mr)")
	}
	if len(code) > 40 {
		return verr("vaccine_code", "out_of_range", "vaccine_code must be at most 40 characters")
	}
	for _, r := range code {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' && r != '-' {
			return verr("vaccine_code", "invalid_value",
				"vaccine_code must be a lowercase slug (a-z, 0-9, _ or -), got %q", in.VaccineCode)
		}
	}
	if in.DoseNo < 0 {
		return verr("dose_no", "out_of_range", "dose_no must be 0 or greater (0 = birth dose such as HB-0)")
	}
	for _, txt := range []struct {
		field string
		val   string
	}{
		{"facility", in.Facility},
		{"batch_no", in.BatchNo},
		{"route", in.Route},
		{"site", in.Site},
		{"provider", in.Provider},
		{"note", in.Note},
	} {
		if len([]rune(strings.TrimSpace(txt.val))) > 500 {
			return verr(txt.field, "out_of_range", "%s must be at most 500 characters", txt.field)
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Milestone input
// ---------------------------------------------------------------------------

// MilestoneInput is one observed developmental milestone. milestone_code matches
// a ref_milestone row; observed_by is parent or clinician; achieved_at is the
// local date the parent says it happened (nil = noted today, never guessed).
type MilestoneInput struct {
	MilestoneCode string
	AchievedAt    *time.Time
	ObservedBy    string
	Note          string
}

// NormalizeMilestone trims free text and defaults observed_by to parent.
func NormalizeMilestone(in MilestoneInput) MilestoneInput {
	out := in
	out.MilestoneCode = strings.ToLower(strings.TrimSpace(out.MilestoneCode))
	out.ObservedBy = strings.ToLower(strings.TrimSpace(out.ObservedBy))
	if out.ObservedBy == "" {
		out.ObservedBy = "parent"
	}
	out.Note = strings.TrimSpace(out.Note)
	return out
}

// ValidateMilestone requires a reference milestone code and a known observer.
func ValidateMilestone(in MilestoneInput) error {
	code := strings.TrimSpace(in.MilestoneCode)
	if code == "" {
		return verr("milestone_code", "required", "milestone_code is required (e.g. cdc:02m:01 or kpsp:03m:01)")
	}
	if len(code) > 64 {
		return verr("milestone_code", "out_of_range", "milestone_code must be at most 64 characters")
	}
	for _, r := range code {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != ':' && r != '_' && r != '-' {
			return verr("milestone_code", "invalid_value",
				"milestone_code must be a lowercase code (a-z, 0-9, :, _ or -), got %q", in.MilestoneCode)
		}
	}
	if in.ObservedBy != "parent" && in.ObservedBy != "clinician" {
		return verr("observed_by", "invalid_value", "observed_by must be parent or clinician")
	}
	if len([]rune(strings.TrimSpace(in.Note))) > 500 {
		return verr("note", "out_of_range", "note must be at most 500 characters")
	}
	return nil
}

// ---------------------------------------------------------------------------
// Checkup input
// ---------------------------------------------------------------------------

// CheckupInput is one recorded checkup/scheduled item. checkup_code matches a
// ref_checkup row; the occurrence time travels in store.RecordOptions like
// every other timed event.
type CheckupInput struct {
	CheckupCode string
	Facility    string
	Note        string
}

// NormalizeCheckup trims free text and lowercases the code.
func NormalizeCheckup(in CheckupInput) CheckupInput {
	out := in
	out.CheckupCode = strings.ToLower(strings.TrimSpace(out.CheckupCode))
	out.Facility = strings.TrimSpace(out.Facility)
	out.Note = strings.TrimSpace(out.Note)
	return out
}

// ValidateCheckup requires a reference checkup code and bounds free text.
func ValidateCheckup(in CheckupInput) error {
	code := strings.TrimSpace(in.CheckupCode)
	if code == "" {
		return verr("checkup_code", "required", "checkup_code is required (e.g. kemenkes_kn1 or bf_2m)")
	}
	if len(code) > 64 {
		return verr("checkup_code", "out_of_range", "checkup_code must be at most 64 characters")
	}
	for _, r := range code {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' && r != '-' {
			return verr("checkup_code", "invalid_value",
				"checkup_code must be a lowercase slug (a-z, 0-9, _ or -), got %q", in.CheckupCode)
		}
	}
	for _, txt := range []struct {
		field string
		val   string
	}{
		{"facility", in.Facility},
		{"note", in.Note},
	} {
		if len([]rune(strings.TrimSpace(txt.val))) > 500 {
			return verr(txt.field, "out_of_range", "%s must be at most 500 characters", txt.field)
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Baby profile input
// ---------------------------------------------------------------------------

// BabyInput is the profile payload (create or patch).
type BabyInput struct {
	Name                *string
	BirthAt             *time.Time
	BirthWeightG        *int
	BirthLengthMM       *int
	HeadCircumferenceMM *int
	GestationalAgeDays  *int
	DeliveryMode        *DeliveryMode
	DeliveryNotes       *string
	Sex                 *Sex
	BloodType           *string
	BirthPlace          *string
	BirthHistory        *string
	MedicalHistory      *string
	FamilyHistory       *string
	Notes               *string
}

// ValidateBaby checks the fields that are present.
func ValidateBaby(in BabyInput) error {
	if in.Sex != nil && !in.Sex.Valid() {
		return verr("sex", "invalid_value", "sex must be male, female or unknown")
	}
	for _, txt := range []struct {
		field string
		val   *string
	}{
		{"delivery_notes", in.DeliveryNotes},
		{"blood_type", in.BloodType},
		{"birth_place", in.BirthPlace},
		{"birth_history", in.BirthHistory},
		{"medical_history", in.MedicalHistory},
		{"family_history", in.FamilyHistory},
		{"notes", in.Notes},
	} {
		if txt.val != nil && len([]rune(strings.TrimSpace(*txt.val))) > 2000 {
			return verr(txt.field, "out_of_range", "%s must be at most 2000 characters", txt.field)
		}
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" || len(name) > 80 {
			return verr("name", "invalid_value", "name must be 1-80 characters")
		}
	}
	if in.BirthAt != nil && in.BirthAt.IsZero() {
		return verr("birth_at", "invalid_value", "birth_at must be a real timestamp")
	}
	if in.BirthWeightG != nil && (*in.BirthWeightG <= 0 || *in.BirthWeightG > 8000) {
		return verr("birth_weight_g", "out_of_range", "birth_weight_g must be between 1 and 8000 grams")
	}
	if in.BirthLengthMM != nil && (*in.BirthLengthMM <= 0 || *in.BirthLengthMM > 700) {
		return verr("birth_length_mm", "out_of_range", "birth_length_mm must be between 1 and 700 mm")
	}
	if in.HeadCircumferenceMM != nil && (*in.HeadCircumferenceMM <= 0 || *in.HeadCircumferenceMM > 500) {
		return verr("head_circumference_mm", "out_of_range", "head_circumference_mm must be between 1 and 500 mm")
	}
	if in.GestationalAgeDays != nil && (*in.GestationalAgeDays < 140 || *in.GestationalAgeDays > 320) {
		return verr("gestational_age_days", "out_of_range",
			"gestational_age_days must be between 140 (20w0d) and 320 (45w5d)")
	}
	if in.DeliveryMode != nil && !in.DeliveryMode.Valid() {
		return verr("delivery_mode", "invalid_value",
			"delivery_mode must be vaginal, cesarean, assisted or unknown")
	}
	return nil
}
