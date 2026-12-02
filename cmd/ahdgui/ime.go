package main

import (
	"unicode/utf16"
	"unicode/utf8"
)

// A phone's on-screen keyboard edits a platform text field, not the GUI's.
// While a GUI text field has the focus, an invisible platform field (an
// Android EditText) holds its text and is the one source of truth for it:
// the keyboard types, deletes, corrects and composes there, and the platform
// reports every change as a whole snapshot (text, selection, composing
// region). The bridge below applies the newest snapshot to the GUI field as
// it is; it never derives an edit from the difference between two copies of
// the text, so fast keys, deletions, surrogate pairs and composition cannot
// lose or reorder anything.
//
// The GUI gives the platform field text only when a field takes the focus
// and when the program changes the field's text while it is being edited
// (a new seed). A tap that moves the caret moves the platform's selection
// without touching its text. Every seed and selection move has a new
// generation; snapshots carry the generation the platform had applied.
// Snapshots from before the latest seed are dropped (the program replaced
// the text, as on a desktop); snapshots from after it change the text, and
// only those from the latest generation also move the caret.
//
// When the focus leaves the field, the platform finishes composing, reports
// a last snapshot and "stopped"; until then the old field still takes its
// snapshots, so text composed or typed just before the focus moved is kept.
//
// A desktop has no platform field (platformText stays nil): nothing here
// runs there.

// textPlatform is the platform text field; on a phone the window driver
// connects it to the window loop's queue (ime_mobile.go). Indices are UTF-16
// code units, as the platform counts them.
type textPlatform interface {
	start(value string, anchor, caret int, kind string) int64
	selectRange(anchor, caret int) int64
	stop(generation int64)
	active() int64
	next() (textEvent, bool)
}

// textEvent is one report of the platform field: a snapshot when action is
// "", or "enter", "tab", "backtab", "ended" or "stopped".
type textEvent struct {
	generation               int64
	action                   string
	text                     string
	anchor, caret            int
	composeStart, composeEnd int
}

var platformText textPlatform

// imeField is a GUI text field as the platform field holds it.
type imeField struct {
	id            int64
	kind          string // "text", "password" or "area"
	text          []rune
	anchor, caret int
}

func fieldKind(target *widget) string {
	switch target.kind {
	case kindPassword:
		return "password"
	case kindTextArea:
		return "area"
	}
	return "text"
}

// imeFieldOf describes an editable field, or reports false.
func (m *model) imeFieldOf(id int64) (imeField, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	target := m.widgets[id]
	if !m.editable(target) {
		return imeField{}, false
	}
	return imeField{
		id: id, kind: fieldKind(target), text: append([]rune(nil), target.text...),
		anchor: min(max(target.anchor, 0), len(target.text)), caret: min(max(target.caret, 0), len(target.text)),
	}, true
}

// imeApply makes the platform field's text the field's value: value with
// the selection from anchor to caret (when selection is true; otherwise the
// field's caret stays, clamped) and preedit shown as composing text at the
// caret. It does nothing and reports false when the field is gone or its
// value is no longer base (the program changed it). The value is kept to
// the characters and length typing keeps; the result is what the field
// holds afterwards.
func (m *model) imeApply(id int64, base, value []rune, anchor, caret int, preedit []rune, selection bool) (imeField, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	target := m.widgets[id]
	if !m.editable(target) || !equalRunes(target.text, base) {
		return imeField{}, false
	}
	kept := keepTyped(target, value)
	if !equalRunes(target.text, kept) {
		m.begin(target, "type")
		target.text = kept
		m.noteChange(id)
		m.dirty = true
	}
	if selection {
		target.anchor, target.caret = anchor, caret
	}
	target.anchor = min(max(target.anchor, 0), len(target.text))
	target.caret = min(max(target.caret, 0), len(target.text))
	shown := keepTyped(target, preedit)
	switch {
	case len(shown) > 0 && target.kind != kindPassword:
		if m.preeditID != id || !equalRunes(m.preedit, shown) {
			m.preeditID, m.preedit = id, shown
			m.dirty = true
		}
	case m.preeditID == id:
		m.preeditID, m.preedit = 0, nil
		m.dirty = true
	}
	m.revealCaret(target)
	m.dirty = true
	return imeField{id: id, kind: fieldKind(target), text: append([]rune(nil), target.text...),
		anchor: target.anchor, caret: target.caret}, true
}

// imeKeepComposing makes the field's composing text part of its value at
// the caret, as the platform does when the field is stopped, so the
// program reads it at once when the focus moves.
func (m *model) imeKeepComposing(id int64) (imeField, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	target := m.widgets[id]
	if !m.editable(target) {
		return imeField{}, false
	}
	if m.preeditID == id && len(m.preedit) > 0 {
		caret := min(max(target.caret, 0), len(target.text))
		value := append(append(append([]rune(nil), target.text[:caret]...), m.preedit...), target.text[caret:]...)
		kept := keepTyped(target, value)
		m.begin(target, "type")
		target.text = kept
		target.caret = min(caret+len(m.preedit), len(kept))
		target.anchor = target.caret
		m.noteChange(id)
		m.preeditID, m.preedit = 0, nil
		m.dirty = true
	}
	return imeField{id: id, kind: fieldKind(target), text: append([]rune(nil), target.text...),
		anchor: target.anchor, caret: target.caret}, true
}

// keepTyped keeps the characters typing keeps, up to the field's limit.
func keepTyped(target *widget, value []rune) []rune {
	kept := make([]rune, 0, len(value))
	limit := fieldLimit(target)
	for _, character := range value {
		if len(kept) >= limit {
			break
		}
		newline := character == '\n' && target.kind == kindTextArea
		if (!newline && (character < 0x20 || character == 0x7f)) || !utf8.ValidRune(character) {
			continue
		}
		kept = append(kept, character)
	}
	return kept
}

func equalRunes(a, b []rune) bool {
	if len(a) != len(b) {
		return false
	}
	for index := range a {
		if a[index] != b[index] {
			return false
		}
	}
	return true
}

// unitsBefore is the UTF-16 length of text[:runes].
func unitsBefore(text []rune, runes int) int {
	units := 0
	for _, character := range text[:min(max(runes, 0), len(text))] {
		units += utf16.RuneLen(character)
	}
	return units
}

// runesBefore is the number of whole characters in the first units UTF-16
// code units of text; an index inside a surrogate pair counts the pair as
// not yet reached.
func runesBefore(text []rune, units int) int {
	count, seen := 0, 0
	for _, character := range text {
		width := utf16.RuneLen(character)
		if width < 1 {
			width = 1
		}
		if seen+width > units {
			break
		}
		seen += width
		count++
	}
	return count
}

// imeEnded is the user closing the on-screen keyboard: the field gives up
// the focus, as tapping elsewhere would.
func (m *model) imeEnded(id int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.focus == id {
		m.focus = 0
		m.dirty = true
	}
	if m.preeditID == id {
		m.preeditID, m.preedit = 0, nil
		m.dirty = true
	}
}

// shownText is a one-line field's text as drawn: its value with any
// composing text at the caret, and where the caret and the composing text
// are. The caller holds m.mu.
func (m *model) shownText(w *widget) (shown []rune, caret, preeditStart, preeditEnd int) {
	caret = min(max(w.caret, 0), len(w.text))
	if m.preeditID != w.id || len(m.preedit) == 0 {
		return w.text, caret, caret, caret
	}
	shown = append(append(append([]rune(nil), w.text[:caret]...), m.preedit...), w.text[caret:]...)
	return shown, caret + len(m.preedit), caret, caret + len(m.preedit)
}

// focusedEditable is the id of the focused editable text field, or 0.
func (m *model) focusedEditable() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if target := m.widgets[m.focus]; m.editable(target) {
		return target.id
	}
	return 0
}

// mirror is one GUI field the platform field holds or held: seed is the
// generation of its latest text, generation that of its latest selection,
// and applied what the GUI field held after the last change both sides
// know of.
type mirror struct {
	s                *session
	field            int64
	seed, generation int64
	applied          imeField
	composing        int // bytes being composed, for the trace
}

func (r *mirror) owns(generation int64) bool {
	return generation >= r.seed && generation <= r.generation
}

// textBridge connects the platform field to the GUI fields of every screen.
// There is one platform field, so there is one bridge; only the window loop
// goroutine uses it.
type textBridge struct {
	platform textPlatform
	active   *mirror   // the field the platform field holds now
	closing  []*mirror // fields whose stop the platform has not finished
	trace    func(format string, arguments ...any)
}

func (b *textBridge) tracef(format string, arguments ...any) {
	if b.trace != nil {
		b.trace("ime "+format, arguments...)
	}
}

// seed gives the platform field the GUI field's text.
func (b *textBridge) seed(r *mirror, field imeField) bool {
	generation := b.platform.start(string(field.text), unitsBefore(field.text, field.anchor), unitsBefore(field.text, field.caret), field.kind)
	if generation == 0 {
		return false
	}
	r.seed, r.generation, r.applied = generation, generation, field
	return true
}

// release moves the active field to the closing ones.
func (b *textBridge) release() {
	if b.active != nil {
		b.closing = append(b.closing, b.active)
		b.active = nil
	}
}

// receive applies what the platform reported since the last tick. The
// window driver calls it before it reads taps, so a tap in this tick moves
// the caret after the snapshots that came before it.
func (b *textBridge) receive() {
	if b.active != nil && b.platform.active() != b.active.generation {
		// The window loop stopped the platform field (another screen is
		// shown) or the user closed the keyboard.
		b.release()
	}
	for {
		event, ok := b.platform.next()
		if !ok {
			return
		}
		b.dispatch(event)
	}
}

func (b *textBridge) owner(generation int64) (*mirror, int) {
	if b.active != nil && b.active.owns(generation) {
		return b.active, -1
	}
	for index, r := range b.closing {
		if r.owns(generation) {
			return r, index
		}
	}
	return nil, -1
}

func (b *textBridge) dispatch(event textEvent) {
	r, closingIndex := b.owner(event.generation)
	if r == nil {
		if event.action == "" {
			b.tracef("snapshot %d from before the latest text, dropped", event.generation)
		}
		return
	}
	active := r == b.active
	m := r.s.model
	switch event.action {
	case "":
		b.applySnapshot(r, active, event)
	case "enter":
		if active && r.applied.kind != "area" {
			r.s.clicked(m.activateFocused(false))
			r.s.pressedKey("Enter")
		}
	case "tab", "backtab":
		if active {
			if event.action == "tab" {
				m.focusNext()
			} else {
				m.focusPrevious()
			}
			r.s.pressedKey("Tab")
		}
	case "ended":
		b.tracef("keyboard closed by the user")
		m.imeEnded(r.field)
		b.forget(r, closingIndex)
	case "stopped":
		b.forget(r, closingIndex)
	}
}

func (b *textBridge) forget(r *mirror, closingIndex int) {
	if r == b.active {
		b.active = nil
		return
	}
	if closingIndex >= 0 {
		b.closing = append(b.closing[:closingIndex], b.closing[closingIndex+1:]...)
	}
}

func (b *textBridge) applySnapshot(r *mirror, active bool, event textEvent) {
	whole := []rune(event.text)
	value, preedit := whole, []rune(nil)
	anchor, caret := runesBefore(whole, event.anchor), runesBefore(whole, event.caret)
	start, end := runesBefore(whole, event.composeStart), runesBefore(whole, event.composeEnd)
	if active && start < end && r.applied.kind != "password" {
		// The composing text is shown at the caret, not stored, until the
		// keyboard commits it.
		value = append(append([]rune(nil), whole[:start]...), whole[end:]...)
		preedit = whole[start:end]
		anchor, caret = start, start
	}
	if composing := len(string(preedit)); composing != r.composing {
		b.tracef("composition %d bytes", composing)
		r.composing = composing
	}
	selection := active && event.generation == r.generation
	result, ok := r.s.model.imeApply(r.field, r.applied.text, value, anchor, caret, preedit, selection)
	if !ok {
		if active {
			// The program changed the text: it wins, as on a desktop; the
			// next tick gives it to the platform field.
			b.tracef("snapshot %d over text the program changed, dropped", event.generation)
		}
		return
	}
	r.applied = result
	if active && !equalRunes(result.text, value) {
		// The field refused characters (a limit, a line break in a
		// one-line field): the platform field must hold what the GUI
		// field holds.
		b.tracef("field %d kept %d of %d characters; text given again", r.field, len(result.text), len(value))
		b.seed(r, result)
	}
}

// update follows the focus and the caret after this tick's taps: a newly
// focused field gives the platform field its text, a field that lost the
// focus is stopped, text the program changed is given again, and a moved
// caret moves the platform's selection. It reports whether a field is
// being edited through the platform.
func (b *textBridge) update(s *session) bool {
	m := s.model
	focus := m.focusedEditable()
	if b.active != nil && (b.active.s != s || b.active.field != focus) {
		b.tracef("focus %d -> %d", b.active.field, focus)
		if kept, ok := b.active.s.model.imeKeepComposing(b.active.field); ok {
			b.active.applied = kept
		}
		b.platform.stop(b.active.generation)
		b.release()
	}
	field, ok := m.imeFieldOf(focus)
	if !ok {
		return false
	}
	if b.active == nil {
		r := &mirror{s: s, field: focus}
		if !b.seed(r, field) {
			return false
		}
		b.active = r
		b.tracef("session for field %d (%d runes)", focus, len(field.text))
		return true
	}
	r := b.active
	switch {
	case !equalRunes(field.text, r.applied.text):
		b.tracef("field %d changed by the program; text given again", focus)
		b.seed(r, field)
	case field.anchor != r.applied.anchor || field.caret != r.applied.caret:
		if generation := b.platform.selectRange(unitsBefore(field.text, field.anchor), unitsBefore(field.text, field.caret)); generation != 0 {
			r.generation = generation
		}
		r.applied.anchor, r.applied.caret = field.anchor, field.caret
	}
	return true
}

func (b *textBridge) editing(s *session) bool {
	return b.active != nil && b.active.s == s
}

// imeTrace, when set (a phone's driver points it at the window loop's
// trace), records the bridge's sessions and compositions for device tests.
var imeTrace func(format string, arguments ...any)
