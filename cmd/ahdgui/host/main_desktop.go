//go:build !android && !ios

package host

import (
	"errors"

	"github.com/hajimehoshi/ebiten/v2"
)

// Main runs program on a new goroutine and keeps the calling goroutine, the
// main thread, for the window loop. The loop starts when the first surface
// opens; Main returns when program has returned and the loop, if it ran, has
// ended.
func Main(program func()) {
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		defer programDone.Store(true)
		program()
	}()
	select {
	case <-finished:
		return
	case <-started:
	}
	running.Store(true)
	ebiten.SetWindowClosingHandled(true)
	// Every surface draws its whole frame, so clearing the screen first is
	// never needed. Without it, a frame in which nothing is drawn (no surface
	// open, window hidden) leaves the screen unmodified, and Ebitengine stops
	// presenting; clearing marked every such frame modified, and on macOS each
	// one asked a hidden window for a Metal drawable.
	ebiten.SetScreenClearedEveryFrame(false)
	tracef("loop start")
	err := runLoop()
	tracef("loop end: %v", err)
	if err == nil {
		err = errors.New("the window loop has ended")
	}
	state.mu.Lock()
	state.fail(err)
	state.mu.Unlock()
	<-finished
}

func runLoop() (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = errLibraryStopped
		}
	}()
	return ebiten.RunGame(loop{})
}
