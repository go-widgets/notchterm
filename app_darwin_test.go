//go:build darwin

package notchterm

import (
	"bytes"
	"errors"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-macos/hotkey"
	"github.com/go-macos/notch"
	"github.com/go-macos/objc"
)

// AppKit lives on the main thread: the tests run on another goroutine while
// the main one runs the application loop, as in the real program.
func init() { runtime.LockOSThread() }

func TestMain(m *testing.M) {
	if err := objc.Load(objc.AppKit, objc.Foundation); err != nil {
		panic(err)
	}
	if objc.App() == 0 {
		panic("no NSApplication")
	}
	// NSApplication.run never returns on its own: the exit comes from the
	// goroutine that ran the tests.
	go func() { os.Exit(m.Run()) }()
	objc.RunApp(policyAccessory)
}

// onMain runs f on the main thread and waits for it.
func onMain(t *testing.T, f func()) {
	t.Helper()
	done := make(chan struct{})
	objc.DispatchMain(func() { defer close(done); f() })
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("main thread did not answer")
	}
}

func get[T any](t *testing.T, f func() T) T {
	t.Helper()
	var v T
	onMain(t, func() { v = f() })
	return v
}

// eventually polls cond on the main thread.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if get(t, cond) {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func testConfig() Config {
	c := DefaultConfig()
	c.Shell = "/bin/sh"
	c.Ear = false
	c.NoMotion = true
	return c
}

func newTestApp(t *testing.T, cfg Config) *app {
	t.Helper()
	var a *app
	var err error
	onMain(t, func() { a, err = newApp(cfg, nil) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { onMain(t, a.close) })
	return a
}

func (a *app) typeText(t *testing.T, s string) {
	t.Helper()
	onMain(t, func() {
		for _, r := range s {
			a.handle(0, 0, string(r), false)
		}
		a.handle(36, 0, "\r", false)
	})
}

func (a *app) screenText() string { return objc.GoString(a.tv.Send(objc.Sel("string"))) }

func visible(a *app) bool { return objc.Send[bool](a.win, objc.Sel("isVisible")) }

func TestToggleShowsTypesAndHides(t *testing.T) {
	a := newTestApp(t, testConfig())
	if get(t, func() bool { return visible(a) }) {
		t.Fatal("visible before the first toggle")
	}
	onMain(t, a.toggle)
	if !get(t, func() bool { return a.pn.Wanted() && visible(a) }) {
		t.Fatal("toggle did not show the window")
	}
	a.typeText(t, "echo notchterm-round-trip")
	eventually(t, "the echo on screen", func() bool {
		return strings.Count(a.screenText(), "notchterm-round-trip") >= 2
	})
	onMain(t, a.toggle)
	if get(t, func() bool { return visible(a) }) {
		t.Fatal("still visible after the second toggle")
	}
}

func TestSlideAnimatesThenSettles(t *testing.T) {
	a := newTestApp(t, testConfig())
	onMain(t, func() {
		a.pn.ReduceMotion = false
		a.toggle()
	})
	eventually(t, "the slide to end", func() bool { return a.pn.Progress() == 1 && !a.ticks })
	onMain(t, a.toggle)
	eventually(t, "the window to hide", func() bool { return !visible(a) && !a.ticks })
}

func TestHiddenPanelIsNotRedrawn(t *testing.T) {
	a := newTestApp(t, testConfig())
	a.typeText(t, "echo unseen-marker")
	time.Sleep(600 * time.Millisecond)
	if s := get(t, a.screenText); s != "" {
		t.Fatalf("a hidden panel was drawn: %q", s)
	}
}

func TestHandleRouting(t *testing.T) {
	a := newTestApp(t, testConfig())
	if get(t, func() bool { return a.handle(0, 0, "a", true) }) {
		t.Fatal("a plain key equivalent must fall through to keyDown:")
	}
	if !get(t, func() bool { return a.handle(0, flagCommand, "q", true) }) {
		t.Fatal("an unknown Command shortcut must be swallowed")
	}
	if get(t, func() bool { return a.handle(0, flagCommand, "q", false) }) {
		t.Fatal("an unknown Command shortcut in keyDown: is not handled")
	}
	onMain(t, a.toggle)
	onMain(t, func() { a.handle(13, flagCommand, "w", true) })
	if get(t, func() bool { return a.pn.Wanted() }) {
		t.Fatal("Command-W did not hide")
	}
	onMain(t, func() { a.handle(13, flagCommand, "w", true) }) // hidden: stays hidden
	if get(t, func() bool { return a.pn.Wanted() }) {
		t.Fatal("Command-W on a hidden panel showed it")
	}
	onMain(t, func() { a.handle(8, flagCommand, "c", true) }) // copy: must not crash
}

func TestEscapeTwiceHidesButAKeyBetweenResets(t *testing.T) {
	a := newTestApp(t, testConfig())
	esc := func() { a.handle(keyEscape, 0, "\x1b", false) }
	onMain(t, a.toggle)
	onMain(t, esc)
	if !get(t, func() bool { return a.pn.Wanted() }) {
		t.Fatal("one Escape hid the panel")
	}
	onMain(t, func() { a.handle(0, 0, "a", false) })
	onMain(t, esc)
	if !get(t, func() bool { return a.pn.Wanted() }) {
		t.Fatal("a key between the two Escapes did not reset the count")
	}
	onMain(t, esc)
	if get(t, func() bool { return a.pn.Wanted() }) {
		t.Fatal("Escape twice did not hide")
	}
}

func setPasteboard(s string) {
	pb := objc.ClassID("NSPasteboard").Send(objc.Sel("generalPasteboard"))
	pb.Send(objc.Sel("clearContents"))
	pb.Send(objc.Sel("setString:forType:"), objc.NSString(s), objc.NSString("public.utf8-plain-text"))
}

func TestPasteReachesTheShell(t *testing.T) {
	a := newTestApp(t, testConfig())
	onMain(t, a.toggle)
	onMain(t, func() { setPasteboard("echo pasted-marker") })
	onMain(t, func() { a.handle(9, flagCommand, "v", true) })
	a.typeText(t, "")
	eventually(t, "the pasted text", func() bool {
		return strings.Count(a.screenText(), "pasted-marker") >= 2
	})
}

func TestShellExitRestartsAndStaleWatchIsIgnored(t *testing.T) {
	a := newTestApp(t, testConfig())
	old := get(t, func() *Session { return a.sess })
	a.typeText(t, "exit")
	eventually(t, "a fresh shell", func() bool { return a.sess != old })
	fresh := get(t, func() *Session { return a.sess })
	go a.watch(old) // already finished: must not replace the live shell again
	time.Sleep(400 * time.Millisecond)
	if get(t, func() *Session { return a.sess }) != fresh {
		t.Fatal("a stale watcher replaced the live session")
	}
}

func TestNoRestartAfterTheAppIsClosed(t *testing.T) {
	a := newTestApp(t, testConfig())
	cur := get(t, func() *Session { return a.sess })
	onMain(t, a.close)
	go a.watch(cur) // the shell is gone, but the app is closing: no new shell
	time.Sleep(restartBackoff + 400*time.Millisecond)
	if get(t, func() *Session { return a.sess }) != cur {
		t.Fatal("a closed app started a new shell")
	}
}

func TestShellRestartFailureIsLogged(t *testing.T) {
	var log bytes.Buffer
	var a *app
	var err error
	onMain(t, func() { a, err = newApp(testConfig(), &syncWriter{w: &log}) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { onMain(t, a.close) })
	old := get(t, func() *Session { return a.sess })
	onMain(t, func() { a.cfg.Shell = "/nonexistent/shell" })
	a.typeText(t, "exit")
	eventually(t, "the failure to be logged", func() bool {
		return strings.Contains(a.logString(&log), "restarting the shell")
	})
	if get(t, func() *Session { return a.sess }) != old {
		t.Fatal("the session changed although the restart failed")
	}
}

type syncWriter struct {
	mu sync.Mutex
	w  *bytes.Buffer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

func (a *app) logString(b *bytes.Buffer) string {
	w := a.log.(*syncWriter)
	w.mu.Lock()
	defer w.mu.Unlock()
	return b.String()
}

func TestClosedAppDoesNotRestartTheShell(t *testing.T) {
	a := newTestApp(t, testConfig())
	old := get(t, func() *Session { return a.sess })
	onMain(t, a.close)
	time.Sleep(500 * time.Millisecond)
	if get(t, func() *Session { return a.sess }) != old {
		t.Fatal("a closed app restarted its shell")
	}
}

func TestNewAppRefusals(t *testing.T) {
	var err error
	onMain(t, func() { _, err = newApp(Config{}, nil) })
	if err == nil {
		t.Fatal("an empty configuration was accepted")
	}
	t.Run("frameworks", func(t *testing.T) {
		old := loadFrameworks
		defer func() { loadFrameworks = old }()
		loadFrameworks = func() error { return errors.New("no frameworks") }
		onMain(t, func() { _, err = newApp(testConfig(), nil) })
		if err == nil {
			t.Fatal("accepted")
		}
	})
	t.Run("no application", func(t *testing.T) {
		old := appHandle
		defer func() { appHandle = old }()
		appHandle = func() objc.ID { return 0 }
		onMain(t, func() { _, err = newApp(testConfig(), nil) })
		if err == nil {
			t.Fatal("accepted")
		}
	})
	t.Run("no font", func(t *testing.T) {
		old := fontCandidates
		defer func() { fontCandidates = old }()
		fontCandidates = func(string, float64) []func() objc.ID { return []func() objc.ID{func() objc.ID { return 0 }} }
		onMain(t, func() { _, err = newApp(testConfig(), nil) })
		if err == nil {
			t.Fatal("accepted")
		}
	})
	t.Run("no screen", func(t *testing.T) {
		old := listScreens
		defer func() { listScreens = old }()
		listScreens = func() ([]notch.Screen, error) { return nil, nil }
		onMain(t, func() { _, err = newApp(testConfig(), nil) })
		if !errors.Is(err, notch.ErrNoScreen) {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("no shell", func(t *testing.T) {
		c := testConfig()
		c.Shell = "/nonexistent/shell"
		onMain(t, func() { _, err = newApp(c, nil) })
		if err == nil {
			t.Fatal("accepted")
		}
	})
}

func TestClassRegistrationFailures(t *testing.T) {
	oldOnce, oldReg := classOnce, registerClass
	oldP, oldV, oldE := panelClass, viewClass, classErr
	defer func() { classOnce, registerClass, panelClass, viewClass, classErr = oldOnce, oldReg, oldP, oldV, oldE }()
	for _, failing := range []string{"NotchtermPanel", "NotchtermTextView"} {
		classOnce = new(sync.Once)
		registerClass = func(name string, _ objc.Class, _ []objc.MethodDef) (objc.Class, error) {
			if name == failing {
				return 0, errors.New("refused " + name)
			}
			return 1, nil
		}
		if _, _, err := nativeClasses(); err == nil || !strings.Contains(err.Error(), failing) {
			t.Fatalf("%s: got %v", failing, err)
		}
	}
}

func TestMainScreenChoice(t *testing.T) {
	old := listScreens
	defer func() { listScreens = old }()
	listScreens = func() ([]notch.Screen, error) { return nil, errors.New("boom") }
	if _, err := mainScreen(); err == nil {
		t.Fatal("an error from the list was lost")
	}
	listScreens = func() ([]notch.Screen, error) {
		return []notch.Screen{{Index: 2}, {Index: 0, SafeTop: 7}, {Index: 1}}, nil
	}
	if s, err := mainScreen(); err != nil || s.SafeTop != 7 {
		t.Fatalf("got %+v, %v", s, err)
	}
	listScreens = func() ([]notch.Screen, error) { return []notch.Screen{{Index: 3, SafeTop: 9}, {Index: 4}}, nil }
	if s, err := mainScreen(); err != nil || s.SafeTop != 9 {
		t.Fatalf("no menu-bar screen: got %+v, %v", s, err)
	}
}

func TestMainScreenWithNoScreenIsErrNoScreen(t *testing.T) {
	old := listScreens
	defer func() { listScreens = old }()
	listScreens = func() ([]notch.Screen, error) { return nil, nil }
	if _, err := mainScreen(); !errors.Is(err, notch.ErrNoScreen) {
		t.Fatalf("got %v", err)
	}
}

func TestToggleSurvivesAScreenReadFailure(t *testing.T) {
	a := newTestApp(t, testConfig())
	old := listScreens
	defer func() { listScreens = old }()
	listScreens = func() ([]notch.Screen, error) { return nil, errors.New("boom") }
	onMain(t, a.toggle)
	if !get(t, func() bool { return a.pn.Wanted() && visible(a) }) {
		t.Fatal("a failing screen read stopped the toggle")
	}
}

func TestToggleResizesTheShellToTheScreen(t *testing.T) {
	a := newTestApp(t, testConfig())
	onMain(t, func() { a.cols, a.rows = 5, 5 })
	onMain(t, a.toggle)
	if c, r := get(t, func() int { return a.cols }), get(t, func() int { return a.rows }); c <= 5 || r <= 5 {
		t.Fatalf("grid not recomputed: %dx%d", c, r)
	}
}

func TestCachesAndAttributes(t *testing.T) {
	a := newTestApp(t, testConfig())
	onMain(t, func() {
		c := RGB{1, 2, 3}
		if a.color(c) != a.color(c) {
			t.Error("colour not cached")
		}
		plain := Span{FG: a.th.FG, BG: a.th.BG}
		if a.style(plain) != a.style(plain) {
			t.Error("style not cached")
		}
		has := func(d objc.ID, key string) bool {
			return d.Send(objc.Sel("objectForKey:"), objc.NSString(key)) != 0
		}
		if d := a.style(plain); has(d, "NSUnderline") || has(d, "NSBackgroundColor") || !has(d, "NSFont") || !has(d, "NSColor") {
			t.Error("plain attributes wrong")
		}
		if d := a.style(Span{FG: a.th.FG, BG: a.th.BG, Underline: true}); !has(d, "NSUnderline") {
			t.Error("underline lost")
		}
		if d := a.style(Span{FG: a.th.FG, BG: RGB{9, 9, 9}}); !has(d, "NSBackgroundColor") {
			t.Error("background lost")
		}
		font := func(s Span) objc.ID {
			return a.style(s).Send(objc.Sel("objectForKey:"), objc.NSString("NSFont"))
		}
		if font(Span{FG: a.th.FG, BG: a.th.BG, Bold: true}) != a.fonts[1] ||
			font(Span{FG: a.th.FG, BG: a.th.BG, Italic: true}) != a.fonts[2] ||
			font(Span{FG: a.th.FG, BG: a.th.BG, Bold: true, Italic: true}) != a.fonts[3] ||
			font(plain) != a.fonts[0] {
			t.Error("wrong font variant")
		}
		for i := 0; i < 1100; i++ {
			a.style(Span{FG: RGB{uint8(i), uint8(i >> 8), 1}, BG: a.th.BG})
		}
		if len(a.attrs) > 1030 {
			t.Errorf("style cache grew to %d", len(a.attrs))
		}
	})
}

func TestUnusableMetricsRefused(t *testing.T) {
	for _, c := range [][2]float64{{0, 9}, {9, 0}, {-1, 9}, {9, -1}} {
		if checkMetrics(c[0], c[1]) == nil {
			t.Errorf("%v accepted", c)
		}
	}
	if err := checkMetrics(7, 15); err != nil {
		t.Fatal(err)
	}
}

func TestFirstFontOrder(t *testing.T) {
	var calls []int
	mk := func(i int, id objc.ID) func() objc.ID { return func() objc.ID { calls = append(calls, i); return id } }
	if f, err := firstFont([]func() objc.ID{mk(0, 0), mk(1, 7), mk(2, 9)}); f != 7 || err != nil || len(calls) != 2 {
		t.Fatalf("got %d, %v after %v", f, err, calls)
	}
	if f, err := firstFont(nil); f != 0 || err == nil {
		t.Fatal("empty list gave a font")
	}
	if f, err := firstFont([]func() objc.ID{mk(3, 0)}); f != 0 || err == nil {
		t.Fatal("a nil font was accepted")
	}
}

func TestEmptyFontNameYieldsNoFont(t *testing.T) {
	if f := get(t, func() objc.ID { return fontCandidates("", 12)[0]() }); f != 0 {
		t.Fatalf("an empty name produced font %d", f)
	}
	if f := get(t, func() objc.ID { return fontCandidates("Menlo", 12)[0]() }); f == 0 {
		t.Fatal("Menlo not found")
	}
}

// keyEvent builds a real key-down NSEvent.
func keyEvent(code uint16, flags uint64, chars, ignoring string) objc.ID {
	return objc.ClassID("NSEvent").Send(
		objc.Sel("keyEventWithType:location:modifierFlags:timestamp:windowNumber:context:characters:charactersIgnoringModifiers:isARepeat:keyCode:"),
		uint64(10), objc.NSPoint{}, flags, float64(0), int64(0), objc.ID(0),
		objc.NSString(chars), objc.NSString(ignoring), false, code)
}

func TestOptionComposedCharacterReachesTheShell(t *testing.T) {
	a := newTestApp(t, testConfig())
	// AZERTY: Option+L types "|"; charactersIgnoringModifiers is "l".
	ev := keyEvent(37, flagOption, "|", "l")
	if ev == 0 {
		t.Fatal("no NSEvent was built")
	}
	if got := get(t, func() string { return objc.GoString(ev.Send(objc.Sel("characters"))) }); got != "|" {
		t.Fatalf("the event holds %q", got)
	}
	onMain(t, a.toggle) // a hidden panel is not redrawn
	onMain(t, func() { a.key(ev, false) })
	eventually(t, "the composed character to be echoed", func() bool {
		return strings.Contains(a.screenText(), "|")
	})
}

func TestDeadKeyCompositionAndSeveralRunesReachTheShell(t *testing.T) {
	a := newTestApp(t, testConfig())
	onMain(t, a.toggle)
	// AZERTY ^ then e: the second event holds "êx" (two runes) and no modifier.
	onMain(t, func() { a.key(keyEvent(14, 0, "êx", "e"), false) })
	eventually(t, "both runes to be echoed", func() bool {
		return strings.Contains(a.screenText(), "êx")
	})
}

func TestRestartClosesTheDeadSession(t *testing.T) {
	a := newTestApp(t, testConfig())
	old := get(t, func() *Session { return a.sess })
	a.typeText(t, "exit")
	eventually(t, "the shell to be replaced", func() bool {
		return a.sess != old
	})
	if err := old.Close(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("the dead session was left open: %v", err)
	}
}

func TestShellThatDiesAtOnceIsRestartedWithABackoff(t *testing.T) {
	old := restartBackoff
	defer func() { restartBackoff = old }()
	restartBackoff = 400 * time.Millisecond
	a := newTestApp(t, testConfig())
	first := get(t, func() *Session { return a.sess })
	start := time.Now()
	a.typeText(t, "exit")
	eventually(t, "the shell to be replaced", func() bool {
		return a.sess != first
	})
	if d := time.Since(start); d < 300*time.Millisecond {
		t.Fatalf("restarted after %v, the backoff was skipped", d)
	}
}

func TestColorCacheIsBounded(t *testing.T) {
	a := newTestApp(t, testConfig())
	n := get(t, func() int {
		for i := 0; i < 3*maxColors; i++ {
			a.color(RGB{uint8(i), uint8(i >> 8), 1})
		}
		return len(a.colors)
	})
	if n > maxColors {
		t.Fatalf("the colour cache holds %d entries", n)
	}
}

func TestColorCacheIsConsulted(t *testing.T) {
	a := newTestApp(t, testConfig())
	c := RGB{7, 8, 9}
	onMain(t, func() { a.colors[c] = 0x1234 })
	if got := get(t, func() objc.ID { return a.color(c) }); got != 0x1234 {
		t.Fatalf("the cache was bypassed: %#x", got)
	}
}

func TestMainScreenReturnsTheListError(t *testing.T) {
	old := listScreens
	defer func() { listScreens = old }()
	boom := errors.New("boom")
	listScreens = func() ([]notch.Screen, error) { return []notch.Screen{{Index: 0}}, boom }
	if _, err := mainScreen(); !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
}

func TestNewAppReturnsTheClassError(t *testing.T) {
	oldOnce, oldReg := classOnce, registerClass
	oldP, oldV, oldE := panelClass, viewClass, classErr
	defer func() { classOnce, registerClass, panelClass, viewClass, classErr = oldOnce, oldReg, oldP, oldV, oldE }()
	classOnce = new(sync.Once)
	registerClass = func(string, objc.Class, []objc.MethodDef) (objc.Class, error) {
		return 0, errors.New("class refused")
	}
	var err error
	onMain(t, func() { _, err = newApp(testConfig(), nil) })
	if err == nil || !strings.Contains(err.Error(), "class refused") {
		t.Fatalf("got %v", err)
	}
}

func TestRunStopsBeforeTheHotKeyOnARefusal(t *testing.T) {
	oldRun, oldReg := runApp, register
	defer func() { runApp, register = oldRun, oldReg }()
	registered := false
	register = func(hotkey.Combo, *hotkey.Options) (*hotkey.Hotkey, error) {
		registered = true
		return nil, errors.New("not reached")
	}
	runApp = func(int) {}
	bad := testConfig()
	bad.Hotkey = "nonsense+"
	var err error
	onMain(t, func() { err = Run(bad, nil) })
	_, want := ParseHotkey(bad.Hotkey)
	if want == nil || err == nil || err.Error() != want.Error() || registered {
		t.Fatalf("a bad hot key went on: %v (want %v), registered %v", err, want, registered)
	}
	noShell := testConfig()
	noShell.Shell = "/nonexistent/shell"
	onMain(t, func() { err = Run(noShell, nil) })
	if err == nil || registered || strings.Contains(err.Error(), "not reached") {
		t.Fatalf("an unusable app went on: %v, registered %v", err, registered)
	}
}

func TestBogusFontNameFallsBack(t *testing.T) {
	c := testConfig()
	c.FontName = "NoSuchFontForNotchterm"
	a := newTestApp(t, c)
	if a.cw <= 0 || a.ch <= 0 {
		t.Fatal("no metrics")
	}
}

func TestEarMenuTogglesAndFailureIsLogged(t *testing.T) {
	old := newNotch
	defer func() { newNotch = old }()
	var log bytes.Buffer
	var a *app
	var err error
	onMain(t, func() { a, err = newApp(testConfig(), &syncWriter{w: &log}) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { onMain(t, a.close) })

	newNotch = func(notch.Options) (*notch.Panel, error) { return nil, errors.New("no notch here") }
	a.ear()
	if !strings.Contains(a.logString(&log), "no notch ear") || a.earPanel != nil {
		t.Fatalf("log %q, panel %v", log.String(), a.earPanel)
	}

	var opts notch.Options
	newNotch = func(o notch.Options) (*notch.Panel, error) {
		opts = o
		o.Virtual = true
		return notch.New(o)
	}
	a.ear()
	if a.earPanel == nil || opts.Trigger != notch.TriggerClick {
		t.Fatalf("panel %v trigger %v", a.earPanel, opts.Trigger)
	}
	menu, ok := opts.Body.(notch.Menu)
	if !ok || len(menu.Items) != 2 || menu.Items[0].Title != "Toggle terminal" {
		t.Fatalf("body %#v", opts.Body)
	}
	menu.Items[0].Do()
	eventually(t, "the menu to open the terminal", func() bool { return a.pn.Wanted() })
}

func TestRunWiring(t *testing.T) {
	oldRun, oldReg := runApp, register
	defer func() { runApp, register = oldRun, oldReg }()
	ran := false
	runApp = func(int) { ran = true }

	if err := Run(Config{}, nil); err == nil {
		t.Fatal("an empty configuration ran")
	}
	c := testConfig()
	c.Hotkey = "nonsense+"
	if err := Run(c, nil); err == nil {
		t.Fatal("a bad hot key ran")
	}
	if ran {
		t.Fatal("the loop started on a refused run")
	}

	register = func(hotkey.Combo, *hotkey.Options) (*hotkey.Hotkey, error) { return nil, errors.New("taken") }
	c = testConfig()
	var rerr error
	onMain(t, func() { rerr = Run(c, nil) })
	if rerr == nil || !strings.Contains(rerr.Error(), "taken") || ran {
		t.Fatalf("got %v, ran %v", rerr, ran)
	}

	register = oldReg
	var log bytes.Buffer
	c.Hotkey = "ctrl+option+command+shift+space"
	var err error
	onMainRun(t, func() { err = Run(c, &log) })
	if err != nil || !ran || !strings.Contains(log.String(), "hot key") {
		t.Fatalf("got %v, ran %v, log %q", err, ran, log.String())
	}
}

func TestRunReportsASubstitutedHotkey(t *testing.T) {
	oldRun := runApp
	defer func() { runApp = oldRun }()
	runApp = func(int) {}
	combo, err := ParseHotkey("ctrl+option+command+return")
	if err != nil {
		t.Fatal(err)
	}
	var first *hotkey.Hotkey
	onMain(t, func() { first, err = hotkey.Register(combo, nil) })
	if err != nil {
		t.Skipf("cannot hold the hot key: %v", err)
	}
	defer onMain(t, func() { first.Close() })
	c := testConfig()
	c.Hotkey = "ctrl+option+command+return"
	var log bytes.Buffer
	onMainRun(t, func() { err = Run(c, &log) })
	if err != nil || !strings.Contains(log.String(), "was taken") {
		t.Fatalf("got %v, log %q", err, log.String())
	}
}

// onMainRun runs a call to Run, which needs the main thread, and waits.
func onMainRun(t *testing.T, f func()) { t.Helper(); onMain(t, f) }

func TestLogfWithoutALogger(t *testing.T) {
	a := newTestApp(t, testConfig())
	a.logf("nothing %d", 1) // must not panic
}

func TestReduceMotionReadable(t *testing.T) {
	_ = get(t, reduceMotion)
}
