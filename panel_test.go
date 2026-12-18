package notchterm

import (
	"testing"
	"time"
)

func TestShownCentredUnderNotch(t *testing.T) {
	g := DefaultLayout.Shown(1000, 800, 32)
	if g.W != 600 || g.H != 320 || g.X != 200 || g.Y != 32 {
		t.Fatalf("%+v", g)
	}
	// Invalid fractions fall back to the defaults.
	if (Layout{}).Shown(1000, 800, 0) != (Geometry{200, 0, 600, 320}) {
		t.Fatal("defaults")
	}
}

func TestSlide(t *testing.T) {
	p := NewPanel()
	t0 := time.Unix(0, 0)
	if p.Visible() {
		t.Fatal("starts hidden")
	}
	p.Toggle(t0)
	if !p.Visible() || !p.Wanted() {
		t.Fatal("toggle shows")
	}
	if !p.Tick(t0.Add(90 * time.Millisecond)) {
		t.Fatal("mid-slide")
	}
	mid := p.Progress()
	if mid <= 0 || mid >= 1 {
		t.Fatalf("mid %v", mid)
	}
	// Reverse mid-slide: continues from where it is.
	p.Toggle(t0.Add(90 * time.Millisecond))
	p.Tick(t0.Add(100 * time.Millisecond))
	if p.Progress() >= mid {
		t.Fatal("did not reverse")
	}
	p.Tick(t0.Add(time.Second))
	if p.Visible() || p.Progress() != 0 {
		t.Fatal("hidden at the end")
	}
}

func TestReduceMotionJumps(t *testing.T) {
	p := NewPanel()
	p.ReduceMotion = true
	p.Toggle(time.Unix(0, 0))
	if p.Progress() != 1 || p.Tick(time.Unix(0, 0)) {
		t.Fatal("no animation")
	}
	p.Toggle(time.Unix(1, 0))
	if p.Progress() != 0 || p.Visible() {
		t.Fatal("hide jumps")
	}
}

func TestHiddenIsOffScreen(t *testing.T) {
	p := NewPanel()
	g := p.At(Geometry{200, 32, 600, 320})
	if g.Y+g.H > 0 {
		t.Fatalf("hidden panel on screen: %+v", g)
	}
	p.progress = 1
	if p.At(Geometry{200, 32, 600, 320}).Y != 32 {
		t.Fatal("shown rests under the notch")
	}
}
