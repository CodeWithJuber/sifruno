package plans

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var starter = Limits{DiskMiB: 2048, Processes: 100, MemoryMiB: 1024, CPUPercent: 100, IOMiBPerSecond: 50, IOPS: 2000}

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "plans"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCreateUpdateDelete(t *testing.T) {
	s := open(t)
	empty, err := s.Read()
	if err != nil || empty.Revision != 0 || empty.Plans == nil || len(empty.Plans) != 0 {
		t.Fatalf("empty = %+v, %v", empty, err)
	}
	p, saved, err := s.Create("Starter", starter, nil, Counts{}, 0)
	if err != nil || saved.Revision != 1 || !isID(p.ID) {
		t.Fatalf("create = %+v %+v %v", p, saved, err)
	}
	if _, _, err := s.Create("Big", starter, nil, Counts{}, 0); !errors.Is(err, ErrStale) {
		t.Fatalf("stale create: %v", err)
	}
	var field *FieldError
	if _, _, err := s.Create("STARTER", starter, nil, Counts{}, 1); !errors.As(err, &field) || field.Field != "name" {
		t.Fatalf("same name in another case: %v", err)
	}
	bigger := starter
	bigger.MemoryMiB = 2048
	q, saved, err := s.Update(p.ID, "Basic", bigger, nil, CountsChange{}, 1)
	if err != nil || q.Name != "Basic" || q.ID != p.ID || saved.Revision != 2 || len(q.Earlier) != 1 || q.Earlier[0] != starter {
		t.Fatalf("update = %+v %v", q, err)
	}
	// A website that still carries the old name is on the plan, and no
	// other plan may take that name.
	if got, ok := Named(saved.Plans, "starter"); !ok || got.ID != p.ID {
		t.Fatal("the former name lost the plan")
	}
	if _, _, err := s.Create("Starter", starter, nil, Counts{}, 2); !errors.As(err, &field) {
		t.Fatalf("former name taken by another: %v", err)
	}
	if _, err := s.Delete("00000000000000000000000000000000", 2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete unknown: %v", err)
	}
	saved, err = s.Delete(p.ID, 2)
	if err != nil || len(saved.Plans) != 0 || saved.Revision != 3 {
		t.Fatalf("delete = %+v %v", saved, err)
	}
	info, err := os.Stat(s.Path())
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("file mode %v %v", info.Mode(), err)
	}
}

func TestRefusals(t *testing.T) {
	for _, name := range []string{"", " x", "x ", "Default", "CUSTOM", "a\nb", "a\u202eb", strings.Repeat("a", 65), strings.Repeat("a", 32)} {
		if ValidateName(name) == nil {
			t.Errorf("name %q was taken", name)
		}
	}
	for _, name := range []string{"Starter", "Größe 2", "خطة"} {
		if err := ValidateName(name); err != nil {
			t.Errorf("name %q: %v", name, err)
		}
	}
	for field, change := range map[string]func(*Limits){
		"disk_mib":          func(l *Limits) { l.DiskMiB = 1023 },
		"processes":         func(l *Limits) { l.Processes = 4097 },
		"memory_mib":        func(l *Limits) { l.MemoryMiB = 255 },
		"cpu_percent":       func(l *Limits) { l.CPUPercent = 9 },
		"io_mib_per_second": func(l *Limits) { l.IOMiBPerSecond = 0 },
		"iops":              func(l *Limits) { l.IOPS = 99 },
	} {
		l := starter
		change(&l)
		var got *FieldError
		if err := ValidateLimits(l); !errors.As(err, &got) || got.Field != field {
			t.Errorf("%s: %v", field, err)
		}
	}
}

func TestToolsOff(t *testing.T) {
	s := open(t)
	p, _, err := s.Create("Starter", starter, []string{ToolCron, ToolFiles, ToolCron}, Counts{}, 0)
	if err != nil || !slices.Equal(p.ToolsOff, []string{ToolFiles, ToolCron}) || !p.Without(ToolCron) || p.Without(ToolEmail) {
		t.Fatalf("create = %+v %v", p, err)
	}
	// Left out, a save keeps them; named, it replaces them.
	if p, _, err = s.Update(p.ID, "Starter", starter, nil, CountsChange{}, 1); err != nil || !slices.Equal(p.ToolsOff, []string{ToolFiles, ToolCron}) {
		t.Fatalf("update without tools = %+v %v", p, err)
	}
	if p, _, err = s.Update(p.ID, "Starter", starter, &[]string{ToolLogs}, CountsChange{}, 2); err != nil || !slices.Equal(p.ToolsOff, []string{ToolLogs}) {
		t.Fatalf("update = %+v %v", p, err)
	}
	var field *FieldError
	for _, bad := range []string{"", "Cron", "terminal"} {
		if _, _, err := s.Update(p.ID, "Starter", starter, &[]string{ToolCron, bad}, CountsChange{}, 3); !errors.As(err, &field) || field.Field != "tools_off" {
			t.Errorf("%q: %v", bad, err)
		}
		if _, _, err := s.Create("Other", starter, []string{bad}, Counts{}, 3); !errors.As(err, &field) || field.Field != "tools_off" {
			t.Errorf("create %q: %v", bad, err)
		}
	}
	saved, err := s.Read()
	if err != nil || saved.Revision != 3 || !slices.Equal(saved.Plans[0].ToolsOff, []string{ToolLogs}) {
		t.Fatalf("read = %+v %v", saved, err)
	}
	// With every tool on, the file is as it was before there were tools.
	if _, _, err = s.Update(p.ID, "Starter", starter, &[]string{}, CountsChange{}, 3); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(s.Path()); err != nil || strings.Contains(string(raw), "tools_off") {
		t.Fatalf("%s %v", raw, err)
	}
}

func TestCounts(t *testing.T) {
	s := open(t)
	p, _, err := s.Create("Starter", starter, nil, Counts{Mailboxes: 5, Domains: MaxCount}, 0)
	if err != nil || p.Most != (Counts{Mailboxes: 5, Domains: MaxCount}) {
		t.Fatalf("create = %+v %v", p, err)
	}
	n := func(v int) *int { return &v }
	if p, _, err = s.Update(p.ID, "Starter", starter, nil, CountsChange{Databases: n(2), Domains: n(0), TrafficGiB: n(500)}, 1); err != nil || p.Most != (Counts{Mailboxes: 5, Databases: 2, TrafficGiB: 500}) {
		t.Fatalf("update = %+v %v", p, err)
	}
	var field *FieldError
	for name, bad := range map[string]Counts{"max_mailboxes": {Mailboxes: -1}, "max_databases": {Databases: MaxCount + 1}, "max_domains": {Domains: -5}, "traffic_gib": {TrafficGiB: MaxTrafficGiB + 1}} {
		if _, _, err := s.Create("Other", starter, nil, bad, 2); !errors.As(err, &field) || field.Field != name {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	if saved, err := s.Read(); err != nil || saved.Revision != 2 || saved.Plans[0].Most != p.Most {
		t.Fatalf("read = %+v %v", saved, err)
	}
	// With no number, the file is as it was before a plan could name one.
	if _, _, err = s.Update(p.ID, "Starter", starter, nil, CountsChange{n(0), n(0), n(0), n(0)}, 2); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(s.Path()); err != nil || strings.Contains(string(raw), "most") {
		t.Fatalf("%s %v", raw, err)
	}
}

func TestTheListIsBounded(t *testing.T) {
	s := open(t)
	for i := range MaxPlans {
		if _, _, err := s.Create("Plan "+strings.Repeat("x", i+1), starter, nil, Counts{}, uint64(i)); err != nil {
			t.Fatal(i, err)
		}
	}
	if _, _, err := s.Create("One more", starter, nil, Counts{}, MaxPlans); !errors.Is(err, ErrFull) {
		t.Fatalf("past the bound: %v", err)
	}
}

func TestADamagedFileIsKept(t *testing.T) {
	s := open(t)
	for _, raw := range []string{"{", `{"version":2,"revision":1,"plans":[]}`, `{"version":1,"revision":1,"plans":[],"more":1}`, `{"version":1,"revision":1,"plans":[{"id":"x","name":"a","limits":{}}]}`,
		`{"version":1,"revision":1,"plans":[{"id":"00000000000000000000000000000001","name":"a","limits":{"disk_mib":2048,"processes":100,"memory_mib":1024,"cpu_percent":100,"io_mib_per_second":50,"iops":2000},"tools_off":["shell"]}]}`} {
		if err := os.WriteFile(s.Path(), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Read(); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: %v", raw, err)
		}
		if _, _, err := s.Create("Starter", starter, nil, Counts{}, 0); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: create %v", raw, err)
		}
		if got, _ := os.ReadFile(s.Path()); string(got) != raw {
			t.Errorf("the damaged file changed: %s", got)
		}
	}
}

func TestCompare(t *testing.T) {
	old := starter
	p := Plan{Limits: old, Earlier: []Limits{{DiskMiB: 1024, Processes: 100, MemoryMiB: 512, CPUPercent: 100, IOMiBPerSecond: 50, IOPS: 2000}}}
	with := func(change func(*Limits)) Limits { l := old; change(&l); return l }
	for name, c := range map[string]struct {
		now  Limits
		want Standing
	}{
		"the plan's":             {old, Same},
		"the earlier limits":     {p.Earlier[0], Earlier},
		"only the disk changed":  {with(func(l *Limits) { l.DiskMiB = 1024 }), Earlier},
		"memory set by hand":     {with(func(l *Limits) { l.MemoryMiB = 4096 }), Own},
		"disk grown by hand":     {with(func(l *Limits) { l.DiskMiB = 9000 }), Own},
		"no disk speed reported": {speedless(old), Same},
		"old, no speed reported": {speedless(p.Earlier[0]), Earlier},
	} {
		if got := p.Compare(c.now); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

func TestSizeText(t *testing.T) {
	for mib, want := range map[int]string{0: "0 MB", 64: "64 MB", 1024: "1 GB", 1844: "1844 MB", 5120: "5 GB", 1 << 20: "1024 GB"} {
		if got := SizeText(mib); got != want {
			t.Errorf("SizeText(%d) = %q, want %q", mib, got, want)
		}
	}
}
