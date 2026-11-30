package main

import (
	"errors"

	"github.com/hajimehoshi/ebiten/v2"
)

// runGame runs the window loop and turns a library panic into an error.
func runGame(w *window) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = errors.New("the window library stopped")
		}
	}()
	return ebiten.RunGame(w)
}
