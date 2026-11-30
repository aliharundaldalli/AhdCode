package build

import (
	"bytes"
	"path/filepath"
	"testing"
)

// GUI.onPause and GUI.onResume (v3.0). A desktop never pauses an
// application; headless scripts stand in for the phone platform with
// "pause" and "resume" events. Every case must give its fixed expected output
// in the evaluator and in native builds against the helpers and in-process.

const lifecycleHandlers = `count: Int := 0
pauses: Int := 0
resumes: Int := 0
paused: Function := () -> Nothing uses [@pauses] {
    pauses = pauses + 1
    write("paused {pauses}")
}
resumed: Function := () -> Nothing uses [@resumes] {
    resumes = resumes + 1
    write("resumed {resumes}")
}
GUI.onPause(paused)
GUI.onResume(resumed)
`

const lifecycleWindowProgram = `bring GUI
from GUI bring (Window, Container, Button)
` + lifecycleHandlers + `
window: Window := GUI.window(title: "Life")
form: Container := window.column()
save: Button := form.button("Save")
clicked: Function := () -> Nothing uses [@count] {
    count = count + 1
    write("click {count}")
}
ticked: Function := () -> Nothing {
    write("tick")
}
save.onClick(clicked)
window.every(86400000, ticked)
window.wait()
write("after wait pauses={pauses} resumes={resumes}")
`

const lifecycleReopenProgram = `bring GUI
from GUI bring (Window, Container, Button)
` + lifecycleHandlers + `
first: Window := GUI.window(title: "First")
firstForm: Container := first.column()
firstButton: Button := firstForm.button("First")
clicked: Function := () -> Nothing uses [@count] {
    count = count + 1
    write("click {count}")
}
firstButton.onClick(clicked)
first.wait()
write("first closed pauses={pauses} resumes={resumes}")
second: Window := GUI.window(title: "Second")
secondForm: Container := second.column()
secondButton: Button := secondForm.button("Second")
secondButton.onClick(clicked)
second.wait()
write("second closed pauses={pauses} resumes={resumes}")
`

const lifecycleCanvasProgram = `bring GUI
bring Graphics
from Graphics bring Canvas
` + lifecycleHandlers + `
canvas: Canvas := Graphics.open(width: 80, height: 60, title: "Life", background: "white")
pressed: Function := (key: String) -> Nothing {
    write("key {key}")
}
canvas.onKey(pressed)
canvas.wait()
write("after wait pauses={pauses} resumes={resumes}")
`

type lifecycleCase struct {
	name, program, guiScript, graphicsScript, expected string
}

var lifecycleCases = []lifecycleCase{
	{
		// Order: events before a pause run before onPause; events during a
		// pause (a click, a timer tick) wait and run after onResume, in
		// order. A second pause while paused and a resume while running run
		// nothing. The application goes to the background a second time.
		name:    "order and repetition",
		program: lifecycleWindowProgram,
		guiScript: `[{"event":"click","widget":2},{"event":"pause"},{"event":"click","widget":2},{"event":"pause"},` +
			`{"event":"tick"},{"event":"resume"},{"event":"resume"},{"event":"pause"},{"event":"resume"},{"event":"click","widget":2}]`,
		expected: "click 1\npaused 1\nresumed 1\nclick 2\ntick\npaused 2\nresumed 2\nclick 3\nafter wait pauses=2 resumes=2\n",
	},
	{
		// The application closes while paused: wait returns, the held click
		// never runs, and no handler runs at the end.
		name:      "closing while paused",
		program:   lifecycleWindowProgram,
		guiScript: `[{"event":"click","widget":2},{"event":"pause"},{"event":"click","widget":2}]`,
		expected:  "click 1\npaused 1\nafter wait pauses=1 resumes=0\n",
	},
	{
		// Reopening after a pause: every Window replays the script, so the
		// second Window is paused and resumed again, and the lifecycle goes on
		// across Windows.
		name:      "reopening after a pause",
		program:   lifecycleReopenProgram,
		guiScript: `[{"event":"pause"},{"event":"resume"},{"event":"click","widget":2}]`,
		expected: "paused 1\nresumed 1\nclick 1\nfirst closed pauses=1 resumes=1\n" +
			"paused 2\nresumed 2\nclick 2\nsecond closed pauses=2 resumes=2\n",
	},
	{
		// Reopening while still paused: the first Window closes while
		// paused; in the second, the pause is no change (nothing runs) and its
		// click waits for a resume that never comes before it closes.
		name:      "reopening while paused",
		program:   lifecycleReopenProgram,
		guiScript: `[{"event":"click","widget":2},{"event":"pause"}]`,
		expected: "click 1\npaused 1\nfirst closed pauses=1 resumes=0\n" +
			"second closed pauses=1 resumes=0\n",
	},
	{
		// A desktop: no pause or resume ever arrives, so the handlers never run.
		name:      "desktop never pauses",
		program:   lifecycleWindowProgram,
		guiScript: `[{"event":"click","widget":2},{"event":"tick"},{"event":"click","widget":2}]`,
		expected:  "click 1\ntick\nclick 2\nafter wait pauses=0 resumes=0\n",
	},
	{
		// Graphics shares the one lifecycle source: a Canvas-only program
		// is paused and resumed the same way.
		name:           "Canvas",
		program:        lifecycleCanvasProgram,
		graphicsScript: `[{"event":"key","key":"A"},{"event":"pause"},{"event":"key","key":"B"},{"event":"pause"},{"event":"resume"},{"event":"key","key":"C"}]`,
		expected:       "key A\npaused 1\nresumed 1\nkey B\nkey C\nafter wait pauses=1 resumes=1\n",
	},
}

func useLifecycleScripts(t *testing.T, testCase lifecycleCase) {
	t.Helper()
	useHeadlessGUI(t, testCase.guiScript)
	useHeadlessGraphics(t)
	t.Setenv("AHDCODE_GRAPHICS_HEADLESS_EVENTS", testCase.graphicsScript)
}

func TestLifecycleEvaluatorAndBothNativeModesAgree(t *testing.T) {
	for _, testCase := range lifecycleCases {
		t.Run(testCase.name, func(t *testing.T) {
			for _, mode := range windowModes {
				t.Run(mode.name, func(t *testing.T) {
					useLifecycleScripts(t, testCase)
					executable := buildWindowProgramIn(t, mode.inProcess, testCase.program)
					stdout, stderr, code := runIn(t, executable, t.TempDir())
					if code != 0 || stdout != testCase.expected {
						t.Fatalf("exit %d stderr %q\n have %q\n want %q", code, stderr, stdout, testCase.expected)
					}
				})
			}
			t.Run("evaluator", func(t *testing.T) {
				useLifecycleScripts(t, testCase)
				var output, errorOutput bytes.Buffer
				runEvaluatorIn(t, t.TempDir(), testCase.program, &output, &errorOutput)
				if output.String() != testCase.expected {
					t.Fatalf("evaluator stderr %q\n have %q\n want %q", errorOutput.String(), output.String(), testCase.expected)
				}
			})
		})
	}
}

// A handler is a Function; anything else is rejected at compile time.
func TestLifecycleHandlersAreChecked(t *testing.T) {
	directory := writeSources(t, map[string]string{"main.ahd": "bring GUI\nGUI.onPause(42)\n"})
	result := Compile(filepath.Join(directory, "main.ahd"))
	if !result.HasErrors() {
		t.Fatal("GUI.onPause(42) compiled")
	}
}

// Timers keep firing on their own goroutines while the waiting Window pauses,
// holds, and resumes; the race detector must stay silent.
func TestLifecycleUnderTheRaceDetector(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the generated program with -race")
	}
	executable := buildRaceProgram(t, `bring GUI
bring Graphics
from GUI bring (Window, Container, Button)
from Graphics bring Canvas
`+lifecycleHandlers+`
ticks: Int := 0
tick: Function := () -> Nothing uses [@ticks] {
    ticks = ticks + 1
}
canvas: Canvas := Graphics.open(width: 60, height: 40, title: "Race", background: "white")
canvas.every(2, lambda [@canvas] () -> canvas.circle(0, 0, 3))
window: Window := GUI.window(title: "Race")
form: Container := window.column()
save: Button := form.button("Save")
clicked: Function := () -> Nothing uses [@count] {
    count = count + 1
}
save.onClick(clicked)
window.every(2, tick)
window.wait()
canvas.close()
write("clicks={count} pauses={pauses} resumes={resumes}")
`)
	script := `[{"event":"click","widget":2},{"event":"pause"},{"event":"click","widget":2},{"event":"resume"},` +
		`{"event":"pause"},{"event":"resume"},{"event":"click","widget":2}]`
	useHeadlessGUI(t, script)
	useHeadlessGraphics(t)
	t.Setenv("AHDCODE_GUI_RUNTIME", filepath.Join(t.TempDir(), "no-such-ahdgui"))
	t.Setenv("AHDCODE_GRAPHICS_RUNTIME", filepath.Join(t.TempDir(), "no-such-ahdgraphics"))
	stdout, stderr, code := runIn(t, executable, t.TempDir())
	want := "paused 1\nresumed 1\npaused 2\nresumed 2\nclicks=3 pauses=2 resumes=2\n"
	if code != 0 || stdout != want {
		t.Fatalf("exit %d\nstdout %q want %q\nstderr:\n%s", code, stdout, want, stderr)
	}
}
