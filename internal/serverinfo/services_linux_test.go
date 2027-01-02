//go:build linux

package serverinfo

import (
	"io"
	"strings"
	"testing"
)

// A command's output arrives through io.Copy, which prefers a writer's ReadFrom.
func TestServiceOutputStopsAtItsLimit(t *testing.T) {
	out := &boundedOutput{limit: 10}
	n, err := io.Copy(out, struct{ io.Reader }{strings.NewReader(strings.Repeat("x", 100<<10))})
	if err == nil || n > 10 || out.kept.Len() > 10 {
		t.Fatalf("kept %d of %d bytes, %v", out.kept.Len(), n, err)
	}
}
