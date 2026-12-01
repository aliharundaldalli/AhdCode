//go:build android || ios

package main

import (
	"fmt"
	"image"
	"math"
	"os"

	"github.com/hajimehoshi/ebiten/v2/exp/textinput"
)

// On a phone a focused text field opens the platform's on-screen keyboard
// through Ebitengine's input method support: a session starts when a field
// takes the focus and ends when it loses it; composing text is shown at the
// caret; commits are typed or replace the text around the caret (ime.go).
func init() { newPlatformIME = newMobileIME }

// imeTrace, when set (the in-process driver points it at the window loop's
// trace), records sessions, compositions and commits for device tests.
var imeTrace func(format string, arguments ...any)

func traceIME(format string, arguments ...any) {
	if imeTrace != nil {
		imeTrace("ime "+format, arguments...)
	}
}

type mobileIME struct {
	w        *window
	composer textinput.Composer
	session  imeSession
	focus    int64 // the field being edited, or 0
	failed   bool
	// composing is the last composing text, so the trace records changes.
	composing string
}

func newMobileIME(w *window) platformIME {
	i := &mobileIME{w: w}
	m := w.session.model
	i.composer.OnNewSession = func() *textinput.SessionOptions {
		session, ok := m.imeFocus()
		if !ok || session.id != i.focus {
			return nil
		}
		i.session = session
		traceIME("session for field %d (%d runes before the caret)", session.id, len([]rune(session.before)))
		scale := w.scale
		if scale <= 0 {
			scale = 1
		}
		x, y := int(math.Floor(float64(session.caretX)*scale)), int(math.Floor(float64(session.caretY)*scale))
		height := max(int(math.Ceil(float64(session.caretH)*scale)), 1)
		return &textinput.SessionOptions{
			CaretBounds:     image.Rect(x, y, x+1, y+height),
			TextBeforeCaret: session.before,
			TextAfterCaret:  session.after,
		}
	}
	i.composer.OnComposition = func(c *textinput.Composition) {
		if text := c.Text(); text != i.composing {
			traceIME("composition %d bytes", len(text))
			i.composing = text
		}
		m.imeComposition(i.session.id, c.Text())
	}
	i.composer.OnCommit = func(c *textinput.Commit) {
		before, after := c.IsSurroundingTextReplaced()
		prefix, suffix := c.SurroundingText()
		m.imeCommit(i.session, c.Text(), before || after, prefix, suffix)
		traceIME("commit %d bytes, replaced before %v after %v, kept %d+%d bytes of %d+%d; field now %d runes",
			len(c.Text()), before, after, len(prefix), len(suffix), len(i.session.before), len(i.session.after),
			m.fieldLength(i.session.id))
	}
	i.composer.OnEndByUser = func() {
		traceIME("keyboard closed by the user")
		m.imeEnded(i.session.id)
		i.focus = 0
	}
	return i
}

func (i *mobileIME) update() bool {
	if i.failed {
		return false
	}
	focus := i.w.session.model.focusedEditable()
	if focus != i.focus {
		traceIME("focus %d -> %d", i.focus, focus)
		if i.focus != 0 {
			// Keep what was being composed, as a desktop field keeps what
			// was typed when the focus moves.
			i.composer.Confirm()
		}
		i.focus = focus
	}
	if i.focus == 0 {
		return false
	}
	handled, err := i.composer.Update()
	if err != nil {
		// The platform refused text input; typing from a hardware keyboard
		// still works through the key events.
		fmt.Fprintln(os.Stderr, "ahdgui: the on-screen keyboard is not available:", err)
		traceIME("failed: %v", err)
		i.failed = true
		return false
	}
	return handled
}

func (i *mobileIME) editing() bool { return i.focus != 0 && !i.failed }

func (i *mobileIME) restart() {
	if i.focus != 0 {
		i.composer.Confirm()
	}
}
