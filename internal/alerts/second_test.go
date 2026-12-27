package alerts

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"sifruno/internal/dnssecond"
)

type fakeSecond struct {
	status dnssecond.Reading
	err    error
}

func (f *fakeSecond) Status(context.Context) (dnssecond.Reading, error) { return f.status, f.err }

func TestASecondNameServerIsReportedOnlyWhenItStaysWrong(t *testing.T) {
	f := &fakeSecond{status: dnssecond.Reading{Address: "198.51.100.20", State: dnssecond.NoAnswer}}
	c := &SecondNameServerCheck{Server: f}
	run := func() ([]Finding, error) { return c.Run(context.Background(), time.Now()) }
	if found, err := run(); !errors.Is(err, ErrUnavailable) || found != nil {
		t.Fatal("reported at the first sight", found, err)
	}
	found, err := run()
	if err != nil || len(found) != 1 || found[0].Kind != KindSecondNameServer || !strings.Contains(found[0].Detail, "198.51.100.20") {
		t.Fatal(found, err)
	}
	f.status.State = dnssecond.InStep
	if found, err = run(); err != nil || len(found) != 0 {
		t.Fatal(found, err)
	}
	f.status = dnssecond.Reading{State: dnssecond.Behind, Behind: []string{"a.test", "b.test", "c.test", "d.test", "e.test", "f.test"}}
	run()
	if found, _ = run(); len(found) != 1 || !strings.Contains(found[0].Title, "6 websites") || !strings.Contains(found[0].Detail, "a.test") || !strings.Contains(found[0].Detail, "and 1 more") {
		t.Fatal(found)
	}
}

// Two checks that each catch another zone on its way say nothing; a zone
// that both find is named alone.
func TestOnlyZonesThatStayBehindAreReported(t *testing.T) {
	f := &fakeSecond{}
	c := &SecondNameServerCheck{Server: f}
	run := func(behind ...string) ([]Finding, error) {
		f.status = dnssecond.Reading{Address: "198.51.100.20", State: dnssecond.Behind, Behind: behind, Listed: true}
		return c.Run(context.Background(), time.Now())
	}
	run("a.test")
	if found, err := run("b.test"); !errors.Is(err, ErrUnavailable) || found != nil {
		t.Fatal(found, err)
	}
	found, err := run("b.test", "c.test")
	if err != nil || len(found) != 1 || !strings.Contains(found[0].Detail, "b.test") || strings.Contains(found[0].Detail, "c.test") {
		t.Fatal(found, err)
	}
}
