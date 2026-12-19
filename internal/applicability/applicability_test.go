package applicability_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/afdalwahyu/newborn-tracker/internal/applicability"
)

func TestParse(t *testing.T) {
	if got := applicability.Parse(""); got != nil {
		t.Fatalf("Parse(empty) = %#v, want nil", got)
	}
	if got := applicability.Parse("  , "); got != nil {
		t.Fatalf("Parse(blank) = %#v, want nil", got)
	}
	got := applicability.Parse(" IDAI_Only, prescriber_dependent,idai_only ")
	want := []string{"idai_only", "prescriber_dependent"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Parse = %#v, want %#v", got, want)
	}
}

func TestLabelsAreParentFacing(t *testing.T) {
	if got := applicability.Hint([]string{applicability.HexavalentAvailable}, "id"); got != "berlaku bila: heksavalen tersedia" {
		t.Errorf("Indonesian hint = %q", got)
	}
	if got := applicability.Hint([]string{applicability.IDAIOnly, applicability.PrescriberDependent}, "id"); got != "berlaku bila: rekomendasi IDAI, bukan program nasional, sesuai anjuran tenaga kesehatan" {
		t.Errorf("Indonesian IDAI hint = %q", got)
	}
	if got := applicability.Hint([]string{applicability.HexavalentAvailable}, "en"); got != "applies if: hexavalent available" {
		t.Errorf("English hint = %q", got)
	}
	if got := applicability.Hint(nil, "id"); got != "" {
		t.Errorf("empty hint = %q, want empty", got)
	}
	for _, tok := range applicability.Vocabulary() {
		for _, lang := range []string{"id", "en"} {
			label := applicability.Label(tok, lang)
			if label == "" || label == tok || strings.Contains(label, "_") {
				t.Errorf("Label(%q, %q) leaks raw token or is empty: %q", tok, lang, label)
			}
		}
	}
}
