package main

import (
	"strings"
	"testing"
	"unicode/utf16"
)

// fakeField plays the platform's text field: it holds UTF-16 text, a
// selection and a composing region, as an Android EditText does. Commands
// from the GUI (start, select, stop) wait in posted until run applies them,
// as they wait for the platform's thread; keyboard operations change the
// field at once. Every change queues a snapshot.
type fakeField struct {
	units            []uint16
	anchor, caret    int
	compStart        int
	compEnd          int
	generation       int64
	activeGeneration int64 // what the GUI side last asked for (host.TextActive)
	nextGeneration   int64
	kind             string
	posted           []func()
	events           []textEvent
	starts, selects  int
	stops            []int64
	shown            bool
}

func (f *fakeField) start(value string, anchor, caret int, kind string) int64 {
	f.nextGeneration++
	generation := f.nextGeneration
	f.activeGeneration = generation
	f.starts++
	f.posted = append(f.posted, func() {
		f.units = utf16.Encode([]rune(value))
		f.anchor, f.caret, f.compStart, f.compEnd = anchor, caret, -1, -1
		f.generation, f.kind, f.shown = generation, kind, true
		f.report()
	})
	return generation
}

func (f *fakeField) selectRange(anchor, caret int) int64 {
	if f.activeGeneration == 0 {
		return 0
	}
	f.nextGeneration++
	generation := f.nextGeneration
	f.activeGeneration = generation
	f.selects++
	f.posted = append(f.posted, func() {
		f.generation = generation
		f.anchor, f.caret = min(anchor, len(f.units)), min(caret, len(f.units))
		f.report()
	})
	return generation
}

func (f *fakeField) stop(generation int64) {
	if f.activeGeneration != generation || generation == 0 {
		return
	}
	f.activeGeneration = 0
	f.stops = append(f.stops, generation)
	f.posted = append(f.posted, func() {
		f.compStart, f.compEnd = -1, -1
		f.report()
		f.events = append(f.events, textEvent{generation: f.generation, action: "stopped"})
		f.generation, f.shown = 0, false
	})
}

func (f *fakeField) active() int64 { return f.activeGeneration }

func (f *fakeField) next() (textEvent, bool) {
	if len(f.events) == 0 {
		return textEvent{}, false
	}
	event := f.events[0]
	f.events = f.events[1:]
	return event, true
}

// run applies the GUI's commands on the "platform thread".
func (f *fakeField) run() {
	for len(f.posted) > 0 {
		command := f.posted[0]
		f.posted = f.posted[1:]
		command()
	}
}

func (f *fakeField) report() {
	if f.generation == 0 {
		return
	}
	f.events = append(f.events, textEvent{generation: f.generation, text: string(utf16.Decode(f.units)),
		anchor: f.anchor, caret: f.caret, composeStart: max(f.compStart, 0), composeEnd: max(f.compEnd, 0)})
}

func (f *fakeField) replace(start, end int, text string) {
	inserted := utf16.Encode([]rune(text))
	units := append(append(append([]uint16(nil), f.units[:start]...), inserted...), f.units[end:]...)
	f.units = units
	f.caret, f.anchor = start+len(inserted), start+len(inserted)
}

// commit types text over the composing region or the selection.
func (f *fakeField) commit(text string) {
	start, end := min(f.anchor, f.caret), max(f.anchor, f.caret)
	if f.compStart >= 0 {
		start, end = f.compStart, f.compEnd
	}
	f.replace(start, end, text)
	f.compStart, f.compEnd = -1, -1
	f.report()
}

// compose replaces the composing region (or the selection) with text and
// marks it as composing.
func (f *fakeField) compose(text string) {
	start, end := min(f.anchor, f.caret), max(f.anchor, f.caret)
	if f.compStart >= 0 {
		start, end = f.compStart, f.compEnd
	}
	f.replace(start, end, text)
	f.compStart, f.compEnd = start, start+len(utf16.Encode([]rune(text)))
	f.report()
}

// backspace deletes count UTF-16 units before the caret (as
// deleteSurroundingText does) or the selection.
func (f *fakeField) backspace(count int) {
	start, end := min(f.anchor, f.caret), max(f.anchor, f.caret)
	if start == end {
		start = max(end-count, 0)
	}
	f.replace(start, end, "")
	f.compStart, f.compEnd = -1, -1
	f.report()
}

func (f *fakeField) text() string { return string(utf16.Decode(f.units)) }

// bridgeModel is a model with two text fields and a password field, the
// first focused, and a bridge on a fake platform field.
func bridgeModel(t *testing.T, value string) (*session, *textBridge, *fakeField, int64, int64) {
	t.Helper()
	m := newModel("t", 400, 300, fixedMeasure)
	root := mustAdd(t, m, 0, kindColumn, "")
	first := mustAdd(t, m, root, kindTextInput, "")
	second := mustAdd(t, m, root, kindTextInput, "")
	if err := m.setText(first, value); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.layout()
	m.focus = first
	m.widgets[first].caret = len([]rune(value))
	m.widgets[first].anchor = m.widgets[first].caret
	m.mu.Unlock()
	field := &fakeField{}
	return &session{model: m}, &textBridge{platform: field}, field, first, second
}

// tick is one window-loop tick: receive, then taps (none), then update.
func tick(s *session, b *textBridge) bool {
	b.receive()
	return b.update(s)
}

func fieldText(m *model, id int64) (string, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return string(m.widgets[id].text), m.widgets[id].caret
}

func shown(m *model, id int64) (string, int, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	text, _, from, to := m.shownText(m.widgets[id])
	return string(text), from, to
}

// Focusing a field gives the platform field the whole value with the caret
// in UTF-16 units; it is the only time the text is given unless the program
// changes it.
func TestIMEBridgeSeedsOnFocusOnly(t *testing.T) {
	s, b, f, first, _ := bridgeModel(t, "Ay😀")
	if !tick(s, b) || f.starts != 1 {
		t.Fatalf("no session: starts %d", f.starts)
	}
	f.run()
	if f.text() != "Ay😀" || f.caret != 4 || f.anchor != 4 || f.kind != "text" {
		t.Fatalf("seeded %q anchor %d caret %d kind %s", f.text(), f.anchor, f.caret, f.kind)
	}
	for _, letter := range "şe" {
		f.commit(string(letter))
		tick(s, b)
		f.run()
	}
	if text, caret := fieldText(s.model, first); text != "Ay😀şe" || caret != 5 {
		t.Fatalf("field %q caret %d", text, caret)
	}
	if f.starts != 1 || f.selects != 0 {
		t.Fatalf("typing gave the text again: starts %d selects %d", f.starts, f.selects)
	}
}

// D7: keys arriving faster than the window loop ticks. Every keystroke
// reaches the field, in order, whether the snapshots are taken one per tick
// or all in one.
func TestIMEBridgeFastKeysLoseNothing(t *testing.T) {
	alphabet := "abcdefghijklmnopqrstuvwxyz"
	for _, perTick := range []int{1, 3, 26} {
		s, b, f, first, _ := bridgeModel(t, "Aysşe Çığ ğüİı 😀👍ö")
		tick(s, b)
		f.run()
		for index, letter := range alphabet {
			f.commit(string(letter))
			if (index+1)%perTick == 0 {
				tick(s, b)
				f.run()
			}
		}
		tick(s, b)
		if text, _ := fieldText(s.model, first); text != "Aysşe Çığ ğüİı 😀👍ö"+alphabet {
			t.Fatalf("%d per tick: %q", perTick, text)
		}
		if f.starts != 1 {
			t.Fatalf("%d per tick: text given %d times", perTick, f.starts)
		}
	}
}

// Deleting in a burst, across Turkish letters and surrogate pairs: the
// field follows the platform exactly, and a deletion that splits an emoji
// modifier from its base keeps the base.
func TestIMEBridgeRapidDeletion(t *testing.T) {
	s, b, f, first, _ := bridgeModel(t, "Çığ 😀👍🏽")
	tick(s, b)
	f.run()
	f.backspace(2) // the skin tone (one surrogate pair)
	f.backspace(2) // 👍
	tick(s, b)
	if text, caret := fieldText(s.model, first); text != "Çığ 😀" || caret != 5 {
		t.Fatalf("after two deletions %q caret %d", text, caret)
	}
	f.backspace(2) // 😀
	f.backspace(1) // the space
	f.backspace(1) // ğ
	tick(s, b)
	if text, caret := fieldText(s.model, first); text != "Çı" || caret != 2 {
		t.Fatalf("after four deletions %q caret %d", text, caret)
	}
	for range 20 {
		f.backspace(1)
	}
	tick(s, b)
	if text, caret := fieldText(s.model, first); text != "" || caret != 0 {
		t.Fatalf("after deleting everything %q caret %d", text, caret)
	}
}

// A platform index inside a surrogate pair never splits the character.
func TestIMEBridgeUTF16Indices(t *testing.T) {
	text := []rune("a😀b👍🏽c")
	for _, check := range []struct{ units, runes int }{{0, 0}, {1, 1}, {2, 1}, {3, 2}, {4, 3}, {6, 4}, {8, 5}, {9, 6}, {99, 6}} {
		if got := runesBefore(text, check.units); got != check.runes {
			t.Errorf("runesBefore(%d) = %d, want %d", check.units, got, check.runes)
		}
	}
	for runes, units := range []int{0, 1, 3, 4, 6, 8, 9} {
		if got := unitsBefore(text, runes); got != units {
			t.Errorf("unitsBefore(%d) = %d, want %d", runes, got, units)
		}
	}
}

// Composing text is part of the value, as it is part of the platform
// field's text, and is underlined; a commit replaces exactly the composing
// text.
func TestIMEBridgeComposition(t *testing.T) {
	s, b, f, first, _ := bridgeModel(t, "Ay")
	tick(s, b)
	f.run()
	f.compose("ş")
	f.compose("şe")
	tick(s, b)
	if text, caret := fieldText(s.model, first); text != "Ayşe" || caret != 4 {
		t.Fatalf("composing: value %q caret %d", text, caret)
	}
	if text, from, to := shown(s.model, first); text != "Ayşe" || from != 2 || to != 4 {
		t.Fatalf("shown %q underlined %d..%d", text, from, to)
	}
	f.commit("şe ")
	f.compose("😀")
	tick(s, b)
	if text, from, to := shown(s.model, first); text != "Ayşe 😀" || from != 5 || to != 6 {
		t.Fatalf("shown %q underlined %d..%d", text, from, to)
	}
	f.commit("👍🏽")
	tick(s, b)
	if text, from, to := shown(s.model, first); text != "Ayşe 👍🏽" || from != to {
		t.Fatalf("after the second commit %q underlined %d..%d", text, from, to)
	}
}

// A keyboard marking committed text as composing again (to offer a
// correction for the word at the caret) does not take it out of the value:
// a pause handler reading the field sees every letter (CI run 46856604317
// lost the "ö" here).
func TestIMEBridgeRecomposingKeepsText(t *testing.T) {
	s, b, f, first, _ := bridgeModel(t, "Aysşe 😀👍ö")
	tick(s, b)
	f.run()
	f.compStart, f.compEnd = len(f.units)-1, len(f.units) // setComposingRegion over "ö"
	f.report()
	tick(s, b)
	if text, _ := fieldText(s.model, first); text != "Aysşe 😀👍ö" {
		t.Fatalf("value %q", text)
	}
	if _, from, to := shown(s.model, first); to-from != 1 {
		t.Fatalf("underlined %d..%d", from, to)
	}
}

// Moving the focus while composing keeps the composed text in the field it
// was composed in; snapshots in flight for the old field reach it, not the
// newly focused one.
func TestIMEBridgeFocusChangeKeepsText(t *testing.T) {
	s, b, f, first, second := bridgeModel(t, "Ali")
	tick(s, b)
	f.run()
	f.commit(" ")
	f.compose("Ve")
	tick(s, b)
	// The user taps the second field; meanwhile the keyboard still types
	// into the platform field, which has not seen the stop yet.
	s.model.mu.Lock()
	s.model.focus = second
	s.model.mu.Unlock()
	f.compose("Veli")
	if !b.update(s) || len(f.stops) != 1 || f.starts != 2 {
		t.Fatalf("focus change: stops %v starts %d", f.stops, f.starts)
	}
	// The program reads the composed text at once, before the platform
	// reports the stop.
	if text, _ := fieldText(s.model, first); text != "Ali Ve" || s.model.composeID != 0 {
		t.Fatalf("first field right after the focus moved %q", text)
	}
	f.run() // stop (finishes "Veli"), then start for the second field
	f.commit("x")
	tick(s, b)
	if text, _ := fieldText(s.model, first); text != "Ali Veli" {
		t.Fatalf("first field %q", text)
	}
	if text, _ := fieldText(s.model, second); text != "x" {
		t.Fatalf("second field %q", text)
	}
	if len(b.closing) != 0 {
		t.Fatalf("%d fields still closing", len(b.closing))
	}
	if text, from, to := shown(s.model, first); text != "Ali Veli" || from != to {
		t.Fatalf("first field shown %q preedit %d..%d", text, from, to)
	}
}

// A tap that moves the caret moves the platform's selection without giving
// the text again; letters typed before the platform saw the move are kept.
func TestIMEBridgeCaretMove(t *testing.T) {
	s, b, f, first, _ := bridgeModel(t, "abc")
	tick(s, b)
	f.run()
	b.receive()
	s.model.mu.Lock()
	s.model.widgets[first].caret, s.model.widgets[first].anchor = 1, 1 // the tap
	s.model.mu.Unlock()
	f.commit("d") // typed at the old caret before the platform sees the tap
	b.update(s)
	if f.selects != 1 || f.starts != 1 {
		t.Fatalf("selects %d starts %d", f.selects, f.starts)
	}
	tick(s, b)
	if text, caret := fieldText(s.model, first); text != "abcd" || caret != 1 {
		t.Fatalf("after the stale snapshot %q caret %d", text, caret)
	}
	f.run()
	f.commit("X")
	tick(s, b)
	if text, caret := fieldText(s.model, first); text != "aXbcd" || caret != 2 {
		t.Fatalf("after typing at the new caret %q caret %d", text, caret)
	}
}

// The program replacing the text while it is edited wins, as on a desktop:
// the platform field is given the new text and older snapshots are dropped.
func TestIMEBridgeProgramChange(t *testing.T) {
	s, b, f, first, _ := bridgeModel(t, "draft")
	tick(s, b)
	f.run()
	if err := s.model.setText(first, "Reset"); err != nil {
		t.Fatal(err)
	}
	f.commit("!") // a snapshot of the old text, in flight
	tick(s, b)
	if text, _ := fieldText(s.model, first); text != "Reset" || f.starts != 2 {
		t.Fatalf("program text %q starts %d", text, f.starts)
	}
	f.run()
	if f.text() != "Reset" {
		t.Fatalf("platform field %q", f.text())
	}
	f.commit("?")
	tick(s, b)
	if text, _ := fieldText(s.model, first); text != "Reset?" {
		t.Fatalf("after typing %q", text)
	}
}

// Characters a field does not keep (a line break in a one-line field,
// text past the limit) are refused and the platform field is corrected.
func TestIMEBridgeLimits(t *testing.T) {
	s, b, f, first, _ := bridgeModel(t, strings.Repeat("a", maxTextRunes-1))
	tick(s, b)
	f.run()
	f.commit("bc\n")
	tick(s, b)
	text, _ := fieldText(s.model, first)
	if len([]rune(text)) != maxTextRunes || !strings.HasSuffix(text, "ab") {
		t.Fatalf("length %d suffix %q", len([]rune(text)), text[len(text)-2:])
	}
	f.run()
	if f.text() != text {
		t.Fatal("the platform field was not corrected")
	}
}

// Closing the keyboard takes the focus; Enter and Tab act as on a desktop;
// a password is not shown as composing text.
func TestIMEBridgeActions(t *testing.T) {
	s, b, f, first, second := bridgeModel(t, "")
	tick(s, b)
	f.run()
	f.events = append(f.events, textEvent{generation: f.generation, action: "tab"})
	tick(s, b)
	if s.model.focusedEditable() != second {
		t.Fatal("tab did not move the focus")
	}
	f.run()
	f.events = append(f.events, textEvent{generation: f.generation, action: "ended"})
	f.activeGeneration = 0
	if tick(s, b) || s.model.focusedEditable() != 0 {
		t.Fatal("the field kept the focus after the keyboard closed")
	}
	if f.starts != 2 {
		t.Fatalf("starts %d", f.starts)
	}

	m := newModel("t", 400, 300, fixedMeasure)
	root := mustAdd(t, m, 0, kindColumn, "")
	password := mustAdd(t, m, root, kindPassword, "")
	m.mu.Lock()
	m.layout()
	m.focus = password
	m.mu.Unlock()
	ps, pf := &session{model: m}, &fakeField{}
	pb := &textBridge{platform: pf}
	tick(ps, pb)
	pf.run()
	if pf.kind != "password" {
		t.Fatalf("password field kind %q", pf.kind)
	}
	pf.compose("x")
	tick(ps, pb)
	if m.composeID != 0 {
		t.Fatal("a password field showed composing text")
	}
	if text, _ := fieldText(m, password); text != "x" {
		t.Fatalf("password value %q", text)
	}
	_ = first
}

// Another screen taking over stops the platform field; what it reports
// afterwards still reaches the field it belongs to.
func TestIMEBridgeScreenChange(t *testing.T) {
	s, b, f, first, _ := bridgeModel(t, "")
	tick(s, b)
	f.run()
	f.compose("son")
	f.stop(f.activeGeneration) // the window loop shows another screen
	b.receive()                // this screen no longer updates
	if b.active != nil || len(b.closing) != 1 {
		t.Fatal("the field was not released")
	}
	f.run()
	b.receive()
	if text, _ := fieldText(s.model, first); text != "son" || len(b.closing) != 0 {
		t.Fatalf("field %q, %d closing", text, len(b.closing))
	}
}

// Typing through the bridge is one undo step, as typing is.
func TestIMEBridgeUndo(t *testing.T) {
	s, b, f, first, _ := bridgeModel(t, "x")
	tick(s, b)
	f.run()
	for _, letter := range "yz" {
		f.commit(string(letter))
		tick(s, b)
	}
	s.model.mu.Lock()
	s.model.undoEdit(s.model.widgets[first])
	s.model.mu.Unlock()
	if text, _ := fieldText(s.model, first); text != "x" {
		t.Fatalf("after undo %q", text)
	}
	if changes := s.model.takeChanges(); len(changes) == 0 {
		t.Fatal("no change reported")
	}
}
