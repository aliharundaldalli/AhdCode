package main

import (
	"sort"
	"testing"
)

// The Ebitengine driver's key table names exactly the keys the core knows.
// cmd/ahdgui keeps the same list (TestGraphicsAndGUIKeyNamesAgree in
// internal/build).
func TestKeyNamesMatchTheDriver(t *testing.T) {
	driver := map[string]bool{}
	for _, name := range keyNames {
		driver[name] = true
	}
	core := map[string]bool{}
	for _, name := range keyNameList {
		core[name] = true
	}
	var missing []string
	for name := range driver {
		if !core[name] {
			missing = append(missing, "core lacks "+name)
		}
	}
	for name := range core {
		if !driver[name] {
			missing = append(missing, "driver lacks "+name)
		}
	}
	sort.Strings(missing)
	if len(missing) != 0 || len(keyNameList) != len(core) {
		t.Fatalf("key names differ: %v (list has %d entries, %d distinct)", missing, len(keyNameList), len(core))
	}
}
