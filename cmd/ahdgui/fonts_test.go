package main

import "golang.org/x/image/font"

// Tests measure and draw text the way a fresh Window does. Each call uses a
// cache of its own, so tests share no face either.

func measureText(text string) int { return newFontCache().measureText(text) }

func faceAt(scale float64) font.Face { return newFontCache().face(scale) }
