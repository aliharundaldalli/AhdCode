package main

import "testing"

// queueEvents installs a scripted event queue for one test.
func queueEvents(t *testing.T, events ...[5]float64) {
	t.Helper()
	pending := append([][5]float64(nil), events...)
	touchEvents = func() (int, int, float64, float64, bool) {
		if len(pending) == 0 {
			return 0, 0, 0, 0, false
		}
		event := pending[0]
		pending = pending[1:]
		return int(event[0]), int(event[1]), event[2], event[3], true
	}
	t.Cleanup(func() { touchEvents = nil })
}

// A tap whose finger went down and up between two ticks is still a press in
// one tick and a release in the next: nothing is lost.
func TestQueuedTapShorterThanATickIsPressThenRelease(t *testing.T) {
	queueEvents(t, [5]float64{touchDown, 0, 10.6, 20.2}, [5]float64{touchUp, 0, 11, 21})
	var p touchPointer
	first := p.read()
	if !first.justPressed || !first.pressed || first.x != 10 || first.y != 20 {
		t.Fatalf("first tick %+v", first)
	}
	second := p.read()
	if !second.justReleased || second.pressed || second.x != 11 || second.y != 21 {
		t.Fatalf("second tick %+v", second)
	}
	if third := p.read(); third.justPressed || third.justReleased || third.pressed {
		t.Fatalf("third tick %+v", third)
	}
}

// A long press stays pressed for every tick until the finger lifts, and
// moves only move the pointer.
func TestQueuedLongPressStaysDown(t *testing.T) {
	var p touchPointer
	queueEvents(t, [5]float64{touchDown, 3, 5, 5})
	if got := p.read(); !got.justPressed {
		t.Fatalf("down %+v", got)
	}
	for tick := 0; tick < 50; tick++ {
		if got := p.read(); !got.pressed || got.justPressed || got.justReleased {
			t.Fatalf("tick %d %+v", tick, got)
		}
	}
	queueEvents(t, [5]float64{touchMove, 3, 7, 8}, [5]float64{touchMove, 3, 9, 9})
	if got := p.read(); !got.pressed || got.x != 9 || got.y != 9 {
		t.Fatalf("after moves %+v", got)
	}
	queueEvents(t, [5]float64{touchUp, 3, 9, 9})
	if got := p.read(); !got.justReleased {
		t.Fatalf("up %+v", got)
	}
}

// Several quick taps queued at once become that many clicks, one tick per
// change; a second finger and a finger the surface never saw go down are
// ignored; a cancelled touch is released where nothing is hit.
func TestQueuedTapsSecondFingerAndCancel(t *testing.T) {
	queueEvents(t,
		[5]float64{touchUp, 9, 1, 1}, // its down went to another surface
		[5]float64{touchDown, 0, 1, 1}, [5]float64{touchDown, 1, 50, 50}, [5]float64{touchUp, 1, 50, 50}, [5]float64{touchUp, 0, 1, 1},
		[5]float64{touchDown, 0, 2, 2}, [5]float64{touchUp, 0, 2, 2},
		[5]float64{touchDown, 0, 3, 3}, [5]float64{touchCancel, 0, 3, 3},
	)
	var p touchPointer
	var presses, releases, missed int
	for tick := 0; tick < 12; tick++ {
		got := p.read()
		if got.justPressed {
			presses++
		}
		if got.justReleased {
			releases++
			if got.x < 0 {
				missed++
			}
		}
	}
	if presses != 3 || releases != 3 || missed != 1 {
		t.Fatalf("presses %d releases %d cancelled %d", presses, releases, missed)
	}
}
