package main

import "strings"

// A platform input method (a phone's on-screen keyboard) edits the focused
// text field through sessions. A session sees the text around the caret: the
// whole value of a one-line field, or the caret's line in a TextArea. The
// input method may show composing (preedit) text, which the field displays at
// the caret without changing its value, and commits text, which is typed at
// the caret or, when the input method rewrites the text around the caret
// (Backspace, autocorrection), replaces the session's region. The window
// driver of a phone connects this to the platform; a desktop never calls it,
// so nothing here changes desktop behavior.

// imeSession is the region of the focused field an input method session
// covers, in runes, and the field it belongs to.
type imeSession struct {
	id         int64
	start, end int // the region is text[start:end]; the caret was at start+len(before)
	before     string
	after      string
	// caretX, caretY and caretH locate the caret in window points, for the
	// candidate window.
	caretX, caretY, caretH int
}

// imeFocus describes a new session for the focused editable text field, or
// reports false when none has the focus. A selection is collapsed to the
// caret first: the input method replaces text only through commits.
func (m *model) imeFocus() (imeSession, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	target := m.widgets[m.focus]
	if !m.editable(target) {
		return imeSession{}, false
	}
	caret := min(max(target.caret, 0), len(target.text))
	target.anchor = caret
	start, end := 0, len(target.text)
	if target.kind == kindTextArea {
		for start = caret; start > 0 && target.text[start-1] != '\n'; start-- {
		}
		for end = caret; end < len(target.text) && target.text[end] != '\n'; end++ {
		}
	}
	session := imeSession{
		id: target.id, start: start, end: end,
		before: string(target.text[start:caret]), after: string(target.text[caret:end]),
		caretX: target.x, caretY: target.y, caretH: target.h,
	}
	if target.kind == kindPassword {
		// Never hand a password's text to the input method's prediction.
		session.before, session.after = "", ""
		session.start, session.end = caret, caret
	}
	return session, true
}

// imeComposition shows preedit as the field's composing text, or clears it.
func (m *model) imeComposition(id int64, preedit string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if preedit == "" {
		if m.preeditID != 0 {
			m.preeditID, m.preedit = 0, nil
			m.dirty = true
		}
		return
	}
	target := m.widgets[id]
	if !m.editable(target) || target.kind == kindPassword {
		return
	}
	m.preeditID, m.preedit = id, []rune(preedit)
	m.dirty = true
}

// imeCommit applies committed text. When replaced is false the text is typed
// at the caret; otherwise the session's region becomes before + text + after
// (before and after are what the input method kept of the region) and the
// caret follows text. It reports whether the field changed. Field limits and
// character rules are the same as for typing.
func (m *model) imeCommit(session imeSession, text string, replaced bool, before, after string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	target := m.widgets[session.id]
	if !m.editable(target) {
		return false
	}
	if m.preeditID == session.id {
		m.preeditID, m.preedit = 0, nil
		m.dirty = true
	}
	if !replaced {
		m.insertLocked(target, []rune(text), true)
		return true
	}
	if session.start < 0 || session.end > len(target.text) || session.start > session.end ||
		string(target.text[session.start:session.end]) != session.before+session.after {
		// The field changed under the session (the program set its text):
		// type the text instead of replacing a region that is gone.
		m.insertLocked(target, []rune(text), true)
		return true
	}
	region := []rune(before + sanitizeTyped(target, text) + after)
	if limit := fieldLimit(target); len(target.text)-(session.end-session.start)+len(region) > limit {
		return false
	}
	m.begin(target, "type")
	rest := append([]rune(nil), target.text[session.end:]...)
	target.text = append(append(target.text[:session.start], region...), rest...)
	target.caret = session.start + len([]rune(before)) + len([]rune(sanitizeTyped(target, text)))
	target.anchor = target.caret
	m.noteChange(target.id)
	m.revealCaret(target)
	m.dirty = true
	return true
}

// sanitizeTyped keeps the characters typing would keep.
func sanitizeTyped(target *widget, text string) string {
	var builder strings.Builder
	for _, character := range text {
		newline := character == '\n' && target.kind == kindTextArea
		if !newline && (character < 0x20 || character == 0x7f) {
			continue
		}
		builder.WriteRune(character)
	}
	return builder.String()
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

// fieldLength is the length of a field's value in runes, for the trace.
func (m *model) fieldLength(id int64) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if target := m.widgets[id]; target != nil {
		return len(target.text)
	}
	return -1
}
