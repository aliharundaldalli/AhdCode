package main

import (
	"math"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
)

// Keep this file identical in cmd/ahdgui and cmd/ahdgraphics.

// pointerInput is one frame's primary pointer, in the layout's pixels: the
// mouse's left button, or on a touch screen the first finger.
type pointerInput struct {
	x, y                               int
	pressed, justPressed, justReleased bool
}

// Touch event kinds delivered by touchEvents.
const (
	touchDown = iota
	touchMove
	touchUp
	touchCancel
)

// touchEvents, when set (a phone's window driver sets it), returns the
// platform's touch events one at a time, in order, in the shown surface's
// image coordinates; ok is false when none is waiting. Reading events
// instead of sampling which fingers are down loses no tap, however short,
// and a long press lasts exactly as long as the finger stays down.
var touchEvents func() (kind, id int, x, y float64, ok bool)

// touchPointer turns a touch screen into the one pointer AhdCode programs
// know: a finger down presses, moving it drags, lifting it releases, so a tap
// is a click. Only the first finger counts until it lifts. Once a touch has
// been seen, the mouse is no longer read (a phone reports no hover). A
// desktop reports no touches, so there it reads the mouse exactly as before.
type touchPointer struct {
	ids          []ebiten.TouchID
	id           ebiten.TouchID
	active, seen bool
	x, y         int
}

// read returns this frame's pointer. Call it once per frame.
func (t *touchPointer) read() pointerInput {
	if touchEvents != nil {
		return t.readEvents()
	}
	if t.active {
		if inpututil.IsTouchJustReleased(t.id) {
			t.active = false
			return pointerInput{x: t.x, y: t.y, justReleased: true}
		}
		t.x, t.y = ebiten.TouchPosition(t.id)
		return pointerInput{x: t.x, y: t.y, pressed: true}
	}
	t.ids = inpututil.AppendJustPressedTouchIDs(t.ids[:0])
	if len(t.ids) > 0 {
		t.id, t.active, t.seen = t.ids[0], true, true
		t.x, t.y = ebiten.TouchPosition(t.id)
		return pointerInput{x: t.x, y: t.y, pressed: true, justPressed: true}
	}
	if t.seen {
		return pointerInput{x: t.x, y: t.y}
	}
	x, y := ebiten.CursorPosition()
	return pointerInput{
		x: x, y: y,
		pressed:      ebiten.IsMouseButtonPressed(ebiten.MouseButtonLeft),
		justPressed:  inpututil.IsMouseButtonJustPressed(ebiten.MouseButtonLeft),
		justReleased: inpututil.IsMouseButtonJustReleased(ebiten.MouseButtonLeft),
	}
}

// readEvents takes the waiting touch events. Moves of the followed finger
// only move the pointer; a finger going down or up is a state change, and at
// most one is taken per tick, so a tap that went down and up between two
// ticks is still a press in one tick and a release in the next. A cancelled
// touch (the system took the gesture) is released where nothing is hit.
func (t *touchPointer) readEvents() pointerInput {
	for {
		kind, id, x, y, ok := touchEvents()
		if !ok {
			return pointerInput{x: t.x, y: t.y, pressed: t.active}
		}
		ix, iy := int(math.Floor(x)), int(math.Floor(y))
		switch {
		case kind == touchDown && !t.active:
			t.active, t.seen, t.id, t.x, t.y = true, true, ebiten.TouchID(id), ix, iy
			return pointerInput{x: ix, y: iy, pressed: true, justPressed: true}
		case !t.active || ebiten.TouchID(id) != t.id:
			// Another finger, or a finger this surface never saw go down.
		case kind == touchMove:
			t.x, t.y = ix, iy
		case kind == touchUp:
			t.active, t.x, t.y = false, ix, iy
			return pointerInput{x: ix, y: iy, justReleased: true}
		case kind == touchCancel:
			t.active, t.x, t.y = false, -1, -1
			return pointerInput{x: -1, y: -1, justReleased: true}
		}
	}
}
