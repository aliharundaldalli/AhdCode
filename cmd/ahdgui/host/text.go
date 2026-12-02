package host

import "sync"

// A phone's text field is the platform's own: while a GUI text field has the
// focus, an invisible platform text field (an Android EditText) holds its
// text, and the on-screen keyboard edits that one. The platform reports every
// change as a whole snapshot of its text, selection and composing region, in
// order; the window driver applies the newest snapshot to the GUI field. No
// change is ever computed from a difference between two copies of the text,
// so no keystroke can be lost or reordered however fast keys arrive.
//
// Each time the window driver gives the platform text (TextStart) or moves
// the platform's selection (TextSelect) it takes a new generation; the
// platform tags its snapshots with the generation it has applied, so the
// driver can tell snapshots taken before its latest change from those taken
// after it.

// TextPlatform is the platform's text field. Its methods return at once;
// the platform applies them on its own thread, in the order they were
// called, and reports a snapshot after each one.
type TextPlatform interface {
	// Start gives the platform field the text, the selection (from anchor
	// to caret, in UTF-16 code units) and the kind of field, and shows the
	// keyboard. kind is "text", "password" or "area".
	Start(generation int64, text string, anchor, caret int64, kind string)
	// Select moves the selection without changing the text.
	Select(generation int64, anchor, caret int64)
	// Stop finishes any composing text, reports a last snapshot, reports
	// "stopped" and hides the keyboard unless a Start follows.
	Stop(generation int64)
}

// TextEvent is one report of the platform text field. Action is "" for a
// snapshot; otherwise it is "enter" (the keyboard's action key or Enter in
// a one-line field), "tab", "backtab", "ended" (the user closed the
// keyboard) or "stopped" (the platform finished a Stop). Indices are UTF-16
// code units of Text; the composing region is empty when nothing is being
// composed.
type TextEvent struct {
	Generation               int64
	Action                   string
	Text                     string
	Anchor, Caret            int
	ComposeStart, ComposeEnd int
}

// maxTextEvents bounds the queue if the window loop stops taking events
// (it is paused); the platform keeps the text, so dropping the oldest
// snapshots loses nothing that a newer one does not hold. Actions are kept.
const maxTextEvents = 4096

var text struct {
	sync.Mutex
	platform   TextPlatform
	generation int64
	active     int64
	events     []TextEvent
}

// SetTextPlatform installs the platform's text field; the activity calls it
// once, before the program shows a screen.
func SetTextPlatform(platform TextPlatform) {
	text.Lock()
	text.platform = platform
	text.Unlock()
}

// HasTextPlatform reports whether a platform text field is installed.
func HasTextPlatform() bool {
	text.Lock()
	defer text.Unlock()
	return text.platform != nil
}

// TextStart gives the platform field new text and returns its generation,
// or 0 when there is no platform field.
func TextStart(value string, anchor, caret int, kind string) int64 {
	text.Lock()
	platform := text.platform
	if platform == nil {
		text.Unlock()
		return 0
	}
	text.generation++
	generation := text.generation
	text.active = generation
	text.Unlock()
	tracef("text start %d (%d bytes, %s)", generation, len(value), kind)
	platform.Start(generation, value, int64(anchor), int64(caret), kind)
	return generation
}

// TextSelect moves the platform field's selection and returns the new
// generation, or 0 when no platform field is active.
func TextSelect(anchor, caret int) int64 {
	text.Lock()
	platform := text.platform
	if platform == nil || text.active == 0 {
		text.Unlock()
		return 0
	}
	text.generation++
	generation := text.generation
	text.active = generation
	text.Unlock()
	tracef("text select %d", generation)
	platform.Select(generation, int64(anchor), int64(caret))
	return generation
}

// TextStop stops the platform field when generation is still the active
// one.
func TextStop(generation int64) {
	text.Lock()
	platform := text.platform
	if platform == nil || generation == 0 || text.active != generation {
		text.Unlock()
		return
	}
	text.active = 0
	text.Unlock()
	tracef("text stop %d", generation)
	platform.Stop(generation)
}

// TextActive is the generation the platform field was last given, or 0
// when it is stopped.
func TextActive() int64 {
	text.Lock()
	defer text.Unlock()
	return text.active
}

// stopTextOnScreenChange stops the platform field when the shown screen
// changed: the keyboard belongs to a field of the screen that was shown.
func stopTextOnScreenChange() {
	if active := TextActive(); active != 0 {
		TextStop(active)
	}
}

// TextState queues a snapshot of the platform field (the platform calls it
// after every change).
func TextState(generation int64, value string, anchor, caret, composeStart, composeEnd int) {
	queueText(TextEvent{Generation: generation, Text: value, Anchor: anchor, Caret: caret,
		ComposeStart: composeStart, ComposeEnd: composeEnd})
}

// TextAction queues an action of the platform field.
func TextAction(generation int64, action string) {
	tracef("text action %s %d", action, generation)
	text.Lock()
	defer text.Unlock()
	if action == "ended" && text.active == generation {
		// The user closed the keyboard: the platform field is no longer
		// active. The event is queued under the same lock, so the window
		// driver sees both or neither.
		text.active = 0
	}
	queueTextLocked(TextEvent{Generation: generation, Action: action})
}

func queueText(event TextEvent) {
	text.Lock()
	defer text.Unlock()
	queueTextLocked(event)
}

func queueTextLocked(event TextEvent) {
	if len(text.events) >= maxTextEvents {
		// Drop the oldest snapshot that a later snapshot of the same
		// generation supersedes.
		for index, old := range text.events {
			if old.Action != "" {
				continue
			}
			superseded := false
			for _, later := range text.events[index+1:] {
				if later.Action == "" && later.Generation == old.Generation {
					superseded = true
					break
				}
			}
			if superseded {
				text.events = append(text.events[:index], text.events[index+1:]...)
				break
			}
		}
	}
	text.events = append(text.events, event)
}

// NextText takes the oldest queued event of the platform field.
func NextText() (TextEvent, bool) {
	text.Lock()
	defer text.Unlock()
	if len(text.events) == 0 {
		return TextEvent{}, false
	}
	event := text.events[0]
	text.events = text.events[1:]
	return event, true
}
