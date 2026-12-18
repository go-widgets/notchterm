// Command notchterm is a Quake-style drop-down terminal that slides from the
// notch of a Mac display.
package main

import (
	"fmt"
	"os"
	"runtime"

	"github.com/go-hamadryad/hamadryad/cobra"
	"github.com/go-widgets/notchterm"
)

// AppKit and the hot key are delivered on the main OS thread.
func init() { runtime.LockOSThread() }

var (
	osExit  = os.Exit
	version = "dev"
	run     = notchterm.Run
)

// RootCmd builds the command line.
func RootCmd() *cobra.Command {
	cfg := notchterm.DefaultConfig()
	var noEar bool
	root := &cobra.Command{
		Use:           "notchterm",
		Short:         "Drop-down terminal under the notch",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg.Ear = !noEar
			if err := cfg.Validate(); err != nil {
				return err
			}
			return run(cfg, cmd.ErrOrStderr())
		},
	}
	f := root.Flags()
	f.StringVar(&cfg.Hotkey, "hotkey", cfg.Hotkey, "global hot key that toggles the terminal")
	f.Float64Var(&cfg.Width, "width", cfg.Width, "panel width, fraction of the screen (0..1]")
	f.Float64Var(&cfg.Height, "height", cfg.Height, "panel height, fraction of the screen (0..1]")
	f.StringVar(&cfg.Shell, "shell", cfg.Shell, "shell to run (default: $SHELL, as a login shell)")
	f.StringVar(&cfg.FontName, "font", cfg.FontName, "font name (default: system monospaced)")
	f.Float64Var(&cfg.FontSize, "font-size", cfg.FontSize, "font size in points")
	f.BoolVar(&noEar, "no-ear", false, "do not put the terminal icon on the notch")
	f.BoolVar(&cfg.NoMotion, "no-motion", false, "do not animate the panel")
	root.AddCommand(&cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Args:  cobra.NoArgs,
		Run:   func(cmd *cobra.Command, _ []string) { fmt.Fprintln(cmd.OutOrStdout(), version) },
	})
	return root
}

func main() {
	root := RootCmd()
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "notchterm:", err)
		osExit(1)
	}
}
