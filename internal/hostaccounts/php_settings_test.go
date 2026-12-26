package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
	"sifruno/internal/olsweb"
)

// movedPHP is what a move carried from the old server: a flag, two settings
// its administrator locked (one above any plan's memory here) and one the
// site set.
var movedPHP = []olsweb.PHPSetting{
	{Name: "display_errors", Value: "off", Flag: true},
	{Name: "max_execution_time", Value: "90", Admin: true},
	{Name: "max_input_vars", Value: "4000"},
	{Name: "memory_limit", Value: "2G", Admin: true},
}

// movedFixture is a live site with movedPHP from a move and 512 MiB of
// memory, so the move's memory_limit is capped.
func movedFixture(t *testing.T, s *store) record {
	t.Helper()
	live := liveFixture(t, s)
	ctx := context.Background()
	release := busy(s, live.Account.ID)
	err := s.setSiteFolders(ctx, live.Account.ID, SiteProtection{Users: map[string][]byte{}, PHPSettings: movedPHP}, "test operator", "Move a website here")
	release()
	if err != nil {
		t.Fatal(err)
	}
	r := recordFor(t, s, live.Account.ID)
	if _, err := s.setPlan(ctx, r.Account.ID, PlanInput{Plan: "small", Limits: AccountLimits{Processes: 100, MemoryMiB: 512, CPUPercent: 100}, ExpectedRevision: r.Account.Revision, Reason: "Smaller plan"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	return recordFor(t, s, live.Account.ID)
}

func phpInput(r record, settings ...PHPSettingInput) PHPSettingsInput {
	if settings == nil {
		settings = []PHPSettingInput{}
	}
	return PHPSettingsInput{Settings: settings, ExpectedRevision: r.Account.Revision, Reason: "PHP settings changed on the website's page"}
}

// TestPHPSettingValuesAtTheirEdges: each setting's lowest and highest value
// is taken, one past either end is refused with a sentence giving the range,
// and only the one form PHP reads as written is taken.
func TestPHPSettingValuesAtTheirEdges(t *testing.T) {
	memoryRange := "memory_limit must be from 32M to 512M (this website's memory)."
	sizeRange := func(name string) string { return name + " must be from 1M to 2G." }
	timeRange := func(name string) string { return name + " must be from 1 to 3600 seconds." }
	varsRange := "max_input_vars must be from 100 to 100000."
	cases := []struct {
		name, value string
		ok          bool
		message     string
	}{
		{"memory_limit", "32M", true, ""},
		{"memory_limit", "32768K", true, ""},
		{"memory_limit", "32767K", false, memoryRange},
		{"memory_limit", "31M", false, memoryRange},
		{"memory_limit", "512M", true, ""},
		{"memory_limit", "256m", true, ""},
		{"memory_limit", "513M", false, memoryRange},
		{"memory_limit", "1G", false, memoryRange},
		{"memory_limit", "-1", false, memoryRange + " Write it as a whole number with no leading zero, then K, M or G, such as 256M."},
		{"memory_limit", "268435456", false, memoryRange + " Write it as a whole number with no leading zero, then K, M or G, such as 256M."},
		{"memory_limit", "0256M", false, memoryRange + " Write it as a whole number with no leading zero, then K, M or G, such as 256M."},
		{"memory_limit", "256MB", false, memoryRange + " Write it as a whole number with no leading zero, then K, M or G, such as 256M."},
		{"memory_limit", "100000K", false, memoryRange + " Write it as a whole number with no leading zero, then K, M or G, such as 256M."},
		{"memory_limit", " 256M", false, memoryRange + " Write it as a whole number with no leading zero, then K, M or G, such as 256M."},
		{"upload_max_filesize", "1M", true, ""},
		{"upload_max_filesize", "1024K", true, ""},
		{"upload_max_filesize", "1023K", false, sizeRange("upload_max_filesize")},
		{"upload_max_filesize", "2G", true, ""},
		{"upload_max_filesize", "2048M", true, ""},
		{"upload_max_filesize", "2049M", false, sizeRange("upload_max_filesize")},
		{"upload_max_filesize", "3g", false, sizeRange("upload_max_filesize")},
		{"upload_max_filesize", "0M", false, sizeRange("upload_max_filesize") + " Write it as a whole number with no leading zero, then K, M or G, such as 256M."},
		{"post_max_size", "1M", true, ""},
		{"post_max_size", "1023K", false, sizeRange("post_max_size")},
		{"post_max_size", "2G", true, ""},
		{"post_max_size", "2049M", false, sizeRange("post_max_size")},
		{"post_max_size", "2097152K", false, sizeRange("post_max_size") + " Write it as a whole number with no leading zero, then K, M or G, such as 256M."},
		{"post_max_size", "8", false, sizeRange("post_max_size") + " Write it as a whole number with no leading zero, then K, M or G, such as 256M."},
		{"max_execution_time", "1", true, ""},
		{"max_execution_time", "0", false, timeRange("max_execution_time") + " Write it as a whole number of seconds with no leading zero, such as 120."},
		{"max_execution_time", "3600", true, ""},
		{"max_execution_time", "3601", false, timeRange("max_execution_time")},
		{"max_execution_time", "0120", false, timeRange("max_execution_time") + " Write it as a whole number of seconds with no leading zero, such as 120."},
		{"max_execution_time", "120s", false, timeRange("max_execution_time") + " Write it as a whole number of seconds with no leading zero, such as 120."},
		{"max_execution_time", "-1", false, timeRange("max_execution_time") + " Write it as a whole number of seconds with no leading zero, such as 120."},
		{"max_input_time", "1", true, ""},
		{"max_input_time", "3600", true, ""},
		{"max_input_time", "3601", false, timeRange("max_input_time")},
		{"max_input_time", "", false, timeRange("max_input_time") + " Write it as a whole number of seconds with no leading zero, such as 120."},
		{"max_input_vars", "100", true, ""},
		{"max_input_vars", "99", false, varsRange},
		{"max_input_vars", "100000", true, ""},
		{"max_input_vars", "100001", false, varsRange},
		{"max_input_vars", "1e3", false, varsRange + " Write it as a whole number with no leading zero, such as 3000."},
		{"max_input_vars", "01000", false, varsRange + " Write it as a whole number with no leading zero, such as 3000."},
	}
	for _, c := range cases {
		problems := CheckPHPSettingsInput([]PHPSettingInput{{Name: c.name, Value: c.value}}, 512)
		if c.ok {
			if len(problems) != 0 {
				t.Errorf("%s %q refused: %+v", c.name, c.value, problems)
			}
			continue
		}
		if len(problems) != 1 || problems[0] != (PHPSettingProblem{Index: 0, Field: "value", Value: c.value, Message: c.message}) {
			t.Errorf("%s %q: %+v, want %q", c.name, c.value, problems, c.message)
		}
	}
	// The highest memory_limit is the account's memory, whatever it is.
	if p := CheckPHPSettingsInput([]PHPSettingInput{{Name: "memory_limit", Value: "1G"}}, 1024); len(p) != 0 {
		t.Errorf("1G for 1024 MiB: %+v", p)
	}
	if p := CheckPHPSettingsInput([]PHPSettingInput{{Name: "memory_limit", Value: "1025M"}}, 1024); len(p) != 1 || p[0].Message != "memory_limit must be from 32M to 1024M (this website's memory)." {
		t.Errorf("1025M for 1024 MiB: %+v", p)
	}
}

// TestPHPSettingNamesAndPairs: a name not on the list or listed twice is
// refused at its name; post_max_size below upload_max_filesize is refused at
// post_max_size, and each wrong entry gets its own problem, in order.
func TestPHPSettingNamesAndPairs(t *testing.T) {
	problems := CheckPHPSettingsInput([]PHPSettingInput{
		{Name: "display_errors", Value: "on"},
		{Name: "memory_limit", Value: "128M"},
		{Name: "Memory_limit", Value: "128M"},
		{Name: "memory_limit", Value: "256M"},
		{Name: "max_input_vars", Value: "5"},
	}, 512)
	want := []PHPSettingProblem{
		{Index: 0, Field: "name", Value: "display_errors", Message: "This is not a PHP setting the website's page can change. It can change memory_limit, upload_max_filesize, post_max_size, max_execution_time, max_input_time and max_input_vars."},
		{Index: 2, Field: "name", Value: "Memory_limit", Message: "This is not a PHP setting the website's page can change. It can change memory_limit, upload_max_filesize, post_max_size, max_execution_time, max_input_time and max_input_vars."},
		{Index: 3, Field: "name", Value: "memory_limit", Message: "memory_limit is listed more than once. List each setting once."},
		{Index: 4, Field: "value", Value: "5", Message: "max_input_vars must be from 100 to 100000."},
	}
	if !reflect.DeepEqual(problems, want) {
		t.Fatalf("problems\n%+v\nwant\n%+v", problems, want)
	}

	pair := func(upload, post string) []PHPSettingProblem {
		return CheckPHPSettingsInput([]PHPSettingInput{{Name: "post_max_size", Value: post}, {Name: "max_input_vars", Value: "1"}, {Name: "upload_max_filesize", Value: upload}}, 512)
	}
	low := pair("64m", "32M")
	if len(low) != 2 || low[0] != (PHPSettingProblem{Index: 0, Field: "value", Value: "32M", Message: "post_max_size must be at least upload_max_filesize (64M): a file upload is sent inside a post."}) || low[1].Index != 1 {
		t.Fatalf("post below upload: %+v", low)
	}
	if p := pair("64m", "65536K"); len(p) != 1 || p[0].Index != 1 {
		t.Fatalf("post equal to upload: %+v", p)
	}
	// Only when both are set here; one that is wrong itself is said once.
	if p := CheckPHPSettingsInput([]PHPSettingInput{{Name: "post_max_size", Value: "1M"}}, 512); len(p) != 0 {
		t.Fatalf("post alone: %+v", p)
	}
	if p := pair("3G", "1M"); len(p) != 2 || p[1].Index != 2 || !strings.HasPrefix(p[1].Message, "upload_max_filesize must be") {
		t.Fatalf("a wrong upload: %+v", p)
	}
	if p := CheckPHPSettingsInput([]PHPSettingInput{}, 512); p == nil || len(p) != 0 {
		t.Fatalf("an empty set: %+v", p)
	}
}

// TestPHPSettingsMergeKeepsTheMoveLock: the panel's setting replaces the
// move's of the same name and keeps its lock; one only the panel set is
// unlocked; memory_limit is then capped at the account's memory.
func TestPHPSettingsMergeKeepsTheMoveLock(t *testing.T) {
	panel := []olsweb.PHPSetting{{Name: "max_execution_time", Value: "120"}, {Name: "memory_limit", Value: "256M"}, {Name: "upload_max_filesize", Value: "64M"}}
	merged := mergePHPSettings(movedPHP, panel)
	want := []olsweb.PHPSetting{
		{Name: "display_errors", Value: "off", Flag: true},
		{Name: "max_execution_time", Value: "120", Admin: true},
		{Name: "max_input_vars", Value: "4000"},
		{Name: "memory_limit", Value: "256M", Admin: true},
		{Name: "upload_max_filesize", Value: "64M"},
	}
	if !reflect.DeepEqual(merged, want) || olsweb.CheckPHPSettings(sitePHP(merged, 512), 512) != nil {
		t.Fatalf("merged\n%+v\nwant\n%+v", merged, want)
	}
	if movedPHP[1].Value != "90" {
		t.Fatal("the merge changed the move's settings")
	}
	if got := mergePHPSettings(movedPHP, nil); !reflect.DeepEqual(got, movedPHP) {
		t.Fatalf("no panel set: %+v", got)
	}
	if got := mergePHPSettings(nil, panel); !reflect.DeepEqual(got, panel) {
		t.Fatalf("no move: %+v", got)
	}

	view := PHPSettingsView{MemoryMiB: 512, Moved: movedPHP, Panel: []olsweb.PHPSetting{{Name: "max_execution_time", Value: "120"}, {Name: "upload_max_filesize", Value: "64M"}}}
	wantEffect := []PHPSettingInEffect{
		{Name: "display_errors", Value: "off", Source: "move"},
		{Name: "max_execution_time", Value: "120", Source: "panel", Locked: true},
		{Name: "max_input_vars", Value: "4000", Source: "move"},
		{Name: "memory_limit", Value: "512M", Source: "move", Locked: true},
		{Name: "upload_max_filesize", Value: "64M", Source: "panel"},
	}
	if got := view.InEffect(); !reflect.DeepEqual(got, wantEffect) {
		t.Fatalf("in effect\n%+v\nwant\n%+v", got, wantEffect)
	}
	if got := (PHPSettingsView{MemoryMiB: 512, Moved: []olsweb.PHPSetting{}, Panel: []olsweb.PHPSetting{}}).InEffect(); got == nil || len(got) != 0 {
		t.Fatalf("none: %+v", got)
	}
}

func TestPHPSettingsGoLiveAndJournal(t *testing.T) {
	s, f := webStore(t)
	r := movedFixture(t, s)
	id := r.Account.ID
	ctx := context.Background()

	// Before: the move's settings, its memory_limit capped at 512 MiB.
	view, err := s.phpSettings(ctx, id)
	if err != nil || view.Revision != r.Account.Revision || view.MemoryMiB != 512 || !reflect.DeepEqual(view.Moved, movedPHP) || len(view.Panel) != 0 || view.Panel == nil {
		t.Fatalf("read before: %v %+v", err, view)
	}
	if effect := view.InEffect(); effect[3] != (PHPSettingInEffect{Name: "memory_limit", Value: "512M", Source: "move", Locked: true}) {
		t.Fatalf("capped move: %+v", effect)
	}

	in := phpInput(r, PHPSettingInput{Name: "max_execution_time", Value: "120"}, PHPSettingInput{Name: "upload_max_filesize", Value: "64m"}, PHPSettingInput{Name: "post_max_size", Value: "96M"}, PHPSettingInput{Name: "memory_limit", Value: "256M"})
	got, err := s.setPHPSettings(ctx, id, in, "test operator")
	if err != nil {
		t.Fatal(err)
	}
	if got.Revision != r.Account.Revision+1 || got.State != "active" || got.Limits.MemoryMiB != 512 {
		t.Fatalf("answer %+v", got)
	}
	if h := historyActions(t, s, id); strings.Join(h[len(h)-2:], " ") != "php_settings:intended php_settings:succeeded" {
		t.Fatalf("journal %v", h)
	}
	if e := lastEvent(t, s, id); e.Before == nil || e.After.Revision != e.Before.Revision+1 || e.Actor != "test operator" || e.Reason != in.Reason {
		t.Fatalf("journal row %+v", e)
	}
	stored := recordFor(t, s, id)
	if stored.Pending != nil || stored.PHPSettingsNext != "" || stored.PHPSettings != `[{"name":"max_execution_time","value":"120"},{"name":"memory_limit","value":"256M"},{"name":"post_max_size","value":"96M"},{"name":"upload_max_filesize","value":"64M"}]` || stored.Folders != r.Folders {
		t.Fatalf("record %+v", stored)
	}
	site := siteOf(t, f.sites, id)
	wantSite := []olsweb.PHPSetting{
		{Name: "display_errors", Value: "off", Flag: true},
		{Name: "max_execution_time", Value: "120", Admin: true},
		{Name: "max_input_vars", Value: "4000"},
		{Name: "memory_limit", Value: "256M", Admin: true},
		{Name: "post_max_size", Value: "96M"},
		{Name: "upload_max_filesize", Value: "64M"},
	}
	if !reflect.DeepEqual(site.PHPSettings, wantSite) {
		t.Fatalf("site\n%+v\nwant\n%+v", site.PHPSettings, wantSite)
	}
	files, err := renderUnderHome(f.sites)
	if err != nil {
		t.Fatal(err)
	}
	block := "\nphpIniOverride  {\nphp_flag display_errors off\nphp_admin_value max_execution_time 120\nphp_value max_input_vars 4000\nphp_admin_value memory_limit 256M\nphp_value post_max_size 96M\nphp_value upload_max_filesize 64M\n}\n"
	if vh := string(files[olsweb.VhostConfigPath(site.Name)]); !strings.Contains(vh, block) {
		t.Fatalf("vhost lacks\n%s\nin\n%s", block, vh)
	}

	view, err = s.phpSettings(ctx, id)
	if err != nil || view.Revision != got.Revision || len(view.Panel) != 4 || view.Panel[3] != (olsweb.PHPSetting{Name: "upload_max_filesize", Value: "64M"}) {
		t.Fatalf("read after: %v %+v", err, view)
	}
	if effect := view.InEffect(); len(effect) != 6 || effect[1] != (PHPSettingInEffect{Name: "max_execution_time", Value: "120", Source: "panel", Locked: true}) || effect[4] != (PHPSettingInEffect{Name: "post_max_size", Value: "96M", Source: "panel"}) {
		t.Fatalf("in effect %+v", effect)
	}

	// The same set again, in another case, changes nothing.
	applies := f.siteApplies
	again := in
	again.ExpectedRevision = got.Revision
	again.Settings = []PHPSettingInput{{Name: "upload_max_filesize", Value: "64M"}, {Name: "memory_limit", Value: "256m"}, {Name: "post_max_size", Value: "96m"}, {Name: "max_execution_time", Value: "120"}}
	if same, err := s.setPHPSettings(ctx, id, again, "test operator"); err != nil || same.Revision != got.Revision || f.siteApplies != applies {
		t.Fatalf("unchanged set: %v %+v", err, same)
	}
	// An empty list clears them: the move's settings are back, capped.
	cleared, err := s.setPHPSettings(ctx, id, phpInput(recordFor(t, s, id)), "test operator")
	if err != nil || cleared.Revision != got.Revision+1 || recordFor(t, s, id).PHPSettings != "" {
		t.Fatalf("clear: %v %+v", err, cleared)
	}
	if site := siteOf(t, f.sites, id); !reflect.DeepEqual(site.PHPSettings, sitePHP(movedPHP, 512)) || site.PHPSettings[3].Value != "512M" {
		t.Fatalf("cleared site %+v", site.PHPSettings)
	}
}

// TestPHPSettingsOnASiteWithoutAMove: with nothing moved, each setting is
// written unlocked, and a plan that lowers the memory caps memory_limit.
func TestPHPSettingsOnASiteWithoutAMove(t *testing.T) {
	s, f := webStore(t)
	live := liveFixture(t, s)
	id := live.Account.ID
	ctx := context.Background()
	got, err := s.setPHPSettings(ctx, id, phpInput(live, PHPSettingInput{Name: "memory_limit", Value: "1G"}, PHPSettingInput{Name: "max_input_vars", Value: "3000"}), "test operator")
	if err != nil {
		t.Fatal(err)
	}
	want := []olsweb.PHPSetting{{Name: "max_input_vars", Value: "3000"}, {Name: "memory_limit", Value: "1G"}}
	if site := siteOf(t, f.sites, id); !reflect.DeepEqual(site.PHPSettings, want) {
		t.Fatalf("site %+v", site.PHPSettings)
	}
	if _, err := s.setPlan(ctx, id, PlanInput{Plan: "small", Limits: AccountLimits{Processes: 100, MemoryMiB: 512, CPUPercent: 100}, ExpectedRevision: got.Revision, Reason: "Smaller plan"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	if site := siteOf(t, f.sites, id); site.PHPSettings[1] != (olsweb.PHPSetting{Name: "memory_limit", Value: "512M"}) {
		t.Fatalf("after a smaller plan %+v", site.PHPSettings)
	}
	view, err := s.phpSettings(ctx, id)
	if err != nil || view.InEffect()[1] != (PHPSettingInEffect{Name: "memory_limit", Value: "512M", Source: "panel"}) {
		t.Fatalf("read %v %+v", err, view)
	}
	// The recorded 1G is kept; sending it again is refused at 512 MiB.
	r := recordFor(t, s, id)
	if !strings.Contains(r.PHPSettings, `"1G"`) {
		t.Fatalf("record %s", r.PHPSettings)
	}
	if _, err := s.setPHPSettings(ctx, id, phpInput(r, PHPSettingInput{Name: "memory_limit", Value: "1G"}), "test operator"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("1G at 512 MiB: %v", err)
	}
}

func TestPHPSettingsRefusalsJournalNothing(t *testing.T) {
	s, f := webStore(t)
	r := movedFixture(t, s)
	id := r.Account.ID
	ctx := context.Background()
	applies := f.siteApplies
	good := phpInput(r, PHPSettingInput{Name: "max_input_vars", Value: "3000"})
	seven := phpInput(r)
	for _, name := range append(PHPSettingNames, "memory_limit") {
		seven.Settings = append(seven.Settings, PHPSettingInput{Name: name, Value: "1"})
	}
	edit := func(change func(*PHPSettingsInput)) PHPSettingsInput {
		in := good
		in.Settings = append([]PHPSettingInput(nil), good.Settings...)
		change(&in)
		return in
	}
	for name, in := range map[string]PHPSettingsInput{
		"list left out":         edit(func(in *PHPSettingsInput) { in.Settings = nil }),
		"no revision":           edit(func(in *PHPSettingsInput) { in.ExpectedRevision = 0 }),
		"no reason":             edit(func(in *PHPSettingsInput) { in.Reason = "" }),
		"more than six":         seven,
		"an unknown name":       edit(func(in *PHPSettingsInput) { in.Settings[0].Name = "open_basedir" }),
		"a value out of range":  edit(func(in *PHPSettingsInput) { in.Settings[0].Value = "99" }),
		"an injected value":     edit(func(in *PHPSettingsInput) { in.Settings[0].Value = "3000\nphp_admin_value open_basedir /" }),
		"memory above the plan": edit(func(in *PHPSettingsInput) { in.Settings[0] = PHPSettingInput{Name: "memory_limit", Value: "513M"} }),
		"post below upload": edit(func(in *PHPSettingsInput) {
			in.Settings = []PHPSettingInput{{Name: "upload_max_filesize", Value: "64M"}, {Name: "post_max_size", Value: "32M"}}
		}),
	} {
		if _, err := s.setPHPSettings(ctx, id, in, "test operator"); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := s.setPHPSettings(ctx, "x", good, "test operator"); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad id: %v", err)
	}
	if _, err := s.setPHPSettings(ctx, id, good, ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("no actor: %v", err)
	}
	if _, err := s.setPHPSettings(ctx, strings.Repeat("b", 32), good, "test operator"); !errors.Is(err, ErrNotFound) {
		t.Errorf("no such account: %v", err)
	}
	stale := good
	stale.ExpectedRevision++
	if _, err := s.setPHPSettings(ctx, id, stale, "test operator"); !errors.Is(err, ErrConflict) {
		t.Errorf("stale revision: %v", err)
	}
	// While a WordPress install or a move holds the account.
	release := busy(s, id)
	if _, err := s.setPHPSettings(ctx, id, good, "test operator"); !errors.Is(err, ErrConflict) {
		t.Errorf("busy account: %v", err)
	}
	release()
	if after := recordFor(t, s, id); !reflect.DeepEqual(after, r) || f.siteApplies != applies {
		t.Fatalf("a refusal changed the record or the config: %+v, %d applies", after, f.siteApplies-applies)
	}
	// Not for a suspended site, an account with no live site, or with the
	// web operation off.
	suspended, err := suspend(s, r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.setPHPSettings(ctx, id, phpInput(recordFor(t, s, id), good.Settings...), "test operator"); !errors.Is(err, ErrConflict) || recordFor(t, s, id).Account.Revision != suspended.Revision {
		t.Errorf("suspended site: %v", err)
	}
	bare := createFixtureNamed(t, s, "bareacct", "bare.test")
	if _, err := s.setPHPSettings(ctx, bare.ID, PHPSettingsInput{Settings: good.Settings, ExpectedRevision: bare.Revision, Reason: "x"}, "test operator"); !errors.Is(err, ErrConflict) {
		t.Errorf("no live site: %v", err)
	}
	s.web = nil
	if _, err := s.setPHPSettings(ctx, id, phpInput(recordFor(t, s, id), good.Settings...), "test operator"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("web operation off: %v", err)
	}
	if h := historyActions(t, s, id); strings.Contains(strings.Join(h, " "), "php_settings") {
		t.Fatalf("a refusal was journaled: %v", h)
	}
}

func TestPHPSettingsRejectedConfigChangesNothing(t *testing.T) {
	s, f := webStore(t)
	r := movedFixture(t, s)
	f.failure = "sites-reject"
	if _, err := s.setPHPSettings(context.Background(), r.Account.ID, phpInput(r, PHPSettingInput{Name: "memory_limit", Value: "256M"}), "test operator"); !errors.Is(err, ErrWebRejected) {
		t.Fatalf("rejected config: %v", err)
	}
	after := recordFor(t, s, r.Account.ID)
	if after.Pending != nil || after.PHPSettings != "" || after.PHPSettingsNext != "" || after.Account != r.Account {
		t.Fatalf("a rejected change left %+v", after)
	}
	if h := historyActions(t, s, r.Account.ID); h[len(h)-1] != "php_settings:rejected" {
		t.Fatalf("journal %v", h)
	}
	// The next change works: nothing was left pending.
	f.failure = ""
	if _, err := s.setPHPSettings(context.Background(), r.Account.ID, phpInput(after, PHPSettingInput{Name: "memory_limit", Value: "256M"}), "test operator"); err != nil {
		t.Fatal(err)
	}
}

func TestPHPSettingsInterruptedApplyIsFinishedByRefresh(t *testing.T) {
	s, f := webStore(t)
	r := movedFixture(t, s)
	id := r.Account.ID
	ctx := context.Background()
	f.failure = "sites"
	if _, err := s.setPHPSettings(ctx, id, phpInput(r, PHPSettingInput{Name: "max_execution_time", Value: "300"}), "test operator"); !errors.Is(err, ErrRecovery) {
		t.Fatalf("failed apply: %v", err)
	}
	pendingRecord := recordFor(t, s, id)
	if pendingRecord.Pending == nil || pendingRecord.Pending.Action != "php_settings" || pendingRecord.PHPSettingsNext != `[{"name":"max_execution_time","value":"300"}]` || pendingRecord.PHPSettings != "" || pendingRecord.Pending.Target != phpSettingsDigest(pendingRecord.PHPSettingsNext) {
		t.Fatalf("pending php_settings op not durable: %+v", pendingRecord)
	}
	// A recovery renders the set being installed, over the move's lock.
	if site := webSites([]record{pendingRecord}, "", nil)[0]; site.PHPSettings[1] != (olsweb.PHPSetting{Name: "max_execution_time", Value: "300", Admin: true}) {
		t.Fatalf("site %+v", site.PHPSettings)
	}
	// Every other mutation waits for it.
	if _, err := s.setWeb(ctx, id, WebInput{PHPVersion: "8.4", QuotaMiB: 200, ExpectedRevision: pendingRecord.Account.Revision, Reason: "x"}, "test operator"); !errors.Is(err, ErrRecovery) {
		t.Fatalf("a mutation during a pending php_settings op: %v", err)
	}
	f.failure = ""
	s.mu.Lock()
	err := s.refresh(ctx, true)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	finished := recordFor(t, s, id)
	if finished.Pending != nil || finished.PHPSettingsNext != "" || finished.PHPSettings != `[{"name":"max_execution_time","value":"300"}]` || finished.Account.Revision != r.Account.Revision+1 {
		t.Fatalf("refresh did not finish the php_settings op: %+v", finished)
	}
	if h := historyActions(t, s, id); h[len(h)-1] != "php_settings:reconciled" {
		t.Fatalf("journal %v", h)
	}

	// An interrupted clear is finished the same way.
	f.failure = "sites"
	if _, err := s.setPHPSettings(ctx, id, phpInput(finished), "test operator"); !errors.Is(err, ErrRecovery) {
		t.Fatalf("failed clear: %v", err)
	}
	if p := recordFor(t, s, id); p.Pending == nil || p.PHPSettingsNext != "" || p.Pending.Target != phpSettingsDigest("") {
		t.Fatalf("pending clear: %+v", p)
	}
	f.failure = ""
	s.mu.Lock()
	err = s.refresh(ctx, true)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if done := recordFor(t, s, id); done.Pending != nil || done.PHPSettings != "" || done.Account.Revision != finished.Account.Revision+1 {
		t.Fatalf("refresh did not finish the clear: %+v", done)
	}

	// One that now fails its test ends rejected, unchanged.
	before := recordFor(t, s, id)
	f.failure = "sites"
	if _, err := s.setPHPSettings(ctx, id, phpInput(before, PHPSettingInput{Name: "max_input_time", Value: "60"}), "test operator"); !errors.Is(err, ErrRecovery) {
		t.Fatalf("failed apply: %v", err)
	}
	f.failure = "sites-reject"
	s.mu.Lock()
	err = s.refresh(ctx, true)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if after := recordFor(t, s, id); after.Pending != nil || after.PHPSettings != "" || after.PHPSettingsNext != "" || after.Account != before.Account {
		t.Fatalf("a recovery that failed its test must end rejected and unchanged: %+v", after)
	}
	if h := historyActions(t, s, id); h[len(h)-1] != "php_settings:rejected" {
		t.Fatalf("journal %v", h)
	}
}

func TestPHPSettingsStoredFormIsChecked(t *testing.T) {
	s, f := webStore(t)
	r := movedFixture(t, s)
	ctx := context.Background()
	if _, err := s.setPHPSettings(ctx, r.Account.ID, phpInput(r, PHPSettingInput{Name: "memory_limit", Value: "256M"}), "test operator"); err != nil {
		t.Fatal(err)
	}
	good := recordFor(t, s, r.Account.ID)
	for name, stored := range map[string]string{
		"lower case":       `[{"name":"memory_limit","value":"256m"}]`,
		"not sorted":       `[{"name":"memory_limit","value":"256M"},{"name":"max_input_vars","value":"3000"}]`,
		"listed twice":     `[{"name":"memory_limit","value":"256M"},{"name":"memory_limit","value":"256M"}]`,
		"an unknown name":  `[{"name":"open_basedir","value":"256M"}]`,
		"locked":           `[{"name":"memory_limit","value":"256M","admin":true}]`,
		"a flag":           `[{"name":"memory_limit","value":"256M","flag":true}]`,
		"out of range":     `[{"name":"max_input_vars","value":"99"}]`,
		"a leading zero":   `[{"name":"max_input_vars","value":"03000"}]`,
		"above any plan":   `[{"name":"memory_limit","value":"65537M"}]`,
		"post below":       `[{"name":"post_max_size","value":"8M"},{"name":"upload_max_filesize","value":"64M"}]`,
		"an empty list":    `[]`,
		"null":             `null`,
		"an unknown field": `[{"name":"memory_limit","value":"256M","lock":true}]`,
		"spaced":           `[{"name": "memory_limit","value":"256M"}]`,
	} {
		bad := good
		bad.PHPSettings = stored
		if err := s.save(bad); err != nil {
			t.Fatal(err)
		}
		if _, err := s.records(); !errors.Is(err, ErrRecovery) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A set being installed belongs to a pending php_settings op only.
	bad := good
	bad.PHPSettingsNext = good.PHPSettings
	if err := s.save(bad); err != nil {
		t.Fatal(err)
	}
	if _, err := s.records(); !errors.Is(err, ErrRecovery) {
		t.Error("a next set without op is accepted")
	}
	if err := s.save(good); err != nil {
		t.Fatal(err)
	}
	if _, err := s.list(ctx); err != nil {
		t.Fatal(err)
	}

	// A pending op's target names exactly the set being installed.
	f.failure = "sites"
	if _, err := s.setPHPSettings(ctx, r.Account.ID, phpInput(good, PHPSettingInput{Name: "memory_limit", Value: "128M"}), "test operator"); !errors.Is(err, ErrRecovery) {
		t.Fatalf("failed apply: %v", err)
	}
	inFlight := recordFor(t, s, r.Account.ID)
	for name, edit := range map[string]func(*record){
		"another digest":      func(r *record) { r.Pending.Target = phpSettingsDigest(good.PHPSettings) },
		"the domains form":    func(r *record) { r.Pending.Target = "sha256=" + strings.TrimPrefix(r.Pending.Target, "php_settings=") },
		"an invalid next set": func(r *record) { r.PHPSettingsNext = `[{"name":"memory_limit","value":"128m"}]` },
	} {
		bad := inFlight
		p := *bad.Pending
		bad.Pending = &p
		edit(&bad)
		if err := s.save(bad); err != nil {
			t.Fatal(err)
		}
		if _, err := s.records(); !errors.Is(err, ErrRecovery) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := s.save(inFlight); err != nil {
		t.Fatal(err)
	}
	if _, err := s.records(); err != nil {
		t.Fatal(err)
	}
}

// TestPHPSettingsIntentChangesOnlyTheRevision: a php_settings intent's after
// is its before with the next revision; one that changes anything else on
// the account is refused.
func TestPHPSettingsIntentChangesOnlyTheRevision(t *testing.T) {
	s, _, _ := setupStore(t)
	s.web = &WebOptions{ServerUser: "nobody"}
	a := webChanges(t, s, createFixture(t, s), 1)
	r := recordFor(t, s, a.ID)
	rows := historyRows(t, s, a.ID)
	intent, result := rows[len(rows)-2], rows[len(rows)-1]
	errRollback := errors.New("roll back")
	for name, c := range map[string]struct {
		edit     func(*Account)
		accepted bool
	}{
		"the revision only":     {func(*Account) {}, true},
		"the revision skipped":  {func(a *Account) { a.Revision++ }, false},
		"the state changed too": {func(a *Account) { a.State = "suspended" }, false},
		"the switch changed":    {func(a *Account) { a.PlainHTTP = true }, false},
		"the plan changed too":  {func(a *Account) { a.Plan = "other" }, false},
	} {
		err := s.db.Update(func(tx *bolt.Tx) error {
			i, res := intent, result
			i.Action, res.Action = "php_settings", "php_settings"
			i.After = *i.Before
			i.After.Revision++
			c.edit(&i.After)
			res.Status, res.After = "rejected", *res.Before
			for _, row := range []operationEvent{i, res} {
				raw, _ := json.Marshal(row)
				if err := tx.Bucket(historyBucket).Put(eventKey(a.ID, row.Sequence), raw); err != nil {
					return err
				}
			}
			forged := r
			forged.Account = *res.Before
			if accepted := verifyHistory(tx, forged) == nil; accepted != c.accepted {
				t.Errorf("%s: accepted %v", name, accepted)
			}
			return errRollback
		})
		if !errors.Is(err, errRollback) {
			t.Fatal(err)
		}
	}
}

// TestPHPSettingsFitTheRecord: the largest record TestLargestRecordFits
// builds still fits with the largest panel set recorded beside it (its
// pending op is a domains one, so no second set is in flight).
func TestPHPSettingsFitTheRecord(t *testing.T) {
	largest := []PHPSettingInput{
		{Name: "max_execution_time", Value: "3600"}, {Name: "max_input_time", Value: "3600"}, {Name: "max_input_vars", Value: "100000"},
		{Name: "memory_limit", Value: "65536M"}, {Name: "post_max_size", Value: "2048M"}, {Name: "upload_max_filesize", Value: "2048M"},
	}
	if p := CheckPHPSettingsInput(largest, maxLimitMemoryMiB); len(p) != 0 {
		t.Fatalf("the largest set is refused: %+v", p)
	}
	encoded := encodePanelPHP(normalizePanelPHP(largest))
	if !validStoredPanelPHP(encoded) || len(encoded) > maxPanelPHPBytes {
		t.Fatalf("the largest set (%d bytes) is not stored", len(encoded))
	}
	domains := strings.Repeat("a", maxSiteDomainsBytes-2)
	keys := make([]string, MaxSSHKeys)
	for i := range keys {
		keys[i] = strings.Repeat("k", maxSSHKeyLine)
	}
	names := make([]string, olsweb.MaxDomainsPerSite)
	for i := range names {
		names[i] = strings.Repeat("n", 253)
	}
	escaped := func(n int) string { return strings.Repeat("<", n) }
	cert := CertificateState{NotAfter: math.MaxInt64, Fingerprint: strings.Repeat("f", 64), Names: strings.Join(names, ",")}
	limits := AccountLimits{Processes: math.MaxInt, MemoryMiB: math.MaxInt, CPUPercent: math.MaxInt, IOMiBPerSecond: math.MaxInt, IOPS: math.MaxInt}
	id := strings.Repeat("a", 32)
	home := "/" + strings.Repeat("h", 2047) + "/" + strings.Repeat("u", 32)
	when := time.Date(2026, 11, 24, 23, 59, 59, 999999999, time.FixedZone("", -12*3600))
	big := ^uint64(0)
	r := record{
		Version:   1,
		Account:   Account{ID: id, Username: strings.Repeat("u", 32), Domain: strings.Repeat("d", 253), Plan: escaped(64), Home: home, PublicHTML: home + "/public_html", State: "recovery_required", UID: lastAccountID, GID: lastAccountID, Revision: big, CreatedAt: when, UpdatedAt: when, Certificate: cert, Limits: limits},
		Tag:       "sifruno-managed-" + id,
		Ownership: ownership{Home: fileIdentity{big, big}, Public: fileIdentity{big, big}, Marker: fileIdentity{big, big}},
		Pending:   &pending{Action: "domains", Target: "sha256=" + strings.Repeat("0", 64), Actor: escaped(120), Reason: escaped(500), OperationID: id},
		Actor:     escaped(120), Reason: escaped(500), HistorySequence: big, HistoryStart: big,
		SSHKeys: strings.Join(keys, "\n"),
		Web:     WebState{PHPVersion: "8.3", QuotaMiB: math.MaxInt},
		TLS:     cert, LimitsNext: limits,
		Cron:    strings.Repeat("c", 64),
		Domains: domains, DomainsNext: domains,
		Folders:     largestFolders(t, id),
		PHPSettings: encoded,
	}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > maxRecordBytes {
		t.Fatalf("the largest record takes %d bytes, more than the %d records() admits", len(raw), maxRecordBytes)
	}
	t.Logf("the largest record with a PHP set takes %d of %d bytes", len(raw), maxRecordBytes)
}

func TestPHPSettingsHTTP(t *testing.T) {
	s, _ := webStore(t)
	r := movedFixture(t, s)
	id := r.Account.ID
	call := func(method, body string) (int, string) {
		req := httptest.NewRequest(method, "http://unix/v1/accounts/"+id+"/php-settings", strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		handler(s).ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	rev := r.Account.Revision
	wrap := func(input string) string { return `{"input":` + input + `,"actor":"test operator"}` }
	for name, body := range map[string]string{
		"list left out":         wrap(fmt.Sprintf(`{"expected_revision":%d,"reason":"x"}`, rev)),
		"list null":             wrap(fmt.Sprintf(`{"settings":null,"expected_revision":%d,"reason":"x"}`, rev)),
		"list as an object":     wrap(fmt.Sprintf(`{"settings":{"name":"memory_limit","value":"256M"},"expected_revision":%d,"reason":"x"}`, rev)),
		"a null entry":          wrap(fmt.Sprintf(`{"settings":[null],"expected_revision":%d,"reason":"x"}`, rev)),
		"an entry without name": wrap(fmt.Sprintf(`{"settings":[{"value":"256M"}],"expected_revision":%d,"reason":"x"}`, rev)),
		"an unknown entry key":  wrap(fmt.Sprintf(`{"settings":[{"name":"memory_limit","value":"256M","admin":true}],"expected_revision":%d,"reason":"x"}`, rev)),
		"an entry key twice":    wrap(fmt.Sprintf(`{"settings":[{"name":"memory_limit","name":"max_input_vars","value":"256M"}],"expected_revision":%d,"reason":"x"}`, rev)),
		"an entry key in case":  wrap(fmt.Sprintf(`{"settings":[{"Name":"memory_limit","value":"256M"}],"expected_revision":%d,"reason":"x"}`, rev)),
		"a value as a number":   wrap(fmt.Sprintf(`{"settings":[{"name":"max_input_vars","value":3000}],"expected_revision":%d,"reason":"x"}`, rev)),
		"an unknown input key":  wrap(fmt.Sprintf(`{"settings":[],"rules":"x","expected_revision":%d,"reason":"x"}`, rev)),
		"a value out of range":  wrap(fmt.Sprintf(`{"settings":[{"name":"memory_limit","value":"4G"}],"expected_revision":%d,"reason":"x"}`, rev)),
		"an injected value":     wrap(fmt.Sprintf(`{"settings":[{"name":"memory_limit","value":"256M\nphp_admin_value open_basedir /"}],"expected_revision":%d,"reason":"x"}`, rev)),
		"no actor":              fmt.Sprintf(`{"input":{"settings":[],"expected_revision":%d,"reason":"x"}}`, rev),
	} {
		if code, out := call("POST", body); code != 400 || !strings.Contains(out, `"invalid"`) {
			t.Errorf("%s: %d %s", name, code, out)
		}
	}
	// The wire shape is refused before the set's own check: an entry needs
	// both keys, though an empty name or value would fail that check too.
	for name, entry := range map[string]string{"no value": `{"name":"max_input_vars"}`, "no name": `{"value":"3000"}`} {
		req := httptest.NewRequest("POST", "http://unix/v1/accounts/"+id+"/php-settings", strings.NewReader(wrap(fmt.Sprintf(`{"settings":[%s],"expected_revision":%d,"reason":"x"}`, entry, rev))))
		req.Header.Set("Content-Type", "application/json")
		var in struct {
			Input PHPSettingsInput `json:"input"`
			Actor string           `json:"actor"`
		}
		if decodeBody(httptest.NewRecorder(), req, &in, []string{"settings", "expected_revision", "reason"}) == nil {
			t.Errorf("%s: decoded %+v", name, in.Input)
		}
	}
	if code, out := call("POST", wrap(fmt.Sprintf(`{"settings":[{"name":"max_input_vars","value":"3000"}],"expected_revision":%d,"reason":"x"}`, rev))); code != 200 || !strings.Contains(out, fmt.Sprintf(`"revision":%d`, rev+1)) {
		t.Fatalf("good: %d %s", code, out)
	}
	if code, out := call("POST", wrap(fmt.Sprintf(`{"settings":[],"expected_revision":%d,"reason":"x"}`, rev))); code != 409 || !strings.Contains(out, `"conflict"`) {
		t.Fatalf("stale: %d %s", code, out)
	}
	code, out := call("GET", "")
	if code != 200 || !strings.Contains(out, `"panel":[{"name":"max_input_vars","value":"3000"}]`) || !strings.Contains(out, `"memory_mib":512`) || !strings.Contains(out, `{"name":"memory_limit","value":"2G","admin":true}`) {
		t.Fatalf("read: %d %s", code, out)
	}
	req := httptest.NewRequest("GET", "http://unix/v1/accounts/x/php-settings", nil)
	w := httptest.NewRecorder()
	handler(s).ServeHTTP(w, req)
	if w.Code != 400 {
		t.Fatalf("bad id: %d", w.Code)
	}
}

// brokerTransport hands a client's request to the broker's handler, as its
// socket would.
type brokerTransport struct{ s *store }

func (b brokerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	handler(b.s).ServeHTTP(w, req)
	return w.Result(), nil
}

// TestPHPSettingsClientRoundTrip: the client's request is one the broker
// takes, and its answer one the client accepts.
func TestPHPSettingsClientRoundTrip(t *testing.T) {
	s, _ := webStore(t)
	r := movedFixture(t, s)
	h := &http.Client{Transport: brokerTransport{s}}
	c := &client{http: h, slow: h, long: h, configured: true}
	ctx := context.Background()
	view, err := c.PHPSettings(ctx, r.Account.ID)
	if err != nil || view.Revision != r.Account.Revision || !reflect.DeepEqual(view.Moved, movedPHP) {
		t.Fatalf("read: %v %+v", err, view)
	}
	got, err := c.SetPHPSettings(ctx, r.Account.ID, PHPSettingsInput{Settings: []PHPSettingInput{{Name: "upload_max_filesize", Value: "128m"}}, ExpectedRevision: view.Revision, Reason: "x"}, "test operator")
	if err != nil || got.Revision != view.Revision+1 {
		t.Fatalf("set: %v %+v", err, got)
	}
	// A list left out is sent as [], which clears them.
	cleared, err := c.SetPHPSettings(ctx, r.Account.ID, PHPSettingsInput{ExpectedRevision: got.Revision, Reason: "x"}, "test operator")
	if err != nil || cleared.Revision != got.Revision+1 || recordFor(t, s, r.Account.ID).PHPSettings != "" {
		t.Fatalf("clear: %v %+v", err, cleared)
	}
	if _, err := c.PHPSettings(ctx, strings.Repeat("b", 32)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no such account: %v", err)
	}
}

func TestPHPSettingsClientChecksBeforeSending(t *testing.T) {
	c := NewClient("").(PHPSettingsService)
	id := strings.Repeat("a", 32)
	ctx := context.Background()
	good := PHPSettingsInput{Settings: []PHPSettingInput{{Name: "memory_limit", Value: "256M"}}, ExpectedRevision: 2, Reason: "x"}
	if _, err := c.SetPHPSettings(ctx, id, good, "test operator"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unconfigured client: %v", err)
	}
	if _, err := c.PHPSettings(ctx, id); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unconfigured read: %v", err)
	}
	if _, err := c.PHPSettings(ctx, "x"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("read with a bad id: %v", err)
	}
	for name, tc := range map[string]struct {
		id string
		in PHPSettingsInput
	}{
		"bad id":          {"x", good},
		"no revision":     {id, PHPSettingsInput{Settings: good.Settings, Reason: "x"}},
		"no reason":       {id, PHPSettingsInput{Settings: good.Settings, ExpectedRevision: 2}},
		"an unknown name": {id, PHPSettingsInput{Settings: []PHPSettingInput{{Name: "open_basedir", Value: "1M"}}, ExpectedRevision: 2, Reason: "x"}},
		"a bad value":     {id, PHPSettingsInput{Settings: []PHPSettingInput{{Name: "memory_limit", Value: "-1"}}, ExpectedRevision: 2, Reason: "x"}},
		"above any plan":  {id, PHPSettingsInput{Settings: []PHPSettingInput{{Name: "memory_limit", Value: "65537M"}}, ExpectedRevision: 2, Reason: "x"}},
	} {
		if _, err := c.SetPHPSettings(ctx, tc.id, tc.in, "test operator"); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The client refuses an answer that is not a view of the account asked.
	view := PHPSettingsView{AccountID: id, Revision: 3, MemoryMiB: 512, Moved: []olsweb.PHPSetting{}, Panel: []olsweb.PHPSetting{{Name: "memory_limit", Value: "256M"}}}
	if !validPHPSettingsView(view, id) {
		t.Fatal("a good view is refused")
	}
	for name, edit := range map[string]func(*PHPSettingsView){
		"another account": func(v *PHPSettingsView) { v.AccountID = strings.Repeat("b", 32) },
		"no revision":     func(v *PHPSettingsView) { v.Revision = 0 },
		"no memory":       func(v *PHPSettingsView) { v.MemoryMiB = 0 },
		"no moved list":   func(v *PHPSettingsView) { v.Moved = nil },
		"a locked panel": func(v *PHPSettingsView) {
			v.Panel = []olsweb.PHPSetting{{Name: "memory_limit", Value: "256M", Admin: true}}
		},
		"a lower case":     func(v *PHPSettingsView) { v.Panel = []olsweb.PHPSetting{{Name: "memory_limit", Value: "256m"}} },
		"a moved injected": func(v *PHPSettingsView) { v.Moved = []olsweb.PHPSetting{{Name: "open_basedir", Value: "/"}} },
	} {
		v := view
		edit(&v)
		if validPHPSettingsView(v, id) {
			t.Errorf("%s: accepted", name)
		}
	}
}

// TestPHPSettingOver: sizes compare as bytes whatever their unit, times and
// counts as numbers, and what cannot be compared is over.
func TestPHPSettingOver(t *testing.T) {
	for _, c := range []struct {
		name, value, limit string
		over               bool
	}{
		{"memory_limit", "1G", "1024M", false},
		{"memory_limit", "1025M", "1G", true},
		{"upload_max_filesize", "9M", "64M", false},
		{"upload_max_filesize", "65m", "64M", true},
		{"post_max_size", "2048K", "2M", false},
		{"max_execution_time", "90", "300", false},
		{"max_execution_time", "301", "300", true},
		{"max_input_vars", "5000", "5000", false},
		{"memory_limit", "-1", "64M", true},
		{"memory_limit", "32M", "", true},
		{"max_execution_time", "0", "300", true},
		{"max_input_time", "10", "", true},
		{"open_basedir", "1", "2", true},
	} {
		if got := PHPSettingOver(c.name, c.value, c.limit); got != c.over {
			t.Errorf("%s %s over %s: %t", c.name, c.value, c.limit, got)
		}
	}
}
