// Package host runs every window of a program built in-process inside one
// Ebitengine game loop on the program's main thread.
//
// Ebitengine allows exactly one RunGame per process, on the main thread. The
// AhdCode helpers satisfied that by running one window per process. In-process
// there is one process for all Windows and Canvases, so the host keeps them as
// a stack of surfaces in a single OS window: the most recently opened open
// surface is shown and receives input; closing it reveals the one beneath.
// That is the screen model AhdCode uses on phones, run on the desktop. The
// window is hidden while no surface is open, and the loop ends when the
// program does.
//
// The runtime hands the main thread to Main before the program starts; each
// window driver calls Run from its session goroutine, which blocks until that
// surface is finished, exactly as ebiten.RunGame blocks in the helper.
package host

import (
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
)

// Surface is one window's game: the helpers' own window types.
type Surface = ebiten.Game

// errLibraryStopped is what a surface's panic becomes, as in the helpers.
var errLibraryStopped = errors.New("the window library stopped")

// entry is one surface on the stack.
type entry struct {
	game     Surface
	activate func()
	done     chan error
	finished bool
	// laidOut is set once Ebitengine has called Layout with this surface
	// shown. Ebitengine lays a frame out before it updates and draws it, so
	// a surface shown in the middle of a frame waits one frame: the helpers'
	// windows compute their display scale in Layout and must not be updated
	// or drawn before it.
	laidOut bool
}

func (e *entry) finish(err error) {
	if !e.finished {
		e.finished = true
		e.done <- err
	}
}

// stack is the host's state, apart from Ebitengine so it can be tested
// without a display. Every method is called with mu held.
type stack struct {
	mu      sync.Mutex
	pending []*entry
	open    []*entry
	shown   *entry
	failure error // set once the loop has ended; later surfaces fail with it
}

// step decides one frame: it admits pending surfaces, applies a request to
// close the window to the top surface, and returns the surface to update and
// draw (nil when none is open) and whether the window should be visible.
// stop reports that the loop must end because the program has finished.
func (s *stack) step(closing, programDone bool) (top *entry, visible, stop bool) {
	s.open = append(s.open, s.pending...)
	s.pending = nil
	if closing && len(s.open) > 0 {
		tracef("closing the top surface (%d open)", len(s.open))
		s.pop(nil)
	}
	if programDone {
		for len(s.open) > 0 {
			s.pop(nil)
		}
		return nil, false, true
	}
	if len(s.open) == 0 {
		if s.shown != nil {
			stopTextOnScreenChange()
		}
		s.shown = nil
		return nil, false, false
	}
	top = s.open[len(s.open)-1]
	if top != s.shown {
		tracef("surface shown (%d open)", len(s.open))
		stopTextOnScreenChange()
		s.shown = top
		if top.activate != nil {
			top.activate()
		}
	}
	if !top.laidOut {
		return nil, true, false
	}
	return top, true, false
}

// layout marks the shown surface as laid out for this frame and returns it.
func (s *stack) layout() *entry {
	if s.shown != nil {
		s.shown.laidOut = true
	}
	return s.shown
}

// drawable is the shown surface, once it has been laid out.
func (s *stack) drawable() *entry {
	if s.shown != nil && s.shown.laidOut {
		return s.shown
	}
	return nil
}

// pop finishes the top surface.
func (s *stack) pop(err error) {
	top := s.open[len(s.open)-1]
	s.open = s.open[:len(s.open)-1]
	top.finish(err)
}

// remove finishes one surface wherever it is (a surface whose Update ended).
func (s *stack) remove(target *entry, err error) {
	for index, current := range s.open {
		if current == target {
			s.open = append(s.open[:index], s.open[index+1:]...)
			break
		}
	}
	target.finish(err)
}

// fail ends every surface, now and later, with err.
func (s *stack) fail(err error) {
	s.failure = err
	for _, current := range append(s.open, s.pending...) {
		current.finish(err)
	}
	s.open, s.pending, s.shown = nil, nil, nil
}

// trace, set by AHDCODE_HOST_TRACE=1 (or SetTrace), writes the loop's
// transitions to standard error with a timestamp, to place platform messages
// in time. On a phone standard error is the device log.
var trace atomic.Bool

func init() { trace.Store(os.Getenv("AHDCODE_HOST_TRACE") == "1") }

// SetTrace turns the trace on or off; a phone's activity turns it on when
// it was started for a test.
func SetTrace(on bool) { trace.Store(on) }

// Tracef writes to the same trace, for the window drivers.
func Tracef(format string, arguments ...any) { tracef(format, arguments...) }

func tracef(format string, arguments ...any) {
	if trace.Load() {
		fmt.Fprintf(os.Stderr, "host %s "+format+"\n", append([]any{time.Now().Format("15:04:05.000")}, arguments...)...)
	}
}

var (
	state       stack
	started     = make(chan struct{})
	startOnce   sync.Once
	programDone atomic.Bool
	running     atomic.Bool
	// hidden is set while the host itself keeps the window hidden. The
	// window's first appearance is Ebitengine's: it keeps a new window
	// hidden until a frame is ready to present (on macOS forcing it visible
	// earlier made the system log failed Metal drawable allocations). So the
	// host only hides a shown window and shows again a window it hid. Only
	// the loop goroutine uses it.
	hidden bool
)

// Run shows game as the top surface and blocks until it is finished: its
// Update returned ebiten.Termination, the user closed the window while it was
// on top, or the program ended. activate re-applies the surface's window
// settings (title, size, tick rate) whenever it becomes the shown surface.
// Run fails if the loop could not start or has ended.
func Run(game Surface, activate func()) error {
	done := make(chan error, 1)
	state.mu.Lock()
	if state.failure != nil {
		state.mu.Unlock()
		return state.failure
	}
	state.pending = append(state.pending, &entry{game: game, activate: activate, done: done})
	state.mu.Unlock()
	startOnce.Do(func() { close(started) })
	return <-done
}

// lifecycleSurface is a surface that reports the application's pause and
// resume to its session: the GUI's Windows and the Graphics Canvases do.
type lifecycleSurface interface{ Lifecycle(kind string) }

// Lifecycle tells every open surface that the application was paused
// ("pause") or resumed ("resume"). A phone's platform calls it; a desktop
// never does. Each surface's session reports the event to the program, whose
// runtime runs the handler once per change of state.
func Lifecycle(kind string) {
	if kind != "pause" && kind != "resume" {
		return
	}
	state.mu.Lock()
	targets := append(append([]*entry(nil), state.open...), state.pending...)
	state.mu.Unlock()
	tracef("lifecycle %s to %d surfaces", kind, len(targets))
	for _, target := range targets {
		if surface, ok := target.game.(lifecycleSurface); ok {
			surface.Lifecycle(kind)
		}
	}
}

// Touch events reach the window drivers through a queue, in order. A
// phone's activity reports each one (Touch); the shown surface takes them
// (NextTouch), in its own image coordinates.
const maxTouchEvents = 1024

var touches struct {
	sync.Mutex
	events []touchEvent
	// outsideW and outsideH are the view's size and imageW and imageH the
	// shown surface's image size, from the last Layout.
	outsideW, outsideH float64
	imageW, imageH     float64
}

type touchEvent struct {
	kind, id int
	x, y     float64 // view coordinates in device-independent pixels
	at       time.Time
}

// Touch queues one touch event: kind 0 down, 1 move, 2 up, 3 cancel, for
// the finger id at (x, y) in device-independent pixels of the view. When the
// queue is full the oldest moves are dropped; downs and ups never are.
func Touch(kind, id int, x, y float64) {
	touches.Lock()
	defer touches.Unlock()
	reportedTouches.Add(1)
	if len(touches.events) >= maxTouchEvents {
		kept := touches.events[:0]
		for _, event := range touches.events {
			if event.kind != 1 {
				kept = append(kept, event)
			} else {
				takenTouches.Add(1) // dropped: it will never be taken
			}
		}
		touches.events = kept
	}
	touches.events = append(touches.events, touchEvent{kind: kind, id: id, x: x, y: y, at: time.Now()})
	if kind != 1 {
		tracef("touch event %d id %d at %.1f,%.1f (queued %d)", kind, id, x, y, len(touches.events))
	}
}

// NextTouch takes the oldest touch event, in the shown surface's image
// coordinates, as Ebitengine maps a view position to the screen: the image
// is scaled to fit the view, keeping its proportions, and centered.
func NextTouch() (kind, id int, x, y float64, ok bool) {
	touches.Lock()
	defer touches.Unlock()
	if len(touches.events) == 0 {
		return 0, 0, 0, 0, false
	}
	event := touches.events[0]
	touches.events = touches.events[1:]
	takenTouches.Add(1)
	x, y = event.x, event.y
	if touches.imageW > 0 && touches.imageH > 0 && touches.outsideW > 0 && touches.outsideH > 0 {
		scale := math.Min(touches.outsideW/touches.imageW, touches.outsideH/touches.imageH)
		x = (x - (touches.outsideW-touches.imageW*scale)/2) / scale
		y = (y - (touches.outsideH-touches.imageH*scale)/2) / scale
	}
	if event.kind != 1 {
		tracef("touch event %d id %d taken after %v at %.1f,%.1f", event.kind, event.id, time.Since(event.at).Round(time.Millisecond), x, y)
	}
	return event.kind, event.id, x, y, true
}

// frames counts the frames the loop has drawn; see Frames.
var frames atomic.Int64

// Frames is how many frames the loop has drawn. A phone's touch screen
// reports a finger as down or up, and Ebitengine reads that state once at
// the start of a frame (then runs that frame's updates), so a tap shorter
// than a frame would never be seen. Two frames drawn after a finger went down
// mean that at least one whole frame began with it down; the activity holds
// a lift back until then.
func Frames() int64 { return frames.Load() }

// backRequested is set by Back and taken by the next frame.
var backRequested atomic.Bool

// Back closes the top surface, as closing the window does on a desktop: on a
// phone the system back gesture means "close this screen". A desktop never
// calls it.
func Back() {
	tracef("back requested")
	backRequested.Store(true)
}

// touchIDs and lastTouches let the trace report touches; only the loop
// goroutine uses them.
var (
	touchIDs    []ebiten.TouchID
	lastTouches int
)

// loop is the one game Ebitengine runs.
type loop struct{}

// A key that reaches the screen right after a tap must go where that tap
// puts the focus (D12): a tap on a TextInput moves the keyboard focus to
// the platform text field, but only once the window loop has taken the
// tap. The platform asks TouchesSettled before it delivers a key: it is
// true once every touch it reported has been taken by an update that has
// finished, so whatever that update started (a text field) is already
// queued on the platform's thread.
var reportedTouches, takenTouches, settledTouches atomic.Int64

// TouchesSettled reports whether every touch reported so far has been
// handled by a finished update of the window loop.
func TouchesSettled() bool { return settledTouches.Load() >= reportedTouches.Load() }

// lastUpdate is when the loop last updated; only the loop goroutine uses
// it. A gap longer than a few frames is traced: no input is read meanwhile.
var lastUpdate time.Time

func (loop) Update() error {
	// Whatever this update takes from the touch queue is handled when it
	// returns.
	defer func() { settledTouches.Store(takenTouches.Load()) }()
	if now := time.Now(); trace.Load() {
		if !lastUpdate.IsZero() && now.Sub(lastUpdate) > 400*time.Millisecond {
			tracef("loop gap %d ms", now.Sub(lastUpdate).Milliseconds())
		}
		lastUpdate = now
	}
	state.mu.Lock()
	top, visible, stop := state.step(backRequested.Swap(false) || (running.Load() && ebiten.IsWindowBeingClosed()), programDone.Load())
	state.mu.Unlock()
	if stop {
		tracef("the program has ended; the loop ends")
		return ebiten.Termination
	}
	if trace.Load() {
		touchIDs = ebiten.AppendTouchIDs(touchIDs[:0])
		if len(touchIDs) != lastTouches {
			var where []string
			for _, id := range touchIDs {
				x, y := ebiten.TouchPosition(id)
				where = append(where, fmt.Sprintf("%d@%d,%d", id, x, y))
			}
			tracef("touches %d %v (frame %d)", len(touchIDs), where, frames.Load())
			lastTouches = len(touchIDs)
		}
	}
	switch {
	case !visible && !hidden && ebiten.IsWindowVisible():
		tracef("window hidden")
		ebiten.SetWindowVisible(false)
		hidden = true
	case visible && hidden:
		tracef("window shown again")
		ebiten.SetWindowVisible(true)
		hidden = false
	}
	if top == nil {
		return nil
	}
	if err := update(top.game); err != nil {
		state.mu.Lock()
		if errors.Is(err, ebiten.Termination) {
			err = nil
		}
		state.remove(top, err)
		state.mu.Unlock()
	}
	return nil
}

func update(game Surface) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = errLibraryStopped
		}
	}()
	return game.Update()
}

// drawnSize is the screen size of the last frame drawn; only the loop
// goroutine uses it.
var drawnSize image.Point

func (loop) Draw(screen *ebiten.Image) {
	defer frames.Add(1)
	if size := screen.Bounds().Size(); size != drawnSize {
		tracef("draw %dx%d (frame %d)", size.X, size.Y, frames.Load())
		drawnSize = size
	}
	state.mu.Lock()
	top := state.drawable()
	state.mu.Unlock()
	if top != nil {
		top.game.Draw(screen)
	}
}

func (loop) Layout(outsideWidth, outsideHeight int) (int, int) {
	state.mu.Lock()
	top := state.layout()
	state.mu.Unlock()
	width, height := max(outsideWidth, 1), max(outsideHeight, 1)
	if top != nil {
		width, height = top.game.Layout(outsideWidth, outsideHeight)
	}
	touches.Lock()
	if touches.outsideW != float64(outsideWidth) || touches.outsideH != float64(outsideHeight) {
		tracef("layout %dx%d", outsideWidth, outsideHeight)
	}
	touches.outsideW, touches.outsideH = float64(outsideWidth), float64(outsideHeight)
	touches.imageW, touches.imageH = float64(width), float64(height)
	touches.Unlock()
	return width, height
}
