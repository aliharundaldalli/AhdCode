//go:build android || ios

package main

// On a phone a focused text field is edited through the platform's own text
// field and its on-screen keyboard (see the bridge in ime.go). The phone's
// driver (generated with the program) connects platformText to the window
// loop's text queue and imeTrace to its trace.
func init() { newPlatformIME = newMirrorIME }

// mirrorIME is a window's view of the process's one bridge.
type mirrorIME struct{ w *window }

func newMirrorIME(w *window) platformIME {
	if platformText == nil {
		// No platform field: a hardware keyboard still types through the
		// key events.
		return nil
	}
	if sharedBridge == nil {
		sharedBridge = &textBridge{platform: platformText, trace: imeTrace}
	}
	return mirrorIME{w: w}
}

// sharedBridge is the bridge of the process's platform field; only the
// window loop goroutine uses it.
var sharedBridge *textBridge

func (i mirrorIME) receive()      { sharedBridge.receive() }
func (i mirrorIME) update() bool  { return sharedBridge.update(i.w.session) }
func (i mirrorIME) editing() bool { return sharedBridge.editing(i.w.session) }
