package notchterm

import "testing"

func TestEnvDropsTheLaunchingTerminalsVariables(t *testing.T) {
	in := []string{"KEEP=1", "TERMINFO=/x", "TMUXISH=1"} // look-alikes that must stay
	for _, p := range hostVars {
		in = append(in, p+"v")
	}
	out := Env(in)
	want := map[string]bool{"KEEP=1": true, "TERMINFO=/x": true, "TMUXISH=1": true, "TERM=xterm-256color": true, "COLORTERM=truecolor": true}
	if len(out) != len(want) {
		t.Fatalf("got %v", out)
	}
	for _, e := range out {
		if !want[e] {
			t.Errorf("unexpected %q", e)
		}
	}
}

func TestComposed(t *testing.T) {
	const left = 123 // a macKeys entry: Option+Left keeps Alt
	if _, ok := macKeys[left]; !ok {
		t.Fatal("test key code is not a special key any more")
	}
	for _, c := range []struct {
		name      string
		code      uint16
		flags     uint64
		wantChars string
		wantFlags uint64
	}{
		{"dead key composition", 0, 0, "composed", 0},
		{"shift", 0, flagShift, "composed", flagShift},
		{"option composes", 0, flagOption, "composed", 0},
		{"option and shift", 0, flagOption | flagShift, "composed", flagShift},
		{"control wins", 0, flagOption | flagControl, "base", flagOption | flagControl},
		{"command wins", 0, flagOption | flagCommand, "base", flagOption | flagCommand},
		{"special key keeps alt", left, flagOption, "base", flagOption},
	} {
		gotChars, gotFlags := Composed(c.code, c.flags, "base", "composed")
		if gotChars != c.wantChars || gotFlags != c.wantFlags {
			t.Errorf("%s: got %q %#x, want %q %#x", c.name, gotChars, gotFlags, c.wantChars, c.wantFlags)
		}
	}
	if s, _ := Composed(0, flagOption, "e", ""); s != "" { // a dead key
		t.Errorf("a dead key produced %q", s)
	}
}
