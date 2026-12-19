// Package applicability parses the comma-separated condition tags stored in
// reference rows' applicable_if column and maps them to parent-facing labels.
//
// The token vocabulary is fixed and documented in docs/REFERENCES.md; raw
// snake_case tokens are machine output and must not be shown to parents.
package applicability

import "strings"

// Fixed applicable_if tokens.
const (
	HexavalentAvailable = "hexavalent_available"
	HexavalentFallback  = "hexavalent_fallback"
	DistrictPrevalence  = "district_prevalence"
	IDAIOnly            = "idai_only"
	PrescriberDependent = "prescriber_dependent"
	RiskBased           = "risk_based"
)

// Vocabulary returns the fixed token list in documentation order.
func Vocabulary() []string {
	return []string{
		HexavalentAvailable,
		HexavalentFallback,
		DistrictPrevalence,
		IDAIOnly,
		PrescriberDependent,
		RiskBased,
	}
}

// Parse splits a stored applicable_if value into trimmed, lowercase tokens.
// Empty or blank input returns nil so JSON omitempty omits the field.
func Parse(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, part := range strings.Split(raw, ",") {
		tok := strings.ToLower(strings.TrimSpace(part))
		if tok == "" || seen[tok] {
			continue
		}
		seen[tok] = true
		out = append(out, tok)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Label returns the parent-facing label for one token in the requested
// language ("en" for English, anything else Indonesian).
func Label(token, lang string) string {
	en := lang == "en"
	switch strings.ToLower(strings.TrimSpace(token)) {
	case HexavalentAvailable:
		if en {
			return "hexavalent available"
		}
		return "heksavalen tersedia"
	case HexavalentFallback:
		if en {
			return "pentavalent unavailable — hexavalent fallback"
		}
		return "pentavalen tidak tersedia — heksavalen sebagai pengganti"
	case DistrictPrevalence:
		if en {
			return "according to district prevalence"
		}
		return "sesuai prevalensi kecacingan wilayah"
	case IDAIOnly:
		if en {
			return "IDAI recommendation, not a national programme"
		}
		return "rekomendasi IDAI, bukan program nasional"
	case PrescriberDependent:
		if en {
			return "as advised by a clinician"
		}
		return "sesuai anjuran tenaga kesehatan"
	case RiskBased:
		if en {
			return "risk-based only"
		}
		return "hanya bila berisiko"
	default:
		if en {
			return "see notes"
		}
		return "lihat catatan"
	}
}

// Labels maps tokens to parent-facing labels in order.
func Labels(tokens []string, lang string) []string {
	if len(tokens) == 0 {
		return nil
	}
	out := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		out = append(out, Label(tok, lang))
	}
	return out
}

// Hint returns the short parent-facing condition text without parentheses —
// "berlaku bila: ..." in Indonesian or "applies if: ..." in English — or ""
// when there are no tags.
func Hint(tokens []string, lang string) string {
	labels := Labels(tokens, lang)
	if len(labels) == 0 {
		return ""
	}
	prefix := "berlaku bila: "
	if lang == "en" {
		prefix = "applies if: "
	}
	return prefix + strings.Join(labels, ", ")
}
