package notchterm

import (
	"os"
	"testing"
)

// An empty encoding (a key the model does not report) must not touch the
// master: with the master already closed, a real write fails and an empty one
// must not even be attempted.
func TestWriteAllEmptyDoesNotWrite(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	w.Close()
	s := &Session{master: w}
	if err := s.writeAll(nil); err != nil {
		t.Fatalf("empty write reached the master: %v", err)
	}
	if err := s.writeAll([]byte("x")); err == nil {
		t.Fatal("non-empty write to a closed master must fail")
	}
}
