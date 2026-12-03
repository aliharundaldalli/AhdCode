package main

import (
	"errors"
	"math"
	"runtime"
	"sync"

	"ahdidentity"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/inpututil"
)

// The window shows the image render draws and turns mouse and keyboard input
// into model changes and events. Only the window library's window, input,
// and texture upload are used; every widget is drawn by render.go.

// repeatDelay and repeatEvery (in ticks at 30 per second) repeat the editing
// keys of a TextInput while they are held. Window.onKey never repeats.
const (
	repeatDelay = 15
	repeatEvery = 2
)

// platformIME connects a platform input method (a phone's on-screen
// keyboard) to the focused text field. A desktop has none: newPlatformIME
// stays nil and typing is read from the keyboard as before.
type platformIME interface {
	// receive applies what the input method did since the last tick; it
	// runs before this tick's taps are read.
	receive()
	// update follows the focus and caret after this tick's taps and
	// reports whether a text field is being edited through the input
	// method, in which case keys are not read again.
	update() (handled bool)
	// editing reports whether a text field is being edited through it.
	editing() bool
}

var newPlatformIME func(w *window) platformIME

// fillScreen makes every Window take the whole screen, whatever its size and
// resizing mode: a phone's window driver sets it (a Window is a screen
// there). Desktop drivers leave it false.
var fillScreen bool

type window struct {
	session *session

	readyOnce sync.Once
	ready     chan struct{}

	scale     float64
	title     string
	resizable bool
	ticks     int
	caret     bool
	texture   *ebiten.Image
	keys      []ebiten.Key
	chars     []rune
	lastClick int
	lastX     int
	lastY     int
	touch     touchPointer
	ime       platformIME
}

func (w *window) Update() error {
	w.readyOnce.Do(func() {
		close(w.ready)
		// The window is up: finish AhdCode's application identity.
		ahdidentity.Apply()
	})
	s := w.session
	if s.closeRequested.Load() {
		return ebiten.Termination
	}
	m := s.model
	m.mu.Lock()
	title := m.title
	m.mu.Unlock()
	if title != w.title {
		ebiten.SetWindowTitle(title)
		w.title = title
	}
	if resizable := m.isResizable(); resizable != w.resizable {
		w.resizable = resizable
		if resizable {
			ebiten.SetWindowSizeLimits(160, 120, maxDimension, maxDimension)
			ebiten.SetWindowResizingMode(ebiten.WindowResizingModeEnabled)
		} else {
			ebiten.SetWindowResizingMode(ebiten.WindowResizingModeDisabled)
		}
	}
	w.ticks++
	m.tickAnimation()
	if w.ticks%caretBlinkTicks == 0 {
		w.caret = !w.caret
		m.mu.Lock()
		m.dirty = true
		m.mu.Unlock()
	}
	if !ebiten.IsFocused() || s.closed.Load() {
		return nil
	}
	if w.ime != nil {
		w.ime.receive()
	}
	w.pollMouse()
	if w.ime != nil && w.ime.update() {
		// The input method handled this tick's text input.
		s.changed()
		return nil
	}
	w.pollKeys()
	// Every change the user made in this frame is reported once.
	s.changed()
	return nil
}

func (w *window) pollMouse() {
	s := w.session
	pointer := w.touch.read()
	x, y := int(math.Floor(float64(pointer.x)/w.scale)), int(math.Floor(float64(pointer.y)/w.scale))
	if pointer.justPressed {
		double := w.lastClick >= 0 && w.ticks-w.lastClick <= 15 && absInt(x-w.lastX) < 4 && absInt(y-w.lastY) < 4
		w.lastClick, w.lastX, w.lastY = w.ticks, x, y
		s.model.pressAt(x, y, double)
		if imeTrace != nil {
			s.model.mu.Lock()
			focus := s.model.focus
			s.model.mu.Unlock()
			imeTrace("pointer press at %d,%d; focus %d", x, y, focus)
		}
		s.reportSort()
		s.menuActivated(s.model.takeMenu())
	} else if pointer.pressed {
		s.model.drag(x, y)
	} else {
		s.model.hover(x, y)
	}
	if pointer.justReleased {
		clicked := s.model.release(x, y)
		if imeTrace != nil {
			imeTrace("pointer release at %d,%d; click %d", x, y, clicked)
		}
		s.clicked(clicked)
	}
	if kind, id, gx, gy, ok := s.model.takePointer(); ok {
		s.emitPointer(kind, id, gx, gy)
	}
	if dx, dy := ebiten.Wheel(); (dx != 0 || dy != 0) && !math.IsNaN(dx) && !math.IsNaN(dy) {
		if ebiten.IsKeyPressed(ebiten.KeyShift) {
			// Shift turns a mouse wheel sideways.
			dx, dy = dy, 0
		}
		s.model.wheel(x, y, math.Max(-10, math.Min(10, dx)), math.Max(-10, math.Min(10, dy)))
	}
}

// pollKeys edits the focused text field, moves the focus with Tab and
// Shift+Tab, activates the focused Button with Enter or Space, the focused
// Checkbox with Space, and the focused Select with either, moves a list's
// selection with the arrow and page keys, and reports each key press, once,
// to a program listening for keys.
func modifierState() (command, shift, alt bool) {
	shift = ebiten.IsKeyPressed(ebiten.KeyShiftLeft) || ebiten.IsKeyPressed(ebiten.KeyShiftRight)
	alt = ebiten.IsKeyPressed(ebiten.KeyAltLeft) || ebiten.IsKeyPressed(ebiten.KeyAltRight)
	if runtime.GOOS == "darwin" {
		command = ebiten.IsKeyPressed(ebiten.KeyMetaLeft) || ebiten.IsKeyPressed(ebiten.KeyMetaRight)
	} else {
		command = ebiten.IsKeyPressed(ebiten.KeyControlLeft) || ebiten.IsKeyPressed(ebiten.KeyControlRight)
	}
	return command, shift, alt
}

func (w *window) pollKeys() {
	s, m := w.session, w.session.model
	command, shift, alt := modifierState()
	w.keys = inpututil.AppendJustPressedKeys(w.keys[:0])
	for _, key := range w.keys {
		name, known := keyNames[key]
		if !known {
			continue
		}
		// A command chord belongs to the focused text editor when it is an
		// editing chord, and otherwise to the one menu item that owns it.
		// Either way it is not typed and not delivered to Window.onKey.
		if command {
			id, copied, didCopy, _ := m.applyChord(runtime.GOOS, true, alt, shift, name)
			if didCopy {
				s.emit(event{Event: "clipboard", Text: copied})
			}
			if id != 0 {
				s.menuActivated(id)
			}
			continue
		}
		switch name {
		case "Tab":
			if shift {
				m.focusPrevious()
			} else {
				m.focusNext()
			}
		case "Escape":
			if !m.closeMenus() {
				m.escape()
			}
		case "Enter", "Space":
			if name == "Enter" && m.focusedKind() == kindTextArea {
				m.editMove(name, shift)
			} else {
				s.clicked(m.activateFocused(name == "Space"))
			}
		default:
			if !m.navigate(name) {
				m.editMove(name, shift)
			}
		}
		s.pressedKey(name)
	}
	if !command {
		for _, key := range []ebiten.Key{ebiten.KeyBackspace, ebiten.KeyDelete, ebiten.KeyArrowLeft, ebiten.KeyArrowRight,
			ebiten.KeyArrowUp, ebiten.KeyArrowDown, ebiten.KeyPageUp, ebiten.KeyPageDown} {
			held := inpututil.KeyPressDuration(key)
			if held > repeatDelay && (held-repeatDelay)%repeatEvery == 0 {
				if !m.navigate(keyNames[key]) {
					m.editMove(keyNames[key], shift)
				}
			}
		}
		w.chars = ebiten.AppendInputChars(w.chars[:0])
		if len(w.chars) > 0 && (w.ime == nil || !w.ime.editing()) {
			m.insert(w.chars)
		}
	}
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

func (w *window) Layout(outsideWidth, outsideHeight int) (int, int) {
	m := w.session.model
	if (fillScreen || m.isResizable()) && outsideWidth > 0 && outsideHeight > 0 {
		m.resize(outsideWidth, outsideHeight)
	}
	m.mu.Lock()
	width, height := m.width, m.height
	m.mu.Unlock()
	scale := 1.0
	if monitor := ebiten.Monitor(); monitor != nil && monitor.DeviceScaleFactor() > 0 {
		scale = monitor.DeviceScaleFactor()
	}
	if math.Ceil(float64(width)*scale)*math.Ceil(float64(height)*scale) > maxDimension*maxDimension {
		scale = 1
	}
	if scale != w.scale {
		w.scale = scale
		m.mu.Lock()
		m.dirty = true
		m.mu.Unlock()
	}
	return int(math.Ceil(float64(width) * scale)), int(math.Ceil(float64(height) * scale))
}

func (w *window) Draw(screen *ebiten.Image) {
	m := w.session.model
	m.mu.Lock()
	if m.dirty || w.texture == nil {
		img := render(frame{model: m, scale: w.scale, caretVisible: w.caret})
		m.dirty = false
		m.mu.Unlock()
		bounds := img.Bounds()
		if imeTrace != nil && (w.texture == nil || w.texture.Bounds().Size() != bounds.Size()) {
			imeTrace("render %dx%d", bounds.Dx(), bounds.Dy())
		}
		if w.texture == nil || w.texture.Bounds().Dx() != bounds.Dx() || w.texture.Bounds().Dy() != bounds.Dy() {
			if w.texture != nil {
				w.texture.Deallocate()
			}
			w.texture = ebiten.NewImage(bounds.Dx(), bounds.Dy())
		}
		w.texture.WritePixels(img.Pix)
	} else {
		m.mu.Unlock()
	}
	screen.DrawImage(w.texture, nil)
}

// runWindow opens the window on the main thread and serves the protocol
// beside it. It returns once the window is gone and the runtime has closed
// the pipe or sent close.
func runWindow(s *session) error {
	m := s.model
	w := &window{session: s, ready: make(chan struct{}), scale: 1, title: m.title, lastClick: -1}
	if newPlatformIME != nil {
		w.ime = newPlatformIME(w)
	}
	ebiten.SetWindowTitle(m.title)
	ebiten.SetWindowSize(m.width, m.height)
	ebiten.SetWindowResizingMode(ebiten.WindowResizingModeDisabled)
	ebiten.SetRunnableOnUnfocused(true)
	ahdidentity.Prepare()
	ebiten.SetTPS(30)

	served := make(chan struct{})
	started := make(chan bool, 1)
	go func() {
		defer close(served)
		select {
		case <-w.ready:
		case <-s.windowGone:
			started <- false
			return
		}
		started <- true
		if s.send(response{ID: s.openID, OK: true}) != nil {
			s.closeRequested.Store(true)
			return
		}
		s.serve()
		// The program closed the pipe or asked for close: end the window.
		s.closeRequested.Store(true)
	}()

	err := runGame(w)
	close(s.windowGone)
	s.emitClosed()
	if !<-started {
		message := "could not open a window"
		if err != nil {
			message += ": no usable display was found"
		}
		_ = s.send(response{ID: s.openID, Error: message})
		return errors.New(message)
	}
	<-served
	return nil
}
