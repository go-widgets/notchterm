package main

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/go-widgets/notchterm"
)

func exec(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	c := RootCmd()
	c.SetArgs(args)
	c.SetOut(&out)
	c.SetErr(&out)
	err := c.Execute()
	return out.String(), err
}

func TestVersion(t *testing.T) {
	out, err := exec(t, "version")
	if err != nil || strings.TrimSpace(out) != version {
		t.Fatalf("got %q, %v", out, err)
	}
}

func TestFlagsReachRun(t *testing.T) {
	var got notchterm.Config
	old := run
	run = func(c notchterm.Config, _ io.Writer) error { got = c; return nil }
	defer func() { run = old }()
	_, err := exec(t, "--hotkey", "option+space", "--width", "0.5", "--height", "0.3",
		"--shell", "/bin/zsh", "--font", "Menlo", "--font-size", "15", "--no-ear", "--no-motion")
	if err != nil {
		t.Fatal(err)
	}
	if got.Hotkey != "option+space" || got.Width != 0.5 || got.Height != 0.3 ||
		got.Shell != "/bin/zsh" || got.FontName != "Menlo" || got.FontSize != 15 ||
		got.Ear || !got.NoMotion {
		t.Fatalf("config %+v", got)
	}
}

func TestDefaultsKeepEar(t *testing.T) {
	var got notchterm.Config
	old := run
	run = func(c notchterm.Config, _ io.Writer) error { got = c; return nil }
	defer func() { run = old }()
	if _, err := exec(t); err != nil {
		t.Fatal(err)
	}
	if !got.Ear {
		t.Fatal("ear off by default")
	}
}

func TestInvalidConfigRefusedBeforeRun(t *testing.T) {
	called := false
	old := run
	run = func(notchterm.Config, io.Writer) error { called = true; return nil }
	defer func() { run = old }()
	if _, err := exec(t, "--width", "7"); err == nil || called {
		t.Fatalf("err %v, run called %v", err, called)
	}
}

func TestStrayArgumentRefused(t *testing.T) {
	if _, err := exec(t, "nonsense"); err == nil {
		t.Fatal("accepted a stray argument")
	}
}
