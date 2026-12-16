package domain

import (
	"testing"
)

func ptr[T any](v T) *T { return &v }

func TestValidateFeedingRejectsEffectiveTransferWithoutObservation(t *testing.T) {
	err := ValidateFeeding(NormalizeFeeding(FeedingInput{
		Mode:           ModeBreastfeeding,
		DurationMin:    ptr(20),
		TransferStatus: TransferEffective,
	}))
	if err == nil {
		t.Fatal("expected an error: duration is not evidence of transfer")
	}
	ve, ok := AsValidationError(err)
	if !ok || ve.Code != "observation_required" {
		t.Fatalf("expected observation_required, got %#v", err)
	}
}

func TestValidateFeedingAcceptsEffectiveWithObservation(t *testing.T) {
	err := ValidateFeeding(NormalizeFeeding(FeedingInput{
		Mode:            ModeBreastfeeding,
		DurationMin:     ptr(20),
		TransferStatus:  TransferEffective,
		SwallowObserved: ptr(true),
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateFeedingDefaultsToUnknownTransfer(t *testing.T) {
	in := NormalizeFeeding(FeedingInput{Mode: ModeBreastfeeding})
	if in.TransferStatus != TransferUnknown {
		t.Fatalf("expected default transfer unknown, got %q", in.TransferStatus)
	}
	if err := ValidateFeeding(in); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateFeedingBottleRejectsBreastFields(t *testing.T) {
	err := ValidateFeeding(NormalizeFeeding(FeedingInput{
		Mode:       ModeBottle,
		BreastSide: ptr(SideLeft),
	}))
	if err == nil {
		t.Fatal("expected error for breast_side on a bottle feed")
	}
}

func TestValidateFeedingPureBreastfeedCannotCarryBottleAmounts(t *testing.T) {
	err := ValidateFeeding(NormalizeFeeding(FeedingInput{
		Mode:    ModeBreastfeeding,
		Amounts: []AmountInput{{Kind: AmountFormula, AmountML: ptr(30.0)}},
	}))
	if err == nil {
		t.Fatal("expected error for formula inside a pure breastfeeding record")
	}
}

func TestValidateFeedingAllowsColostrumWithBreastfeeding(t *testing.T) {
	err := ValidateFeeding(NormalizeFeeding(FeedingInput{
		Mode:    ModeBreastfeeding,
		Amounts: []AmountInput{{Kind: AmountColostrum, AmountML: nil}},
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateFeedingDuplicateAmountKind(t *testing.T) {
	err := ValidateFeeding(NormalizeFeeding(FeedingInput{
		Mode: ModeBottle,
		Amounts: []AmountInput{
			{Kind: AmountFormula, AmountML: ptr(30.0)},
			{Kind: AmountFormula, AmountML: ptr(20.0)},
		},
	}))
	if err == nil {
		t.Fatal("expected duplicate kind error")
	}
}

func TestValidateFeedingAmountBounds(t *testing.T) {
	err := ValidateFeeding(NormalizeFeeding(FeedingInput{
		Mode:    ModeBottle,
		Amounts: []AmountInput{{Kind: AmountFormula, AmountML: ptr(501.0)}},
	}))
	if err == nil {
		t.Fatal("expected out_of_range for 501ml")
	}
	if err := ValidateFeeding(NormalizeFeeding(FeedingInput{
		Mode:    ModeBottle,
		Amounts: []AmountInput{{Kind: AmountFormula, AmountML: ptr(0.0)}},
	})); err != nil {
		t.Fatalf("0ml is a legitimate 'none taken' value: %v", err)
	}
}

func TestValidateEatingDurationBounds(t *testing.T) {
	err := ValidateFeeding(NormalizeFeeding(FeedingInput{Mode: ModeBreastfeeding, DurationMin: ptr(241)}))
	if err == nil {
		t.Fatal("expected out_of_range for 241 minutes")
	}
}

func TestValidateDiaper(t *testing.T) {
	if err := ValidateDiaper(DiaperInput{Classification: DiaperMixed}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := ValidateDiaper(DiaperInput{Classification: "green"}); err == nil {
		t.Fatal("expected error for an invented classification")
	}
}

func TestIsStool(t *testing.T) {
	cases := map[DiaperClass]bool{
		DiaperWet: false, DiaperMeconium: true, DiaperTransitional: true,
		DiaperMixed: true, DiaperUnknown: false,
	}
	for cls, want := range cases {
		if got := cls.IsStool(); got != want {
			t.Errorf("%s.IsStool() = %v, want %v", cls, got, want)
		}
	}
}

func TestValidateBabyBounds(t *testing.T) {
	if err := ValidateBaby(BabyInput{BirthWeightG: ptr(0)}); err == nil {
		t.Fatal("expected error for zero birth weight")
	}
	if err := ValidateBaby(BabyInput{BirthWeightG: ptr(3100)}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := ValidateBaby(BabyInput{GestationalAgeDays: ptr(100)}); err == nil {
		t.Fatal("expected error for implausible gestational age")
	}
}

func TestValidateMeasurement(t *testing.T) {
	if err := ValidateMeasurement(MeasurementInput{}); err == nil {
		t.Fatal("expected error for an empty measurement")
	}
	if err := ValidateMeasurement(MeasurementInput{WeightG: ptr(0)}); err == nil {
		t.Fatal("expected error for zero weight")
	}
	if err := ValidateMeasurement(MeasurementInput{WeightG: ptr(4320), LengthMM: ptr(540)}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := ValidateMeasurement(MeasurementInput{HeadCircumferenceMM: ptr(2000)}); err == nil {
		t.Fatal("expected error for implausible head circumference")
	}
}
