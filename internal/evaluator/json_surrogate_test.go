package evaluator

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// The evaluator half of the v3.0 Phase 0 surrogate-pair regression. The table
// is the one in internal/backend/golang/ahdruntime/json_surrogate_test.go;
// internal/build/json_unicode_test.go checks both paths end to end.
func jsonEscapes(source string) string {
	return strings.ReplaceAll(source, "~", `\`+"u")
}

const jsonReplacement = string(utf8.RuneError)

var jsonSurrogateCases = []struct {
	name, source, canonical string
}{
	{"pair", `"~d83d~de00"`, `"😀"`},
	{"pairUpperCase", `"~D834~DD1E"`, `"𝄞"`},
	{"pairThenText", `"~d83d~de00abc"`, `"😀abc"`},
	{"textThenPair", `"a~d83d~de00"`, `"a😀"`},
	{"twoPairs", `"~d83d~de00~d83d~de01"`, `"😀😁"`},
	{"rawSupplementary", `"😀"`, `"😀"`},
	{"loneHighThenText", `"~d83dx"`, `"` + jsonReplacement + `x"`},
	{"loneHighAtEnd", `"~d83d"`, `"` + jsonReplacement + `"`},
	{"loneLow", `"~de00"`, `"` + jsonReplacement + `"`},
	{"highHigh", `"~d83d~d83d"`, `"` + jsonReplacement + jsonReplacement + `"`},
	{"highThenPair", `"~d83d~d83d~de00"`, `"` + jsonReplacement + `😀"`},
	{"highThenBMPEscape", `"~d83d~0041"`, `"` + jsonReplacement + `A"`},
	{"lowThenHigh", `"~de00~d83d"`, `"` + jsonReplacement + jsonReplacement + `"`},
	{"lowLow", `"~de00~de00"`, `"` + jsonReplacement + jsonReplacement + `"`},
	{"highThenOtherEscape", `"~d83d\n"`, `"` + jsonReplacement + `\n"`},
	{"pairAsKey", `{"~d83d~de00":1}`, `{"😀":1}`},
}

var jsonMalformedEscapeCases = []string{
	`"~ZZZZ"`,
	`"~12"`,
	`"~d83d~ZZZZ"`,
	`"~d83d~de0"`,
	`"~d83d~"`,
	`"~+123"`,
}

func TestJSONEvaluatorSurrogatePairsDecodeDeterministically(t *testing.T) {
	session := newLatexTestSession()
	for _, testCase := range jsonSurrogateCases {
		t.Run(testCase.name, func(t *testing.T) {
			source := jsonEscapes(testCase.source)
			if got := session.jsonValueText(session.jsonBuiltin("parse", []any{source})); got != testCase.canonical {
				t.Fatalf("parse(%s) canonical text = %q, want %q", source, got, testCase.canonical)
			}
		})
	}
}

func TestJSONEvaluatorMalformedUnicodeEscapesRaise(t *testing.T) {
	session := newLatexTestSession()
	for _, source := range jsonMalformedEscapeCases {
		source := jsonEscapes(source)
		expectEvaluatorRaise(t, "JSONError", func() { session.jsonBuiltin("parse", []any{source}) })
	}
}
