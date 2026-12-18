package notchterm

import (
	"time"
	"unicode/utf8"

	"github.com/go-widgets/vt"
)

// NSEvent modifierFlags bits (AppKit's NSEventModifierFlag*).
const (
	flagShift   = 1 << 17
	flagControl = 1 << 18
	flagOption  = 1 << 19
	flagCommand = 1 << 20
)

// macKeys maps kVK_* virtual key codes to the model's non-text keys.
var macKeys = map[uint16]vt.Key{
	126: vt.KeyUp, 125: vt.KeyDown, 124: vt.KeyRight, 123: vt.KeyLeft,
	115: vt.KeyHome, 119: vt.KeyEnd, 116: vt.KeyPageUp, 121: vt.KeyPageDown,
	114: vt.KeyInsert, 117: vt.KeyDelete,
	36: vt.KeyEnter, 76: vt.KeyEnter, 48: vt.KeyTab, 51: vt.KeyBackspace, 53: vt.KeyEscape,
	122: vt.KeyF1, 120: vt.KeyF2, 99: vt.KeyF3, 118: vt.KeyF4, 96: vt.KeyF5, 97: vt.KeyF6,
	98: vt.KeyF7, 100: vt.KeyF8, 101: vt.KeyF9, 109: vt.KeyF10, 103: vt.KeyF11, 111: vt.KeyF12,
}

// Kind says what a key press asks for.
type Kind uint8

const (
	None     Kind = iota // nothing: swallow it
	SendKey              // a non-text key: Key and Mod
	SendText             // a character: Rune and Mod
	Copy                 // Command-C
	Paste                // Command-V
	Hide                 // Command-W or Command-. : hide the panel
)

// Action is the meaning of one key-down.
type Action struct {
	Kind Kind
	Key  vt.Key
	Rune rune
	Mod  vt.Mod
}

// ModFromFlags converts NSEvent modifier flags (Command excluded: it is never
// sent to a shell).
func ModFromFlags(flags uint64) vt.Mod {
	var m vt.Mod
	if flags&flagShift != 0 {
		m |= vt.ModShift
	}
	if flags&flagOption != 0 {
		m |= vt.ModAlt
	}
	if flags&flagControl != 0 {
		m |= vt.ModCtrl
	}
	return m
}

// Composed picks the text and modifiers of a key-down. Option composes
// characters (AZERTY's | [ ] { } ~ \, dead keys), as Ghostty's default
// macos-option-as-alt=false does: unless Control or Command is held (or the
// key is a special key) the event's composed characters replace the base ones
// and Alt is not reported. This also carries dead keys: the ^ key yields ""
// (ignored), then e yields "ê". Without Option the two are the same text.
func Composed(keyCode uint16, flags uint64, ignoring, composed string) (string, uint64) {
	if _, special := macKeys[keyCode]; special || flags&(flagControl|flagCommand) != 0 {
		return ignoring, flags
	}
	return composed, flags &^ flagOption
}

// Translate decides what a key-down means. chars is the event's
// charactersIgnoringModifiers (so Option and Control do not compose), keyCode
// the virtual key code, flags the modifier flags.
func Translate(keyCode uint16, chars string, flags uint64) Action {
	m := ModFromFlags(flags)
	if flags&flagCommand != 0 {
		r, _ := utf8.DecodeRuneInString(chars)
		switch r {
		case 'c', 'C':
			return Action{Kind: Copy}
		case 'v', 'V':
			return Action{Kind: Paste}
		case 'w', 'W', '.':
			return Action{Kind: Hide}
		}
		return Action{} // other Command shortcuts are the system's, not the shell's
	}
	if k, ok := macKeys[keyCode]; ok {
		return Action{Kind: SendKey, Key: k, Mod: m}
	}
	r, n := utf8.DecodeRuneInString(chars)
	if n == 0 || r == utf8.RuneError || (r >= 0xF700 && r <= 0xF8FF) { // AppKit's private-use function keys
		return Action{}
	}
	return Action{Kind: SendText, Rune: r, Mod: m}
}

// EscTwice detects two Escape presses within Window: the panel's "put it
// away" gesture. It owns no clock.
type EscTwice struct {
	Window time.Duration
	last   time.Time
}

// Press records an Escape at now and reports whether it completes a pair.
func (e *EscTwice) Press(now time.Time) bool {
	w := e.Window
	if w <= 0 {
		w = 400 * time.Millisecond
	}
	if !e.last.IsZero() && now.Sub(e.last) <= w {
		e.last = time.Time{}
		return true
	}
	e.last = now
	return false
}
