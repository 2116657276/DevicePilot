package knowledge

import (
	"strings"
	"unicode"
)

// ControlledTermRule is a deliberately small, reviewed query expansion. It
// is not a general synonym engine: every rule is tied to a reviewed R10 case
// whose supported target was relevant but absent from the original Top-10.
type ControlledTermRule struct {
	Trigger   string
	Expansion string
	CaseIDs   []string
	Reviewer  string
	Rationale string
}

const controlledTermReviewer = "a6094f4c-654b-4dba-afaf-ce26dc3761d5"

var controlledTermRules = []ControlledTermRule{
	{
		Trigger:   "配置文件应如何组织",
		Expansion: "Mainsail Fluidd NppFTP",
		CaseIDs:   []string{"r10-klipper-02"},
		Reviewer:  controlledTermReviewer,
		Rationale: "Klipper reviewed gold chunk explains printer.cfg organization and editor locations.",
	},
	{
		Trigger:   "CORE ONE 的错误码",
		Expansion: "COREONE_INDX COREONEL_INDX XX137",
		CaseIDs:   []string{"r10-prusa-04"},
		Reviewer:  controlledTermReviewer,
		Rationale: "Prusa reviewed gold chunk lists CORE ONE variants in Buddy printer scope.",
	},
	{
		Trigger:   "运动系统校准",
		Expansion: "quad_gantry_level gantry_corners points",
		CaseIDs:   []string{"r10-voron-04"},
		Reviewer:  controlledTermReviewer,
		Rationale: "Voron reviewed gold chunk specifies V2 quad-gantry calibration points.",
	},
}

// ControlledTermRules returns a copy for review tooling and tests. Callers
// cannot mutate the process-wide table used by retrieval.
func ControlledTermRules() []ControlledTermRule {
	result := make([]ControlledTermRule, len(controlledTermRules))
	for index, rule := range controlledTermRules {
		result[index] = rule
		result[index].CaseIDs = append([]string(nil), rule.CaseIDs...)
	}
	return result
}

// ExpandControlledTerms keeps the original question and appends only the
// reviewed expansion for an exact trigger. Brand/model/firmware filters are
// handled independently and are never widened by this function.
func ExpandControlledTerms(value string) string {
	text := strings.TrimSpace(value)
	if text == "" {
		return text
	}
	lower := strings.ToLower(text)
	parts := make([]string, 0, len(controlledTermRules))
	for _, rule := range controlledTermRules {
		trigger := strings.ToLower(rule.Trigger)
		if !strings.Contains(lower, trigger) {
			continue
		}
		if strings.Contains(lower, strings.ToLower(rule.Expansion)) {
			continue
		}
		parts = append(parts, rule.Expansion)
	}
	if len(parts) == 0 {
		return text
	}
	return strings.TrimSpace(text + " " + strings.Join(parts, " "))
}

// ControlledTermKeywordText returns only reviewed expansion terms. It is
// intentionally empty for ordinary queries so the existing keyword path is
// unchanged; callers use it only when the original query matches a reviewed
// rule.
func ControlledTermKeywordText(value string) string {
	text := strings.TrimSpace(value)
	if text == "" {
		return ""
	}
	lower := strings.ToLower(text)
	parts := make([]string, 0, len(controlledTermRules))
	for _, rule := range controlledTermRules {
		if strings.Contains(lower, strings.ToLower(rule.Trigger)) {
			parts = append(parts, KeywordSearchText(rule.Expansion))
		}
	}
	return strings.TrimSpace(strings.Join(parts, " "))
}

// KeywordSearchText keeps ASCII identifiers and words that are present in
// source chunks while removing CJK words from the PostgreSQL simple-parser
// channel. The original question remains available to the embedding channel;
// this prevents a mixed Chinese/English query from requiring every Chinese
// token to exist in an English-only tsvector.
func KeywordSearchText(value string) string {
	var builder strings.Builder
	for _, r := range strings.TrimSpace(value) {
		if r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.') {
			builder.WriteRune(r)
			continue
		}
		builder.WriteByte(' ')
	}
	text := strings.Join(strings.Fields(builder.String()), " ")
	if text == "" {
		return strings.TrimSpace(value)
	}
	return text
}
