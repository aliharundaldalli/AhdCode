//go:build android || ios

package host

import (
	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/mobile"
)

// On a phone the platform owns the main thread and calls the window loop
// itself, from the application's view. Ebitengine requires the game to be
// set during package initialization, so the loop is registered here, before
// the program starts. Every surface fills the screen.
func init() {
	ebiten.SetScreenClearedEveryFrame(false)
	mobile.SetGame(loop{})
}

// Main, on a phone, starts program and returns at once. When program has
// returned, the loop ends with ebiten.Termination, and Ebitengine ends the
// application, as the desktop process ends with the program.
func Main(program func()) {
	go func() {
		defer programDone.Store(true)
		program()
	}()
}
