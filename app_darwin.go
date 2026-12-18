//go:build darwin

package notchterm

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/go-macos/hotkey"
	"github.com/go-macos/notch"
	"github.com/go-macos/objc"
	"github.com/go-widgets/vt"
)

// AppKit constants (NSWindow / NSApplication headers).
const (
	styleBorderless      = 0
	styleNonactivating   = 1 << 7
	backingBuffered      = 2
	behaviorAllSpaces    = 1 << 0
	behaviorFullScreenAx = 1 << 8
	levelPopUpMenu       = 101 // above full-screen apps and the menu bar
	policyAccessory      = 1
	traitItalic          = 1
	traitBold            = 2
	keyEscape            = 53
	textInset            = 6.0
	frameInterval        = 8 * time.Millisecond
)

// ErrUnsupported is never returned on macOS; it keeps the API identical.
var ErrUnsupported = errors.New("notchterm: macOS only")

type styleKey struct {
	fg, bg   RGB
	bold, ul bool
	italic   bool
}

// app is the one terminal: AppKit objects are touched on the main thread only.
type app struct {
	cfg  Config
	log  io.Writer
	th   Theme
	sess *Session

	win, tv objc.ID
	fonts   [4]objc.ID
	cw, ch  float64
	cols    int
	rows    int

	earPanel *notch.Panel
	screen   notch.Screen
	shown    Geometry
	pn       *Panel
	esc      EscTwice
	ticks    bool

	colors map[RGB]objc.ID
	attrs  map[styleKey]objc.ID

	dirty  atomic.Bool
	closed atomic.Bool
}

var theApp *app

func (a *app) logf(format string, args ...any) {
	if a.log != nil {
		fmt.Fprintf(a.log, "notchterm: "+format+"\n", args...)
	}
}

// Run starts the terminal and blocks until the process is asked to stop. It
// must be called from the main goroutine, which must be locked to the main OS
// thread (runtime.LockOSThread in an init function): AppKit and the hot key
// are delivered there.
func Run(cfg Config, log io.Writer) error {
	combo, err := ParseHotkey(cfg.Hotkey)
	if err != nil {
		return err
	}
	a, err := newApp(cfg, log)
	if err != nil {
		return err
	}
	hk, err := register(combo, nil)
	if err != nil {
		a.close() // also stops watch from respawning the shell
		return fmt.Errorf("notchterm: hot key %s: %w", cfg.Hotkey, err)
	}
	defer hk.Close()
	if hk.Substituted() {
		a.logf("hot key %s was taken; using %s", hk.Wanted(), hk.Combo())
	} else {
		a.logf("hot key %s", hk.Combo())
	}
	go func() {
		for range hk.C() {
			objc.DispatchMain(a.toggle)
		}
	}()
	sigc := make(chan os.Signal, 1)
	signal.Notify(sigc, syscall.SIGINT, syscall.SIGTERM)
	go func() { <-sigc; objc.StopApp() }()
	if cfg.Ear {
		go a.ear()
	}
	runApp(policyAccessory)
	a.close()
	return nil
}

// Seams: the tests replace them to reach the refusals AppKit never produces.
var (
	loadFrameworks = func() error { return objc.Load(objc.AppKit, objc.Foundation) }
	appHandle      = objc.App
	register       = hotkey.Register
	runApp         = objc.RunApp
	listScreens    = notch.Screens
	newNotch       = notch.New
)

// newApp validates the configuration and builds the window and the shell,
// without registering anything global.
func newApp(cfg Config, log io.Writer) (*app, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if err := loadFrameworks(); err != nil {
		return nil, err
	}
	if appHandle() == 0 {
		return nil, errors.New("notchterm: no NSApplication")
	}
	a := &app{cfg: cfg, log: log, th: DefaultTheme, pn: NewPanel(),
		colors: map[RGB]objc.ID{}, attrs: map[styleKey]objc.ID{},
		esc: EscTwice{Window: 400 * time.Millisecond}}
	theApp = a
	a.pn.ReduceMotion = cfg.NoMotion || reduceMotion()
	if err := a.build(); err != nil {
		return nil, err
	}
	sess, err := NewSession(cfg.Argv(os.Getenv), HostEnv(), a.cols, a.rows, a.onData)
	if err != nil {
		return nil, err
	}
	a.sess = sess
	go a.watch(sess)
	return a, nil
}

func (a *app) close() {
	a.closed.Store(true)
	a.sess.Close()
	if a.earPanel != nil {
		a.earPanel.Close()
	}
}

// reduceMotion reads the Accessibility "Reduce motion" setting.
func reduceMotion() bool {
	ws := objc.ClassID("NSWorkspace").Send(objc.Sel("sharedWorkspace"))
	return ws != 0 && objc.Send[bool](ws, objc.Sel("accessibilityDisplayShouldReduceMotion"))
}

// ear puts the terminal icon on the notch; a click on it opens a menu with
// the toggle (the notch library has no ear-click event, so the body is the
// way to reach the panel without the keyboard).
func (a *app) ear() {
	p, err := newNotch(notch.Options{
		Left:    notch.Icon{Name: "terminal", Description: "Terminal"},
		Body:    notch.Menu{Items: []notch.MenuItem{{Title: "Toggle terminal", Do: func() { objc.DispatchMain(a.toggle) }}, {Title: "Quit notchterm", Do: objc.StopApp}}},
		Trigger: notch.TriggerClick,
	})
	if err != nil {
		a.logf("no notch ear: %v", err)
		return
	}
	a.earPanel = p
}

// restartBackoff is how long a shell must have lived before it is restarted
// without a pause.
var restartBackoff = 500 * time.Millisecond

// watch restarts the shell when it exits, so the panel is never dead.
func (a *app) watch(s *Session) {
	born := time.Now()
	<-s.Done()
	if time.Since(born) < restartBackoff { // a shell that dies at once must not spin
		time.Sleep(restartBackoff)
	}
	s.Close() // the dead session's pty master and goroutines, off the main thread
	objc.DispatchMain(func() {
		if a.closed.Load() || a.sess != s {
			return
		}
		ns, err := NewSession(a.cfg.Argv(os.Getenv), HostEnv(), a.cols, a.rows, a.onData)
		if err != nil {
			a.logf("restarting the shell: %v", err)
			return
		}
		a.sess = ns
		go a.watch(ns)
		a.redraw()
	})
}

func (a *app) onData() {
	if !a.dirty.Swap(true) {
		objc.DispatchMain(a.redraw)
	}
}

// ---- construction -----------------------------------------------------

func rgbColor(c RGB) objc.ID {
	return objc.ClassID("NSColor").Send(objc.Sel("colorWithSRGBRed:green:blue:alpha:"),
		float64(c.R)/255, float64(c.G)/255, float64(c.B)/255, 1.0)
}

// maxColors bounds the colour cache.
const maxColors = 1024

func (a *app) color(c RGB) objc.ID {
	if id, ok := a.colors[c]; ok {
		return id
	}
	if len(a.colors) >= maxColors { // truecolor output can mint endless colours
		for key, old := range a.colors {
			old.Send(objc.Sel("release"))
			delete(a.colors, key)
		}
	}
	id := rgbColor(c)
	id.Send(objc.Sel("retain"))
	a.colors[c] = id
	return id
}

// fontCandidates lists, in order, how to obtain the font: the named one, then
// the system monospaced font, then the user's fixed-pitch font. A variable so
// that the tests can leave AppKit with nothing to offer.
var fontCandidates = func(name string, size float64) []func() objc.ID {
	nsFont := objc.ClassID("NSFont")
	return []func() objc.ID{
		func() objc.ID {
			return nsFont.Send(objc.Sel("fontWithName:size:"), objc.NSString(name), size)
		},
		func() objc.ID { return nsFont.Send(objc.Sel("monospacedSystemFontOfSize:weight:"), size, 0.0) },
		func() objc.ID { return nsFont.Send(objc.Sel("userFixedPitchFontOfSize:"), size) },
	}
}

// firstFont returns the first non-nil font the makers yield, or an error.
func firstFont(makers []func() objc.ID) (objc.ID, error) {
	for _, mk := range makers {
		if f := mk(); f != 0 {
			return f, nil
		}
	}
	return 0, errors.New("notchterm: no monospaced font")
}

func (a *app) buildFonts() error {
	f, err := firstFont(fontCandidates(a.cfg.FontName, a.cfg.FontSize))
	if err == nil {
		err = a.variants(f)
	}
	return err
}

// variants derives the bold and italic fonts from f and measures the cell.
func (a *app) variants(f objc.ID) error {
	fm := objc.ClassID("NSFontManager").Send(objc.Sel("sharedFontManager"))
	conv := func(base objc.ID, trait int) objc.ID {
		// NSFontManager hands back the font itself when it has no such trait.
		return fm.Send(objc.Sel("convertFont:toHaveTrait:"), base, trait)
	}
	a.fonts[0] = f
	a.fonts[1] = conv(f, traitBold)
	a.fonts[2] = conv(f, traitItalic)
	a.fonts[3] = conv(a.fonts[1], traitItalic)
	for _, x := range a.fonts {
		x.Send(objc.Sel("retain"))
	}
	// Cell metrics: advance of "M" and the layout manager's line height.
	dict := objc.ClassID("NSMutableDictionary").Send(objc.Sel("dictionary"))
	dict.Send(objc.Sel("setObject:forKey:"), f, objc.NSString("NSFont"))
	sz := objc.Send[objc.NSSize](objc.NSString("M"), objc.Sel("sizeWithAttributes:"), dict)
	lm := objc.ClassID("NSLayoutManager").Send(objc.Sel("alloc")).Send(objc.Sel("init"))
	lh := objc.Send[float64](lm, objc.Sel("defaultLineHeightForFont:"), f)
	lm.Send(objc.Sel("release"))
	a.cw, a.ch = sz.Width, math.Ceil(lh)
	return checkMetrics(a.cw, a.ch)
}

// checkMetrics refuses a font whose cell has no area: the grid would be empty.
func checkMetrics(cw, ch float64) error {
	if cw <= 0 || ch <= 0 {
		return errors.New("notchterm: unusable font metrics")
	}
	return nil
}

func nsRect(x, y, w, h float64) objc.NSRect {
	return objc.NSRect{Origin: objc.NSPoint{X: x, Y: y}, Size: objc.NSSize{Width: w, Height: h}}
}

// mainScreen returns the display carrying the menu bar.
func mainScreen() (notch.Screen, error) {
	ss, err := listScreens()
	if err != nil {
		return notch.Screen{}, err
	}
	for _, s := range ss {
		if s.Index == 0 {
			return s, nil
		}
	}
	if len(ss) == 0 {
		return notch.Screen{}, notch.ErrNoScreen
	}
	return ss[0], nil
}

// frameOf converts a top-left geometry to an AppKit bottom-left frame.
func (a *app) frameOf(g Geometry) objc.NSRect {
	f := a.screen.Frame
	return nsRect(f.X+g.X, f.Y+f.Height-g.Y-g.H, g.W, g.H)
}

var registerClass = objc.RegisterClass

var (
	classOnce             = new(sync.Once)
	panelClass, viewClass objc.Class
	classErr              error
)

// nativeClasses registers the two AppKit subclasses once per process (a name
// can be registered only once).
func nativeClasses() (objc.Class, objc.Class, error) {
	classOnce.Do(func() {
		panelClass, classErr = registerClass("NotchtermPanel", objc.GetClass("NSPanel"), []objc.MethodDef{
			{Cmd: objc.Sel("canBecomeKeyWindow"), Fn: func(objc.ID, objc.SEL) bool { return true }},
			{Cmd: objc.Sel("canBecomeMainWindow"), Fn: func(objc.ID, objc.SEL) bool { return false }},
		})
		if classErr != nil {
			return
		}
		viewClass, classErr = registerClass("NotchtermTextView", objc.GetClass("NSTextView"), []objc.MethodDef{
			{Cmd: objc.Sel("keyDown:"), Fn: func(_ objc.ID, _ objc.SEL, ev objc.ID) { theApp.key(ev, false) }},
			{Cmd: objc.Sel("performKeyEquivalent:"), Fn: func(_ objc.ID, _ objc.SEL, ev objc.ID) bool { return theApp.key(ev, true) }},
		})
	})
	return panelClass, viewClass, classErr
}

func (a *app) build() error {
	if err := a.buildFonts(); err != nil {
		return err
	}
	if err := a.layoutFor(); err != nil {
		return err
	}
	panelCls, viewCls, err := nativeClasses()
	if err != nil {
		return err
	}
	g := a.pn.At(a.shown)
	w := objc.ID(panelCls).Send(objc.Sel("alloc")).Send(
		objc.Sel("initWithContentRect:styleMask:backing:defer:"),
		a.frameOf(g), styleBorderless|styleNonactivating, backingBuffered, false)
	w.Send(objc.Sel("setReleasedWhenClosed:"), false)
	w.Send(objc.Sel("setOpaque:"), true)
	w.Send(objc.Sel("setBackgroundColor:"), a.color(a.th.BG))
	w.Send(objc.Sel("setHasShadow:"), true)
	w.Send(objc.Sel("setHidesOnDeactivate:"), false)
	w.Send(objc.Sel("setLevel:"), levelPopUpMenu)
	w.Send(objc.Sel("setCollectionBehavior:"), behaviorAllSpaces|behaviorFullScreenAx)
	w.Send(objc.Sel("setAppearance:"), objc.ClassID("NSAppearance").Send(
		objc.Sel("appearanceNamed:"), objc.NSString("NSAppearanceNameDarkAqua")))

	tv := objc.ID(viewCls).Send(objc.Sel("alloc")).Send(objc.Sel("initWithFrame:"), nsRect(0, 0, a.shown.W, a.shown.H))
	tv.Send(objc.Sel("setEditable:"), false)
	tv.Send(objc.Sel("setSelectable:"), true)
	tv.Send(objc.Sel("setRichText:"), true)
	tv.Send(objc.Sel("setDrawsBackground:"), true)
	tv.Send(objc.Sel("setBackgroundColor:"), a.color(a.th.BG))
	tv.Send(objc.Sel("setTextContainerInset:"), objc.NSSize{Width: textInset, Height: textInset})
	tv.Send(objc.Sel("textContainer")).Send(objc.Sel("setLineFragmentPadding:"), 0.0)
	tv.Send(objc.Sel("setAutomaticSpellingCorrectionEnabled:"), false)
	w.Send(objc.Sel("setContentView:"), tv)
	a.win, a.tv = w, tv
	return nil
}

// layoutFor reads the screen, computes the resting geometry and the grid.
func (a *app) layoutFor() error {
	s, err := mainScreen()
	if err != nil {
		return err
	}
	a.screen = s
	a.shown = a.cfg.Layout().Shown(s.Frame.Width, s.Frame.Height, s.SafeTop)
	cols, rows := GridFor(a.shown.W-2*textInset, a.shown.H-2*textInset, a.cw, a.ch)
	a.cols, a.rows = cols, rows
	return nil
}

// ---- gestures ---------------------------------------------------------

// toggle is the one gesture: hot key, ear menu and Escape twice. Main thread.
func (a *app) toggle() {
	if !a.pn.Wanted() {
		// Re-read the screen: it may have changed since the last time.
		if err := a.layoutFor(); err == nil {
			a.tv.Send(objc.Sel("setFrameSize:"), objc.NSSize{Width: a.shown.W, Height: a.shown.H})
			_ = a.sess.Resize(a.cols, a.rows)
		}
	}
	a.pn.Toggle(time.Now())
	if a.pn.Wanted() {
		a.win.Send(objc.Sel("setFrame:display:"), a.frameOf(a.pn.At(a.shown)), false)
		a.redraw()
		app := objc.App()
		app.Send(objc.Sel("activateIgnoringOtherApps:"), true)
		a.win.Send(objc.Sel("makeKeyAndOrderFront:"), objc.ID(0))
		a.win.Send(objc.Sel("makeFirstResponder:"), a.tv)
	}
	a.step()
}

// step advances the slide one frame and schedules the next while moving.
func (a *app) step() {
	moving := a.pn.Tick(time.Now())
	a.win.Send(objc.Sel("setFrame:display:"), a.frameOf(a.pn.At(a.shown)), true)
	if moving {
		if !a.ticks {
			a.ticks = true
			time.AfterFunc(frameInterval, a.next)
		}
		return
	}
	if !a.pn.Wanted() {
		a.win.Send(objc.Sel("orderOut:"), objc.ID(0))
		app := objc.App()
		if objc.Send[bool](app, objc.Sel("respondsToSelector:"), objc.Sel("deactivate")) {
			app.Send(objc.Sel("deactivate"))
		}
	}
}

func (a *app) next() {
	objc.DispatchMain(func() {
		a.ticks = false
		a.step()
	})
}

// ---- keys -------------------------------------------------------------

// key handles one key-down (or key equivalent); it reports whether it did.
func (a *app) key(ev objc.ID, equiv bool) bool {
	code := objc.Send[uint16](ev, objc.Sel("keyCode"))
	chars, flags := Composed(code, objc.Send[uint64](ev, objc.Sel("modifierFlags")),
		objc.GoString(ev.Send(objc.Sel("charactersIgnoringModifiers"))),
		objc.GoString(ev.Send(objc.Sel("characters"))))
	return a.handle(code, flags, chars, equiv)
}

// pasteboardText is the general pasteboard's plain text ("" when none).
func pasteboardText() string {
	pb := objc.ClassID("NSPasteboard").Send(objc.Sel("generalPasteboard"))
	return objc.GoString(pb.Send(objc.Sel("stringForType:"), objc.NSString("public.utf8-plain-text")))
}

// handle is key without the event: the code, modifier flags and characters.
func (a *app) handle(code uint16, flags uint64, chars string, equiv bool) bool {
	act := Translate(code, chars, flags)
	s := a.sess
	if equiv && flags&flagCommand == 0 {
		return false // plain keys go through keyDown:
	}
	switch act.Kind {
	case Copy:
		a.tv.Send(objc.Sel("copy:"), objc.ID(0))
	case Paste:
		_ = s.Paste([]byte(pasteboardText()))
	case Hide:
		if a.pn.Wanted() {
			a.toggle()
		}
	case SendKey:
		_ = s.SendKey(act.Key, act.Mod)
	case SendText:
		_ = s.SendText(act.Rune, act.Mod)
		_, n := utf8.DecodeRuneInString(chars)
		for _, r := range chars[n:] { // a composed key can yield several runes
			_ = s.SendText(r, 0)
		}
	default:
		return equiv // swallow an unknown Command shortcut, leave nothing to beep
	}
	if code == keyEscape && !equiv {
		if a.esc.Press(time.Now()) && a.pn.Wanted() {
			a.toggle()
		}
	} else if !equiv {
		a.esc = EscTwice{Window: a.esc.Window}
	}
	return true
}

// ---- rendering --------------------------------------------------------

func (a *app) style(s Span) objc.ID {
	k := styleKey{s.FG, s.BG, s.Bold, s.Underline, s.Italic}
	if id, ok := a.attrs[k]; ok {
		return id
	}
	if len(a.attrs) > 1024 { // bound the cache: truecolor output can mint endless styles
		for key, id := range a.attrs {
			id.Send(objc.Sel("release"))
			delete(a.attrs, key)
		}
	}
	fi := 0
	if s.Bold {
		fi |= 1
	}
	if s.Italic {
		fi |= 2
	}
	d := objc.ClassID("NSMutableDictionary").Send(objc.Sel("dictionary"))
	d.Send(objc.Sel("setObject:forKey:"), a.fonts[fi], objc.NSString("NSFont"))
	d.Send(objc.Sel("setObject:forKey:"), a.color(s.FG), objc.NSString("NSColor"))
	if s.BG != a.th.BG {
		d.Send(objc.Sel("setObject:forKey:"), a.color(s.BG), objc.NSString("NSBackgroundColor"))
	}
	if s.Underline {
		d.Send(objc.Sel("setObject:forKey:"), objc.ClassID("NSNumber").Send(objc.Sel("numberWithInt:"), 1), objc.NSString("NSUnderline"))
	}
	d.Send(objc.Sel("retain"))
	a.attrs[k] = d
	return d
}

func (a *app) redraw() {
	a.dirty.Store(false)
	if !a.pn.Visible() {
		return
	}
	var rows [][]Span
	a.sess.View(func(t *vt.Term) {
		rows = make([][]Span, t.Rows())
		for y := range rows {
			rows[y] = RowSpans(t, y, a.th, true)
		}
	})
	objc.AutoreleasePool(func() {
		out := objc.ClassID("NSMutableAttributedString").Send(objc.Sel("alloc")).Send(objc.Sel("init"))
		out.Send(objc.Sel("autorelease"))
		plain := Span{FG: a.th.FG, BG: a.th.BG}
		add := func(text string, st Span) {
			as := objc.ClassID("NSAttributedString").Send(objc.Sel("alloc")).Send(
				objc.Sel("initWithString:attributes:"), objc.NSString(text), a.style(st))
			out.Send(objc.Sel("appendAttributedString:"), as)
			as.Send(objc.Sel("release"))
		}
		for y, row := range rows {
			for _, sp := range row {
				add(sp.Text, sp)
			}
			if y < len(rows)-1 {
				add("\n", plain)
			}
		}
		a.tv.Send(objc.Sel("textStorage")).Send(objc.Sel("setAttributedString:"), out)
	})
}
