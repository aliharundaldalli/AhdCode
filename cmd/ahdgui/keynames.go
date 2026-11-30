package main

// keyNameList is every normalized key name a program can see in
// Window.onKey or use in a menu shortcut. It is the engine-independent half
// of keys.go: the core validates names with it, and a driver maps its own
// key codes onto exactly these names (TestKeyNamesMatchTheDriver).
var keyNameList = func() []string {
	names := []string{"ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight", "Enter", "Escape", "Space", "Tab",
		"Backspace", "Delete", "Home", "End", "PageUp", "PageDown"}
	for offset := 0; offset < 26; offset++ {
		names = append(names, string(rune('A'+offset)))
	}
	for offset := 0; offset < 10; offset++ {
		names = append(names, string(rune('0'+offset)))
	}
	return names
}()

func keyNameKnown(name string) bool {
	for _, known := range keyNameList {
		if known == name {
			return true
		}
	}
	return false
}
