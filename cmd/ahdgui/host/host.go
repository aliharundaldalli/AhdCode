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
		s.shown = nil
		return nil, false, false
	}
	top = s.open[len(s.open)-1]
	if top != s.shown {
		tracef("surface shown (%d open)", len(s.open))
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

func (loop) Update() error {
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

func (loop) Draw(screen *ebiten.Image) {
	defer frames.Add(1)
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
	if top == nil {
		return max(outsideWidth, 1), max(outsideHeight, 1)
	}
	return top.game.Layout(outsideWidth, outsideHeight)
}
