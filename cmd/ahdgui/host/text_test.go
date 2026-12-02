package host

import "testing"

type recordingPlatform struct{ calls []string }

func (p *recordingPlatform) Start(generation int64, value string, anchor, caret int64, kind string) {
	p.calls = append(p.calls, "start "+value+" "+kind)
}
func (p *recordingPlatform) Select(generation int64, anchor, caret int64) {
	p.calls = append(p.calls, "select")
}
func (p *recordingPlatform) Stop(generation int64) { p.calls = append(p.calls, "stop") }

func resetText(t *testing.T, platform TextPlatform) {
	t.Helper()
	text.Lock()
	text.platform, text.active, text.events = platform, 0, nil
	text.Unlock()
	t.Cleanup(func() {
		text.Lock()
		text.platform, text.active, text.events = nil, 0, nil
		text.Unlock()
	})
}

// Without a platform field nothing starts, so a desktop is unaffected.
func TestTextWithoutPlatform(t *testing.T) {
	resetText(t, nil)
	if TextStart("a", 0, 1, "text") != 0 || TextSelect(0, 0) != 0 || TextActive() != 0 {
		t.Fatal("a text field started without a platform")
	}
}

// Generations grow with every start and selection; a stop applies only to
// the active generation; snapshots and actions are queued in order.
func TestTextGenerationsAndQueue(t *testing.T) {
	platform := &recordingPlatform{}
	resetText(t, platform)
	first := TextStart("Ayşe", 0, 4, "text")
	second := TextSelect(1, 1)
	if first == 0 || second <= first || TextActive() != second {
		t.Fatalf("generations %d %d active %d", first, second, TextActive())
	}
	TextStop(first) // stale: ignored
	if TextActive() != second {
		t.Fatal("a stale stop stopped the field")
	}
	TextState(second, "Ayşe!", 5, 5, 0, 0)
	TextAction(second, "ended")
	if TextActive() != 0 {
		t.Fatal("ended left the field active")
	}
	if event, ok := NextText(); !ok || event.Text != "Ayşe!" || event.Generation != second {
		t.Fatalf("first event %+v", event)
	}
	if event, ok := NextText(); !ok || event.Action != "ended" {
		t.Fatalf("second event %+v", event)
	}
	if _, ok := NextText(); ok {
		t.Fatal("an extra event")
	}
	TextStop(second)
	if len(platform.calls) != 2 || platform.calls[0] != "start Ayşe text" || platform.calls[1] != "select" {
		t.Fatalf("calls %v", platform.calls)
	}
}

// A full queue drops only snapshots a newer one of the same generation
// holds; actions and the newest text are kept.
func TestTextQueueBound(t *testing.T) {
	resetText(t, &recordingPlatform{})
	generation := TextStart("", 0, 0, "text")
	TextAction(generation, "tab")
	for index := range maxTextEvents + 10 {
		TextState(generation, string(rune('a'+index%26)), 1, 1, 0, 0)
	}
	TextState(generation, "last", 4, 4, 0, 0)
	var actions int
	var last TextEvent
	count := 0
	for {
		event, ok := NextText()
		if !ok {
			break
		}
		count++
		if event.Action != "" {
			actions++
		}
		last = event
	}
	if actions != 1 || last.Text != "last" || count > maxTextEvents+1 {
		t.Fatalf("actions %d last %q count %d", actions, last.Text, count)
	}
}

// Showing another screen stops the platform field.
func TestTextStopsWhenScreenChanges(t *testing.T) {
	platform := &recordingPlatform{}
	resetText(t, platform)
	TextStart("x", 0, 1, "text")
	var s stack
	first, second := &entry{laidOut: true}, &entry{laidOut: true}
	s.pending = []*entry{first}
	s.step(false, false)
	TextStart("x", 0, 1, "text")
	s.pending = []*entry{second}
	s.step(false, false)
	if TextActive() != 0 || platform.calls[len(platform.calls)-1] != "stop" {
		t.Fatalf("calls %v active %d", platform.calls, TextActive())
	}
}
