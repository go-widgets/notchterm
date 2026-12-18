package notchterm

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/go-macos/hotkey"
)

// Config is everything the user can set; the zero value is not valid, start
// from DefaultConfig.
type Config struct {
	Hotkey   string  // e.g. "ctrl+grave"; see hotkey.KeyNames
	Width    float64 // fraction of the screen width, (0,1]
	Height   float64 // fraction of the screen height, (0,1]
	Shell    string  // login shell; empty means $SHELL, then /bin/zsh
	FontName string  // empty means the system monospaced font
	FontSize float64 // points
	Ear      bool    // show the notch ear when the display has a notch
	NoMotion bool    // force the no-animation path (Reduce Motion also forces it)
}

// DefaultConfig is Control-` , 60 % x 40 %, 13 pt.
func DefaultConfig() Config {
	return Config{Hotkey: "ctrl+grave", Width: 0.6, Height: 0.4, FontSize: 13, Ear: true}
}

// keyGrave is kVK_ANSI_Grave, the key under Escape that go-macos/hotkey does
// not name yet (a Quake console's key).
const keyGrave hotkey.Key = 0x32

// parseCombo is hotkey.ParseCombo, a seam so a test can count the calls.
var parseCombo = hotkey.ParseCombo

// ParseHotkey reads a combination like hotkey.ParseCombo, and also accepts
// the grave key ("`", "grave", "backtick") after a "+".
func ParseHotkey(s string) (hotkey.Combo, error) {
	if c, err := parseCombo(s); err == nil {
		return c, nil
	}
	i := strings.LastIndex(s, "+")
	if i < 0 {
		return parseCombo(s)
	}
	switch strings.ToLower(strings.TrimSpace(s[i+1:])) {
	case "`", "grave", "backtick":
		m, err := hotkey.ParseModifier(s[:i])
		if err != nil {
			return hotkey.Combo{}, err
		}
		return hotkey.Combo{Key: keyGrave, Mods: m}, nil
	}
	return parseCombo(s)
}

// Validate refuses a configuration the app cannot honour, naming the field.
func (c Config) Validate() error {
	if _, err := ParseHotkey(c.Hotkey); err != nil {
		return fmt.Errorf("hotkey %q: %w", c.Hotkey, err)
	}
	if !(c.Width > 0 && c.Width <= 1) {
		return fmt.Errorf("width %v: want a fraction in (0,1]", c.Width)
	}
	if !(c.Height > 0 && c.Height <= 1) {
		return fmt.Errorf("height %v: want a fraction in (0,1]", c.Height)
	}
	if !(c.FontSize >= 6 && c.FontSize <= 72) {
		return fmt.Errorf("font size %v: want 6..72 points", c.FontSize)
	}
	if strings.ContainsAny(c.Shell, "\x00\n") {
		return errors.New("shell: control character in the path")
	}
	return nil
}

// Layout is the panel geometry rule of this configuration.
func (c Config) Layout() Layout { return Layout{WidthFrac: c.Width, HeightFrac: c.Height} }

// Argv is the command to run: the login shell with -l. getenv is os.Getenv in
// production.
func (c Config) Argv(getenv func(string) string) []string {
	sh := c.Shell
	if sh == "" {
		sh = getenv("SHELL")
	}
	if sh == "" {
		sh = "/bin/zsh"
	}
	return []string{sh, "-l"}
}

// Env is the shell's environment: the parent's, with TERM set to the
// terminal the model emulates.
func Env(environ []string) []string {
	out := make([]string, 0, len(environ)+2)
	for _, e := range environ {
		if strings.HasPrefix(e, "TERM=") || strings.HasPrefix(e, "COLORTERM=") {
			continue
		}
		out = append(out, e)
	}
	return append(out, "TERM=xterm-256color", "COLORTERM=truecolor")
}

// HostEnv is Env of this process.
func HostEnv() []string { return Env(os.Environ()) }
