package host

import (
	"errors"
	"strings"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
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

// lifeSurface records the lifecycle events the host reports to it.
type lifeSurface struct{ events []string }

func (*lifeSurface) Update() error                       { return nil }
func (*lifeSurface) Draw(*ebiten.Image)                  {}
func (*lifeSurface) Layout(width, height int) (int, int) { return width, height }
func (l *lifeSurface) Lifecycle(kind string)             { l.events = append(l.events, kind) }

// plainSurface cannot report lifecycle events; the host skips it.
type plainSurface struct{}

func (plainSurface) Update() error                       { return nil }
func (plainSurface) Draw(*ebiten.Image)                  {}
func (plainSurface) Layout(width, height int) (int, int) { return width, height }

// The platform's pause and resume reach every surface, open or still
// waiting to be shown, so whichever Window or Canvas the program waits on
// reports it; other kinds are ignored.
func TestLifecycleReachesEveryOpenAndPendingSurface(t *testing.T) {
	open, pending := &lifeSurface{}, &lifeSurface{}
	state.mu.Lock()
	state.open = []*entry{{game: open}, {game: plainSurface{}}}
	state.pending = []*entry{{game: pending}}
	state.mu.Unlock()
	defer func() {
		state.mu.Lock()
		state.open, state.pending = nil, nil
		state.mu.Unlock()
	}()
	Lifecycle("pause")
	Lifecycle("resume")
	Lifecycle("stop")
	for name, surface := range map[string]*lifeSurface{"open": open, "pending": pending} {
		if got := strings.Join(surface.events, " "); got != "pause resume" {
			t.Fatalf("%s surface got %q, want \"pause resume\"", name, got)
		}
	}
}

// The back gesture closes the top surface once, like closing the window.
func TestBackClosesTheTopSurfaceOnce(t *testing.T) {
	var s stack
	var activated []string
	first, second := newEntry("first", &activated), newEntry("second", &activated)
	s.pending = []*entry{first}
	settle(&s)
	s.pending = []*entry{second}
	settle(&s)
	Back()
	if top, _, _ := frame(&s, backRequested.Swap(false), false); top != first {
		t.Fatal("back did not reveal the surface beneath")
	}
	if top, _, _ := frame(&s, backRequested.Swap(false), false); top != first {
		t.Fatal("one back gesture closed more than one surface")
	}
}

func resetTouches(t *testing.T, outsideW, outsideH, imageW, imageH float64) {
	t.Helper()
	touches.Lock()
	touches.events = nil
	touches.outsideW, touches.outsideH, touches.imageW, touches.imageH = outsideW, outsideH, imageW, imageH
	touches.Unlock()
	t.Cleanup(func() {
		touches.Lock()
		touches.events = nil
		touches.Unlock()
	})
}

// Touches come out in order, mapped from the view to the shown image as
// Ebitengine maps them: scaled to fit keeping proportions, and centered.
func TestTouchesKeepOrderAndMapToTheShownImage(t *testing.T) {
	// A 200×200 Canvas drawn at scale 2 (400×400) in a 400×800 view: it
	// fills the width and is centered vertically, 200 points from the top.
	resetTouches(t, 400, 800, 400, 400)
	Touch(0, 0, 200, 400) // the middle of the view
	Touch(2, 0, 300, 300)
	kind, id, x, y, ok := NextTouch()
	if !ok || kind != 0 || id != 0 || x != 200 || y != 200 {
		t.Fatalf("first %v %v %v %v %v", kind, id, x, y, ok)
	}
	kind, _, x, y, ok = NextTouch()
	if !ok || kind != 2 || x != 300 || y != 100 {
		t.Fatalf("second %v %v %v %v", kind, x, y, ok)
	}
	if _, _, _, _, ok := NextTouch(); ok {
		t.Fatal("the queue is not empty")
	}
}

// A full queue drops moves, never a finger going down or up.
func TestFullTouchQueueDropsOnlyMoves(t *testing.T) {
	resetTouches(t, 100, 100, 100, 100)
	Touch(0, 0, 1, 1)
	for i := 0; i < maxTouchEvents+10; i++ {
		Touch(1, 0, 2, 2)
	}
	Touch(2, 0, 3, 3)
	var downs, ups int
	for {
		kind, _, _, _, ok := NextTouch()
		if !ok {
			break
		}
		switch kind {
		case 0:
			downs++
		case 2:
			ups++
		}
	}
	if downs != 1 || ups != 1 {
		t.Fatalf("downs %d ups %d", downs, ups)
	}
}

// D12: touches are settled only once an update that took them has
// finished; a dropped move counts as handled.
func TestTouchesSettled(t *testing.T) {
	for NextTouchDrain() {
	}
	settledTouches.Store(takenTouches.Load())
	reportedTouches.Store(takenTouches.Load())
	if !TouchesSettled() {
		t.Fatal("nothing reported, yet not settled")
	}
	Touch(0, 0, 1, 1)
	Touch(2, 0, 1, 1)
	if TouchesSettled() {
		t.Fatal("settled before the loop took the touches")
	}
	NextTouch()
	NextTouch()
	if TouchesSettled() {
		t.Fatal("settled before the update finished")
	}
	settledTouches.Store(takenTouches.Load()) // what loop.Update does when it returns
	if !TouchesSettled() {
		t.Fatal("not settled after the update")
	}
}

// NextTouchDrain empties the queue for a test.
func NextTouchDrain() bool {
	_, _, _, _, ok := NextTouch()
	return ok
}
