package main

import (
	"bufio"
	"errors"
	"io"
)

// The helper has three kinds of files.
//
// Window driver files use Ebitengine. They run in the helper process and in
// a program built in-process (internal/build), unchanged:
//
//	window.go, keys.go, dialog_fallback.go, ime_mobile.go, touch.go
//
// Process files exist only in the helper executable:
//
//	main.go, rungame_process.go, dialog_darwin.go, dialog_windows.go, dialog_other.go
//
// Every other non-test file is the engine-independent core: the protocol,
// the session, the widget model, layout, editing, menus, and the software
// renderer. A program built in-process compiles the core and the window
// driver files and supplies its own runGame and nativeDialog (and, without a
// window, its own runWindow and fallbackDialog);
// TestGUIArchiveMatchesTheHelper keeps that copy identical to these files.

// serveStreams runs one helper session over input and output and returns the
// process exit code: a window or dialog session, or a headless test session.
func serveStreams(input io.Reader, output io.Writer) int {
	in := bufio.NewReaderSize(input, maxRequestBytes+1)
	out := bufio.NewWriter(output)

	first, err := readRequest(in)
	if err != nil {
		if !errors.Is(err, io.EOF) {
			_ = writeLine(out, response{Error: err.Error()})
		}
		return 1
	}
	if first.Op == "dialog" {
		reply := runDialog(first)
		reply.ID = first.ID
		_ = writeLine(out, reply)
		if !reply.OK {
			return 1
		}
		return 0
	}
	if err := validateOpen(first); err != nil {
		_ = writeLine(out, response{ID: first.ID, Error: err.Error()})
		return 1
	}
	s := newSession(first, in, out)
	if s.headless {
		// No window: widgets are still created, changed, and read, and the
		// test script stands in for the user.
		close(s.windowGone)
		if s.send(response{ID: first.ID, OK: true}) != nil {
			return 1
		}
		s.serve()
		return 0
	}
	if err := runWindow(s); err != nil {
		return 1
	}
	return 0
}

func newSession(first request, in *bufio.Reader, out *bufio.Writer) *session {
	model := newModel(first.Title, first.Width, first.Height, nil)
	if first.Clip != nil && validText(*first.Clip, maxClipboardRunes) {
		model.clipboard = *first.Clip
	}
	return &session{
		model:      model,
		in:         in,
		out:        out,
		headless:   first.Headless,
		openID:     first.ID,
		windowGone: make(chan struct{}),
		clicks:     map[int64]bool{},
		moves:      map[int64]bool{},
		drags:      map[int64]bool{},
		changes:    map[int64]bool{},
		menuClicks: map[int64]bool{},
		script:     first.Script,
	}
}
