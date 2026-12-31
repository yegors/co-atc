package core

import (
	"context"
	"io"
	"log/slog"
	"testing"
)

// A decoder that fails is started again and does not end the program.
func TestFailedDecoderStartsAgain(t *testing.T) {
	a := &App{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	runs := 0
	again(context.Background(), func() bool {
		runs++
		return a.contain(112150000, func() {
			if runs == 1 {
				_ = make([]int, 3)[runs-2]
			}
		})
	})
	if runs != 2 {
		t.Fatalf("ran %d times", runs)
	}
}
