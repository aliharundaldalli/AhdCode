package main

import (
	"strings"
	"testing"
)

func imeModel(t *testing.T, kind, value string) (*model, int64) {
	t.Helper()
	m := newModel("t", 400, 300, fixedMeasure)
	root := mustAdd(t, m, 0, kindColumn, "")
	id := mustAdd(t, m, root, kind, "")
	if err := m.setText(id, value); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.layout()
	m.focus = id
	m.mu.Unlock()
	return m, id
}

func fieldText(m *model, id int64) (string, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return string(m.widgets[id].text), m.widgets[id].caret
}

// A session sees the whole value of a one-line field and the caret's line
// of a TextArea; a password field shows nothing to the input method.
func TestIMESessionText(t *testing.T) {
	m, id := imeModel(t, kindTextInput, "Ayşe Kaya")
	m.mu.Lock()
	m.widgets[id].caret, m.widgets[id].anchor = 4, 0 // a selection collapses
	m.mu.Unlock()
	session, ok := m.imeFocus()
	if !ok || session.id != id || session.before != "Ayşe" || session.after != " Kaya" || session.start != 0 || session.end != 9 {
		t.Fatalf("text input session %+v %v", session, ok)
	}
	area, areaID := imeModel(t, kindTextArea, "first line\nsecond line\nthird")
	area.mu.Lock()
	area.widgets[areaID].caret, area.widgets[areaID].anchor = 17, 17 // "second" + caret + " line"
	area.mu.Unlock()
	session, _ = area.imeFocus()
	if session.before != "second" || session.after != " line" || session.start != 11 || session.end != 22 {
		t.Fatalf("text area session %+v", session)
	}
	password, passwordID := imeModel(t, kindPassword, "secret")
	session, _ = password.imeFocus()
	if session.id != passwordID || session.before != "" || session.after != "" {
		t.Fatalf("password session %+v", session)
	}
	m.mu.Lock()
	m.focus = 0
	m.mu.Unlock()
	if _, ok := m.imeFocus(); ok {
		t.Fatal("a session without a focused field")
	}
}

// Committed text is typed at the caret: Turkish letters, emoji and other
// Unicode stay intact; control characters are dropped as when typing.
func TestIMECommitTypesUnicode(t *testing.T) {
	m, id := imeModel(t, kindTextInput, "")
	session, _ := m.imeFocus()
	for _, text := range []string{"Ayşe ", "Çığ ", "😀👍🏽", "\x01", " ğüİı"} {
		m.imeCommit(session, text, false, "", "")
		session, _ = m.imeFocus()
	}
	if text, caret := fieldText(m, id); text != "Ayşe Çığ 😀👍🏽 ğüİı" || caret != len([]rune(text)) {
		t.Fatalf("typed %q caret %d", text, caret)
	}
	if changes := m.takeChanges(); len(changes) == 0 {
		t.Fatal("no change reported")
	}
}

// The input method rewrites the text around the caret for Backspace and for
// corrections: the session's region becomes prefix + text + suffix.
func TestIMEReplacementDeletesAndCorrects(t *testing.T) {
	m, id := imeModel(t, kindTextInput, "Ayse Kaya")
	m.mu.Lock()
	m.widgets[id].caret, m.widgets[id].anchor = 4, 4
	m.mu.Unlock()
	session, _ := m.imeFocus()
	// Backspace: the input method keeps "Ays" before and " Kaya" after.
	m.imeCommit(session, "", true, "Ays", " Kaya")
	if text, caret := fieldText(m, id); text != "Ays Kaya" || caret != 3 {
		t.Fatalf("after backspace %q %d", text, caret)
	}
	// Autocorrection replaces "Ays" with "Ayşe".
	session, _ = m.imeFocus()
	m.imeCommit(session, "Ayşe", true, "", " Kaya")
	if text, caret := fieldText(m, id); text != "Ayşe Kaya" || caret != 4 {
		t.Fatalf("after correction %q %d", text, caret)
	}
	// If the program replaced the text meanwhile, the commit is typed.
	session, _ = m.imeFocus()
	if err := m.setText(id, "Ali"); err != nil {
		t.Fatal(err)
	}
	m.imeCommit(session, "!", true, "", "")
	if text, _ := fieldText(m, id); text != "Ali!" {
		t.Fatalf("after a program change %q", text)
	}
}

// Composing text is shown at the caret but is not the field's value.
func TestIMECompositionIsShownNotStored(t *testing.T) {
	m, id := imeModel(t, kindTextInput, "ab")
	m.mu.Lock()
	m.widgets[id].caret, m.widgets[id].anchor = 1, 1
	m.mu.Unlock()
	session, _ := m.imeFocus()
	m.imeComposition(id, "ğü")
	m.mu.Lock()
	shown, caret, from, to := m.shownText(m.widgets[id])
	m.mu.Unlock()
	if string(shown) != "ağüb" || caret != 3 || from != 1 || to != 3 {
		t.Fatalf("shown %q caret %d preedit %d..%d", string(shown), caret, from, to)
	}
	if text, _ := fieldText(m, id); text != "ab" {
		t.Fatalf("composing changed the value: %q", text)
	}
	m.imeCommit(session, "ğü", false, "", "")
	m.mu.Lock()
	shown, _, from, to = m.shownText(m.widgets[id])
	m.mu.Unlock()
	if string(shown) != "ağüb" || from != to {
		t.Fatalf("after commit shown %q preedit %d..%d", string(shown), from, to)
	}
	password, passwordID := imeModel(t, kindPassword, "")
	password.imeComposition(passwordID, "x")
	if password.preeditID != 0 {
		t.Fatal("a password field showed composing text")
	}
}

// Field limits hold for the input method as for typing, and closing the
// keyboard takes the focus away.
func TestIMELimitsAndKeyboardClosed(t *testing.T) {
	m, id := imeModel(t, kindTextInput, strings.Repeat("a", maxTextRunes-1))
	session, _ := m.imeFocus()
	m.imeCommit(session, "bcd", false, "", "")
	if text, _ := fieldText(m, id); len([]rune(text)) != maxTextRunes {
		t.Fatalf("length %d, limit %d", len([]rune(text)), maxTextRunes)
	}
	session, _ = m.imeFocus()
	if m.imeCommit(session, "xyz", true, session.before, session.after) {
		t.Fatal("a replacement past the limit was applied")
	}
	m.imeEnded(id)
	if m.focusedEditable() != 0 {
		t.Fatal("the field kept the focus after the keyboard closed")
	}
}
