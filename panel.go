package notchterm

import "time"

// Geometry is a rectangle in screen points, origin top-left.
type Geometry struct{ X, Y, W, H float64 }

// Layout says where the panel sits when fully shown. The panel is centred
// under the notch (or at the top centre of a screen without one), WidthFrac
// and HeightFrac of the screen.
type Layout struct {
	WidthFrac, HeightFrac float64
}

// DefaultLayout is 60 % x 40 %.
var DefaultLayout = Layout{WidthFrac: 0.6, HeightFrac: 0.4}

// Shown returns the resting geometry on a screen of sw x sh points whose
// safe-area top inset (the notch height, 0 without notch) is notchH.
func (l Layout) Shown(sw, sh, notchH float64) Geometry {
	if l.WidthFrac <= 0 || l.WidthFrac > 1 {
		l.WidthFrac = DefaultLayout.WidthFrac
	}
	if l.HeightFrac <= 0 || l.HeightFrac > 1 {
		l.HeightFrac = DefaultLayout.HeightFrac
	}
	w, h := sw*l.WidthFrac, sh*l.HeightFrac
	return Geometry{X: (sw - w) / 2, Y: notchH, W: w, H: h}
}

// Panel is the visibility state machine: Toggle slides the panel down or up
// over Duration; with ReduceMotion it jumps. Progress is 0 (hidden, fully
// above the screen) to 1 (shown). It owns no clock: callers pass time.
type Panel struct {
	Duration     time.Duration
	ReduceMotion bool

	target   float64
	from     float64
	start    time.Time
	progress float64
}

// NewPanel returns a hidden panel with a 180 ms slide.
func NewPanel() *Panel { return &Panel{Duration: 180 * time.Millisecond} }

// Visible reports whether the panel is shown or sliding (wants the window).
func (p *Panel) Visible() bool { return p.target == 1 || p.progress > 0 }

// Wanted reports whether the last gesture asked for the panel to be shown.
func (p *Panel) Wanted() bool { return p.target == 1 }

// Toggle is the one gesture of hotkey, ear click and Esc-twice: it reverses
// the direction, continuing from the current position if mid-slide.
func (p *Panel) Toggle(now time.Time) {
	p.from = p.progress
	p.start = now
	if p.target == 1 {
		p.target = 0
	} else {
		p.target = 1
	}
	if p.ReduceMotion || p.Duration <= 0 {
		p.progress = p.target
	}
}

// Tick advances the slide to now and reports whether it is still moving.
func (p *Panel) Tick(now time.Time) (moving bool) {
	if p.progress == p.target {
		return false
	}
	f := float64(now.Sub(p.start)) / float64(p.Duration)
	if f >= 1 {
		p.progress = p.target
		return false
	}
	if f < 0 {
		f = 0
	}
	f = 1 - (1-f)*(1-f)*(1-f) // ease-out cubic
	p.progress = p.from + (p.target-p.from)*f
	return true
}

// Progress is the current slide position in [0,1].
func (p *Panel) Progress() float64 { return p.progress }

// At returns the geometry for the current progress: the shown geometry
// shifted up by (1-progress) of its height plus the notch inset, so a hidden
// panel is entirely off-screen.
func (p *Panel) At(shown Geometry) Geometry {
	g := shown
	g.Y = shown.Y - (1-p.progress)*(shown.H+shown.Y)
	return g
}
