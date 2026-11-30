package build

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// jsonUnicodeProgram reads each case file with JSON.read and prints the code
// points of the decoded String, or the JSONError message. It is the v3.0
// Phase 0 end-to-end regression for JSON UTF-16 surrogate escapes: the native
// build and the evaluator must print exactly jsonUnicodeExpected.
const jsonUnicodeProgram = `bring JSON
bring Characters
from JSON bring JSONValue
from JSON bring JSONError

show: Function := (label: String) -> Nothing {
    attempt {
        text: Local String := JSON.read(label + ".json").string()
        points: Local String := ""
        for character in Characters.list(text) {
            points = points + " " + "{Characters.codePoint(character)}"
        }
        write(label + ":" + points)
    }
    except JSONError as error {
        write(label + ": JSONError " + error.message)
    }
}

for label in ["pair", "pairThenText", "raw", "loneHigh", "loneLow", "highHigh", "highThenPair", "lowThenHigh", "badLow", "shortLow"] {
    show(label)
}
write(JSON.stringify(JSON.read("pair.json"), false))
`

// Sources use "~" for the backslash-u of a JSON escape; see jsonEscapeFiles.
var jsonUnicodeFiles = map[string]string{
	"pair":         `"~d83d~de00"`,
	"pairThenText": `"~d83d~de00ab"`,
	"raw":          `"😀"`,
	"loneHigh":     `"~d83dx"`,
	"loneLow":      `"~de00"`,
	"highHigh":     `"~d83d~d83d"`,
	"highThenPair": `"~d83d~d83d~de00"`,
	"lowThenHigh":  `"~de00~d83d"`,
	"badLow":       `"~d83d~ZZZZ"`,
	"shortLow":     `"~d83d~de0"`,
}

const jsonUnicodeExpected = "pair: 128512\n" +
	"pairThenText: 128512 97 98\n" +
	"raw: 128512\n" +
	"loneHigh: 65533 120\n" +
	"loneLow: 65533\n" +
	"highHigh: 65533 65533\n" +
	"highThenPair: 65533 128512\n" +
	"lowThenHigh: 65533 65533\n" +
	"badLow: JSONError JSON String has an invalid \\u escape\n" +
	"shortLow: JSONError JSON String has an invalid \\u escape\n" +
	"\"😀\"\n"

func jsonEscapeFiles(t *testing.T, directory string) {
	t.Helper()
	for name, source := range jsonUnicodeFiles {
		content := strings.ReplaceAll(source, "~", `\`+"u")
		if err := os.WriteFile(filepath.Join(directory, name+".json"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestJSONSurrogateEscapesNativeAndEvaluatorAgree(t *testing.T) {
	directory := writeSources(t, map[string]string{"main.ahd": jsonUnicodeProgram})
	jsonEscapeFiles(t, directory)
	stdout, stderr, code := buildAndRunIn(t, filepath.Join(directory, "main.ahd"), directory)
	if code != 0 || stdout != jsonUnicodeExpected {
		t.Fatalf("native output (exit %d, stderr %q):\n have %q\n want %q", code, stderr, stdout, jsonUnicodeExpected)
	}
	var output, errorOutput bytes.Buffer
	runEvaluatorIn(t, directory, jsonUnicodeProgram, &output, &errorOutput)
	if output.String() != jsonUnicodeExpected {
		t.Fatalf("evaluator output differs:\n have %q\n want %q", output.String(), jsonUnicodeExpected)
	}
}
