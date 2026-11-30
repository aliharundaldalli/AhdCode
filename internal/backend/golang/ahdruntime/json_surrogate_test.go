package ahdruntime

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// jsonEscapes turns the test tables' "~XXXX" shorthand into the JSON escape
// backslash-u-XXXX. Spelling the escapes this way keeps every source below a
// literal sequence of ASCII bytes that no editor or tool can pre-decode.
func jsonEscapes(source string) string {
	return strings.ReplaceAll(source, "~", `\`+"u")
}

// jsonReplacement is U+FFFD, what an unpaired surrogate decodes to.
const jsonReplacement = string(utf8.RuneError)

// jsonSurrogateCases pins how a JSON \u escape that names a UTF-16 surrogate
// is decoded (v3.0 Phase 0 regression). A high surrogate immediately followed
// by an escaped low surrogate is one supplementary character. Any surrogate
// that is not part of such a pair becomes U+FFFD, and the escape after it is
// decoded on its own. A malformed escape is always a JSONError, even as the
// second half of a would-be pair. internal/evaluator/json_surrogate_test.go
// carries the same table for the evaluator.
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

func TestJSONSurrogatePairsDecodeDeterministically(t *testing.T) {
	for _, testCase := range jsonSurrogateCases {
		t.Run(testCase.name, func(t *testing.T) {
			source := jsonEscapes(testCase.source)
			if got := AhdJSONParse(AhdClassJSONError, source); got != testCase.canonical {
				t.Fatalf("parse(%s) canonical text = %q, want %q", source, got, testCase.canonical)
			}
		})
	}
}

func TestJSONMalformedUnicodeEscapesRaise(t *testing.T) {
	for _, source := range jsonMalformedEscapeCases {
		source := jsonEscapes(source)
		expectRaise(t, AhdClassJSONError, func() { AhdJSONParse(AhdClassJSONError, source) })
	}
}

func TestJSONSupplementaryCharacterRoundTrips(t *testing.T) {
	text := AhdJSONParse(AhdClassJSONError, jsonEscapes(`"~d83d~de00 ok"`))
	if text != `"😀 ok"` {
		t.Fatalf("canonical text = %q", text)
	}
	if again := AhdJSONParse(AhdClassJSONError, text); again != text {
		t.Fatalf("canonical text %q re-parsed as %q", text, again)
	}
}
