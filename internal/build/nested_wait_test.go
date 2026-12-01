package build

import (
	"bytes"
	"testing"
)

// A callback may open another Window and wait for it (a detail form, or a
// detail screen on a phone). The inner Window's callbacks must run while the
// outer callback is suspended in wait. Up to this fix the inner Window's
// first callback waited forever for the GUI turn its own caller held, in
// every mode, v2.12.0 included.
const nestedWaitProgram = `bring GUI
from GUI bring (Window, Container, Button)
outer: Window := GUI.window(title: "Outer")
form: Container := outer.column()
open: Button := form.button("Open")
opened: Function := () -> Nothing {
    inner: Local Window := GUI.window(title: "Inner")
    page: Local Container := inner.column()
    done: Local Button := page.button("Done")
    finish: Local Function := () -> Nothing uses [#inner] {
        write("done")
        inner.close()
    }
    done.onClick(finish)
    write("inner open")
    inner.wait()
    write("inner closed")
}
open.onClick(opened)
outer.wait()
write("outer closed")
`

// Every headless Window replays the script: the outer one clicks Open
// (widget 2), the inner one clicks Done (its widget 2).
const nestedWaitScript = `[{"event":"click","widget":2}]`

const nestedWaitExpected = "inner open\ndone\ninner closed\nouter closed\n"

func TestWindowWaitedForInsideACallbackRunsItsCallbacks(t *testing.T) {
	for _, mode := range windowModes {
		t.Run(mode.name, func(t *testing.T) {
			useHeadlessGUI(t, nestedWaitScript)
			executable := buildWindowProgramIn(t, mode.inProcess, nestedWaitProgram)
			stdout, stderr, code := runIn(t, executable, t.TempDir())
			if code != 0 || stdout != nestedWaitExpected {
				t.Fatalf("exit %d stderr %q\n have %q\n want %q", code, stderr, stdout, nestedWaitExpected)
			}
		})
	}
	t.Run("evaluator", func(t *testing.T) {
		useHeadlessGUI(t, nestedWaitScript)
		var output, errorOutput bytes.Buffer
		runEvaluatorIn(t, t.TempDir(), nestedWaitProgram, &output, &errorOutput)
		if output.String() != nestedWaitExpected {
			t.Fatalf("evaluator stderr %q\n have %q\n want %q", errorOutput.String(), output.String(), nestedWaitExpected)
		}
	})
}
