package notchterm

import (
	"strings"
	"testing"
	"time"

	"github.com/go-macos/hotkey"
	"github.com/go-widgets/vt"
)

func TestDefaultConfigValid(t *testing.T) {
	c := DefaultConfig()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestParseHotkey(t *testing.T) {
	for _, s := range []string{"ctrl+grave", "Control+`", "ctrl+Backtick", "option+command+space"} {
		if _, err := ParseHotkey(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	c, _ := ParseHotkey("ctrl+`")
	if c.Key != keyGrave || c.Mods != hotkey.Control {
		t.Errorf("ctrl+` = %+v", c)
	}
	for _, s := range []string{"grave", "+`", "nope+`", "ctrl+nope", ""} {
		if _, err := ParseHotkey(s); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}

func TestConfigRefusals(t *testing.T) {
	cases := map[string]func(*Config){
		"hotkey":    func(c *Config) { c.Hotkey = "grave" }, // no modifier
		"width":     func(c *Config) { c.Width = 0 },
		"width big": func(c *Config) { c.Width = 1.5 },
		"height":    func(c *Config) { c.Height = -1 },
		"font size": func(c *Config) { c.FontSize = 2 },
		"shell":     func(c *Config) { c.Shell = "/bin/sh\n" },
	}
	for name, mut := range cases {
		c := DefaultConfig()
		mut(&c)
		err := c.Validate()
		if err == nil || !strings.Contains(err.Error(), strings.Fields(name)[0]) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestArgvAndEnv(t *testing.T) {
	c := DefaultConfig()
	env := map[string]string{"SHELL": "/bin/bash"}
	get := func(k string) string { return env[k] }
	if got := c.Argv(get); got[0] != "/bin/bash" || got[1] != "-l" {
		t.Errorf("argv %v", got)
	}
	if got := c.Argv(func(string) string { return "" }); got[0] != "/bin/zsh" {
		t.Errorf("fallback %v", got)
	}
	c.Shell = "/bin/fish"
	if got := c.Argv(get); got[0] != "/bin/fish" {
		t.Errorf("explicit %v", got)
	}
	out := Env([]string{"A=1", "TERM=dumb", "COLORTERM=no"})
	if strings.Join(out, " ") != "A=1 TERM=xterm-256color COLORTERM=truecolor" {
		t.Errorf("env %v", out)
	}
	if c.Layout().WidthFrac != 0.6 {
		t.Error("layout")
	}
}

func TestIndexed(t *testing.T) {
	cases := map[int]RGB{
		-1: {0, 0, 0}, 1: {0xcd, 0x31, 0x31}, 16: {0, 0, 0}, 21: {0, 0, 255},
		196: {255, 0, 0}, 231: {255, 255, 255}, 232: {8, 8, 8}, 255: {238, 238, 238}, 256: {0, 0, 0},
	}
	for n, want := range cases {
		if got := Indexed(n); got != want {
			t.Errorf("Indexed(%d) = %v, want %v", n, got, want)
		}
	}
}

func TestRowSpans(t *testing.T) {
	tm := vt.New(6, 2)
	tm.WriteString("\x1b[31mab\x1b[0m c\x1b[1;7md\x1b[0m")
	th := DefaultTheme
	sp := RowSpans(tm, 0, th, false)
	if len(sp) < 4 || sp[0].Text != "ab" || sp[0].FG != Indexed(1) || sp[1].Text != " c" || sp[1].FG != th.FG {
		t.Fatalf("spans %+v", sp)
	}
	if last := sp[len(sp)-2]; last.Text != "d" || !last.Bold || last.FG != th.BG || last.BG != th.FG {
		t.Errorf("inverse bold span %+v", last)
	}
	// Cursor on row 0, column 5 after "abc d" plus pending: put it on row 1.
	tm.WriteString("\r\nx")
	sp = RowSpans(tm, 1, th, true)
	if got := sp[1]; got.BG != th.FG || got.Text != " " {
		t.Errorf("cursor not reversed: %+v", sp)
	}
	if sp = RowSpans(tm, 1, th, false); sp[0].BG != th.BG {
		t.Errorf("cursor drawn while off: %+v", sp)
	}
	// Direct colour, underline, italic and a wide character (tail skipped).
	tm.WriteString("\x1b[H\x1b[2J\x1b[38;2;1;2;3;4;3m\u4e2dz")
	sp = RowSpans(tm, 0, th, false)
	if sp[0].FG != (RGB{1, 2, 3}) || !sp[0].Underline || !sp[0].Italic || !strings.HasPrefix(sp[0].Text, "\u4e2dz") {
		t.Errorf("direct/wide %+v", sp)
	}
}

func TestGridFor(t *testing.T) {
	if c, r := GridFor(800, 400, 8, 16); c != 100 || r != 25 {
		t.Errorf("%d x %d", c, r)
	}
	if c, r := GridFor(1, 1, 8, 16); c != 1 || r != 1 {
		t.Errorf("min %d x %d", c, r)
	}
	if c, r := GridFor(1e9, 1e9, 1, 1); c != vt.MaxCols || r != vt.MaxRows {
		t.Errorf("max %d x %d", c, r)
	}
	if c, r := GridFor(10, 10, 0, 0); c != 1 || r != 1 {
		t.Errorf("zero cell %d x %d", c, r)
	}
}

func TestTranslate(t *testing.T) {
	const cmd, ctrl, alt, shift = flagCommand, flagControl, flagOption, flagShift
	cases := []struct {
		code  uint16
		chars string
		flags uint64
		want  Action
	}{
		{0, "a", 0, Action{Kind: SendText, Rune: 'a'}},
		{0, "A", shift, Action{Kind: SendText, Rune: 'A', Mod: vt.ModShift}},
		{8, "c", ctrl, Action{Kind: SendText, Rune: 'c', Mod: vt.ModCtrl}},
		{0, "f", alt, Action{Kind: SendText, Rune: 'f', Mod: vt.ModAlt}},
		{126, "\uF700", 0, Action{Kind: SendKey, Key: vt.KeyUp}},
		{36, "\r", shift, Action{Kind: SendKey, Key: vt.KeyEnter, Mod: vt.ModShift}},
		{8, "c", cmd, Action{Kind: Copy}},
		{9, "V", cmd, Action{Kind: Paste}},
		{13, "w", cmd, Action{Kind: Hide}},
		{47, ".", cmd, Action{Kind: Hide}},
		{12, "q", cmd, Action{}},
		{200, "\uF8FF", 0, Action{}},
		{200, "", 0, Action{}},
		{200, "\xff", 0, Action{}},
	}
	for _, c := range cases {
		if got := Translate(c.code, c.chars, c.flags); got != c.want {
			t.Errorf("Translate(%d,%q,%#x) = %+v, want %+v", c.code, c.chars, c.flags, got, c.want)
		}
	}
}

func TestEscTwice(t *testing.T) {
	var e EscTwice
	t0 := time.Unix(100, 0)
	if e.Press(t0) {
		t.Fatal("first press completed a pair")
	}
	if !e.Press(t0.Add(300 * time.Millisecond)) {
		t.Fatal("second press within the window did not")
	}
	if e.Press(t0.Add(350 * time.Millisecond)) {
		t.Fatal("the pair was not consumed")
	}
	if e.Press(t0.Add(2 * time.Second)) {
		t.Fatal("a late press completed a pair")
	}
	e2 := EscTwice{Window: time.Second}
	e2.Press(t0)
	if !e2.Press(t0.Add(900 * time.Millisecond)) {
		t.Fatal("custom window ignored")
	}
}
