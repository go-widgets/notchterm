//go:build !darwin

package notchterm

import (
	"errors"
	"io"
)

// ErrUnsupported is returned by Run off macOS: the notch and its panel exist
// nowhere else.
var ErrUnsupported = errors.New("notchterm: macOS only")

// Run reports ErrUnsupported on this platform.
func Run(cfg Config, log io.Writer) error { return ErrUnsupported }
