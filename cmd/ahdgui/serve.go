package main

import (
	"bufio"
	"errors"
	"io"
)

// The helper is split into an engine-independent core and a small platform
// driver. The driver files open the real window and the system dialogs and
// are the only files that import the window library:
//
//	main.go, window.go, keys.go, dialog_darwin.go, dialog_windows.go,
//	dialog_other.go, dialog_fallback.go
//
// Every other non-test file is the core: the protocol, the session, the
// widget model, layout, editing, menus, and the software renderer. The core
// is also compiled into programs built in-process (internal/build), which
// supply their own driver; TestGUICoreArchiveMatchesTheHelper there keeps that
// copy identical to these files. A driver provides runWindow, nativeDialog,
// and fallbackDialog.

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
