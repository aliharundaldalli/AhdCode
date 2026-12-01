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
//	window.go, events.go, touch.go
//
// Process files exist only in the helper executable:
//
//	main.go, rungame_process.go
//
// Every other non-test file is the engine-independent core: the protocol,
// the session, the drawing model, and the software rasterizer. A program
// built in-process compiles the core and the window driver files and
// supplies its own runGame; TestGraphicsArchiveMatchesTheHelper keeps that
// copy identical to these files.

// serveStreams runs one helper session over input and output and returns the
// process exit code: a window session or a headless test session.
func serveStreams(input io.Reader, output io.Writer) int {
	in := bufio.NewReaderSize(input, maxRequestBytes+1)
	out := bufio.NewWriter(output)

	first, err := readRequest(in)
	if err != nil {
		if !errors.Is(err, io.EOF) {
			_ = writeResponse(out, response{Error: err.Error()})
		}
		return 1
	}
	if err := validateOpen(first); err != nil {
		_ = writeResponse(out, response{Error: err.Error()})
		return 1
	}
	s := &session{
		model:      newModel(first.Title, first.Width, first.Height, *first.Background),
		in:         in,
		out:        out,
		headless:   first.Headless,
		windowGone: make(chan struct{}),
		script:     first.Script,
		openID:     first.ID,
	}
	if s.headless {
		// No window: the Canvas still records, clears, and saves drawings,
		// and wait returns at once because there is no window to close.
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
