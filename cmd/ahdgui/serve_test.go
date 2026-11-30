package main

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"testing"
)

// In a program built in-process every Window is a session in the same
// process, each on its own goroutine, measuring and drawing text at once.
// (The helper ran one Window per process.) Run with -race: sessions must not
// share mutable text state.
func TestConcurrentSessionsShareNoTextState(t *testing.T) {
	const sessions = 4
	var group sync.WaitGroup
	outputs := make([]string, sessions)
	for index := 0; index < sessions; index++ {
		group.Add(1)
		go func(index int) {
			defer group.Done()
			lines := []string{
				`{"op":"open","id":1,"version":3,"width":320,"height":240,"title":"t","headless":true}`,
				`{"op":"add","id":2,"kind":"column","spacing":8,"padding":12}`,
			}
			for item := 0; item < 40; item++ {
				lines = append(lines, fmt.Sprintf(`{"op":"add","id":%d,"parent":1,"kind":"label","text":"Satır %d: çay ☕ %d"}`, item+3, item, index))
			}
			lines = append(lines, `{"op":"close","id":99}`)
			var output bytes.Buffer
			if code := serveStreams(strings.NewReader(strings.Join(lines, "\n")+"\n"), &output); code != 0 {
				t.Errorf("session %d exited with %d", index, code)
			}
			outputs[index] = output.String()
		}(index)
	}
	group.Wait()
	for index, output := range outputs {
		if strings.Count(output, `"ok":true`) != 43 {
			t.Fatalf("session %d answered:\n%s", index, output)
		}
	}
}

// Each Window lays out and draws under its own model lock. Several models
// in one process must therefore not share a font.Face, which x/image does
// not make safe for concurrent use. Run with -race.
func TestConcurrentWindowsRenderIndependently(t *testing.T) {
	const windows = 4
	var group sync.WaitGroup
	for index := 0; index < windows; index++ {
		group.Add(1)
		go func(index int) {
			defer group.Done()
			m := newModel("t", 320, 240, nil)
			root := mustAdd(t, m, 0, "column", "")
			for item := 0; item < 20; item++ {
				mustAdd(t, m, root, "label", fmt.Sprintf("Satır %d: çay ☕ %d", item, index))
				mustAdd(t, m, root, "button", "Kaydet")
			}
			for step := 0; step < 5; step++ {
				m.mu.Lock()
				img := render(frame{model: m, scale: 1 + float64(step%2)})
				m.mu.Unlock()
				if img.Bounds().Dx() == 0 {
					t.Errorf("window %d drew nothing", index)
				}
			}
		}(index)
	}
	group.Wait()
}

// A headless script may stand in for the platform's pause and resume; the
// session reports each as an event, in script order.
func TestScriptedLifecycleEvents(t *testing.T) {
	replies, events := run(t,
		`{"op":"open","id":1,"version":3,"width":100,"height":80,"title":"t","headless":true,"script":[{"event":"pause"},{"event":"resume"},{"event":"pause"}]}`,
		`{"op":"wait","id":2}`, `{"op":"next","id":3}`, `{"op":"next","id":4}`, `{"op":"close","id":5}`)
	var names []string
	for _, value := range events {
		names = append(names, value.Event)
	}
	if strings.Join(names, " ") != "pause resume pause" || len(replies) != 5 {
		t.Fatalf("events %v replies %+v", names, replies)
	}
}
