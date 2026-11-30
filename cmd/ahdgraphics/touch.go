package main

import (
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
