package host

import (
	"errors"
	"strings"
	"testing"
)

func newEntry(name string, activated *[]string) *entry {
	return &entry{done: make(chan error, 1), activate: func() { *activated = append(*activated, name) }}
}

// frame runs one Ebitengine frame against the stack: Layout, then Update's
// step. It returns the surface Update runs.
func frame(s *stack, closing, programDone bool) (top *entry, visible, stop bool) {
	s.layout()
	return s.step(closing, programDone)
}

// settle runs frames until the stack has nothing left to admit or lay out.
func settle(s *stack) (top *entry, visible, stop bool) {
	frame(s, false, false)
	return frame(s, false, false)
}

func finished(e *entry) (error, bool) {
	select {
	case err := <-e.done:
		return err, true
	default:
		return nil, false
	}
}

// The newest open surface is shown; closing it reveals the one beneath, and
// each surface's settings are re-applied whenever it becomes the shown one.
func TestStackShowsTheNewestSurfaceAndRevealsTheOneBeneath(t *testing.T) {
	var s stack
	var activated []string
	first, second := newEntry("first", &activated), newEntry("second", &activated)
	s.pending = []*entry{first}
	if top, visible, stop := settle(&s); top != first || !visible || stop {
		t.Fatalf("first surface: %v %v %v", top, visible, stop)
	}
	s.pending = []*entry{second}
	if top, _, _ := settle(&s); top != second {
		t.Fatal("the newer surface is not shown")
	}
	if top, _, _ := frame(&s, true, false); top != first {
		t.Fatal("closing the window did not reveal the surface beneath")
	}
	if err, ok := finished(second); !ok || err != nil {
		t.Fatalf("the closed surface finished %v %v", ok, err)
	}
	if _, ok := finished(first); ok {
		t.Fatal("the surface beneath finished too")
	}
	if want := "first second first"; strings.Join(activated, " ") != want {
		t.Fatalf("activations %q, want %q", strings.Join(activated, " "), want)
	}
}

// With nothing open the window is hidden but the loop keeps running, so a
// program can open a window again later; the program's end stops the loop
// and finishes whatever is still open.
func TestStackHidesWhenEmptyAndStopsWithTheProgram(t *testing.T) {
	var s stack
	var activated []string
	if top, visible, stop := frame(&s, false, false); top != nil || visible || stop {
		t.Fatal("an empty stack must be hidden and keep running")
	}
	a := newEntry("a", &activated)
	s.pending = []*entry{a}
	settle(&s)
	if _, _, stop := frame(&s, false, true); !stop {
		t.Fatal("the program's end did not stop the loop")
	}
	if err, ok := finished(a); !ok || err != nil {
		t.Fatalf("open surface at program end: %v %v", ok, err)
	}
}

// A surface that ends on its own leaves even when it is not on top, and a
// failed loop fails every surface, open or still pending.
func TestStackRemoveAndFail(t *testing.T) {
	var s stack
	var activated []string
	a, b, c := newEntry("a", &activated), newEntry("b", &activated), newEntry("c", &activated)
	s.pending = []*entry{a, b}
	settle(&s)
	s.remove(a, nil)
	if top, _, _ := frame(&s, false, false); top != b || len(s.open) != 1 {
		t.Fatal("removing a lower surface disturbed the top one")
	}
	s.pending = []*entry{c}
	failure := errors.New("no display")
	s.fail(failure)
	for _, e := range []*entry{b, c} {
		if err, ok := finished(e); !ok || err != failure {
			t.Fatalf("surface not failed: %v %v", ok, err)
		}
	}
	if s.failure != failure {
		t.Fatal("later surfaces would not fail")
	}
	// Finishing twice never blocks.
	b.finish(nil)
}

// A newly shown surface is neither updated nor drawn before Ebitengine has
// laid it out: Layout runs before Update in a frame, so the first frame after
// a surface appears only lays it out. (A Canvas computes its display scale in
// Layout; drawing it earlier made a zero-sized image and panicked.)
func TestStackWaitsForLayoutBeforeUpdatingOrDrawing(t *testing.T) {
	var s stack
	var activated []string
	a := newEntry("a", &activated)
	s.pending = []*entry{a}
	if top, visible, _ := frame(&s, false, false); top != nil || !visible || s.drawable() != nil {
		t.Fatal("a surface was updated or drawn in the frame it appeared, before its Layout")
	}
	if top, _, _ := frame(&s, false, false); top != a || s.drawable() != a {
		t.Fatal("the next frame did not update and draw the laid-out surface")
	}
}
