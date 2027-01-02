package hostaccounts

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCrontabBound(t *testing.T) {
	// The longest file an admitted set can make: nothing but quotes, and as
	// many jobs as there may be.
	jobs := make([]CronJob, MaxCronJobs)
	for i := range jobs {
		jobs[i] = CronJob{Schedule: "* * * * *", Command: "c" + strings.Repeat("'", maxCronLines/MaxCronJobs-12)}
	}
	if !validCronJobs(jobs) {
		t.Fatal("fixture is not an admitted set")
	}
	content := renderCrontab(jobs)
	if len(content) > maxCrontabBytes {
		t.Fatalf("%d bytes, the bound is %d", len(content), maxCrontabBytes)
	}
	for _, line := range strings.Split(string(content), "\n") {
		if len(line) >= 128<<10 {
			t.Fatal("a line cronie would cut")
		}
	}
}

func TestCronRecordName(t *testing.T) {
	a, b := CronJob{Schedule: "0 3 * * *", Command: "true"}, CronJob{Schedule: "0 4 * * *", Command: "true"}
	if cronRecordName(a) == cronRecordName(b) || len(cronRecordName(a)) != cronNameLength || cronRecordName(a) != cronRecordName(CronJob{Schedule: "0 3 * * *", Command: "true"}) {
		t.Fatalf("%q %q", cronRecordName(a), cronRecordName(b))
	}
}

func TestPlainCrontab(t *testing.T) {
	jobs := []CronJob{{Schedule: "*/5 * * * *", Command: "php ~/wp-cron.php > /dev/null 2>&1"}, {Schedule: "0 3 * * 1-5", Command: `echo 'it'\''s' " c='x"`}, {Schedule: "0 4 * * *", Command: "''"}}
	if got, want := string(plainCrontab(renderCrontab(jobs))), cronFileHeader+string(cronLines(jobs)); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	line := strings.Split(string(renderCrontab(jobs[:1])), "\n")[2]
	// Lines the panel did not write exactly so are left as they are.
	for _, other := range []string{"", "# a note", "*/5 * * * * true", "@daily true", "MAILTO=x",
		strings.Replace(line, "cron-run.sh ", "cron-run.sh 0", 2), strings.Replace(line, "*/5", "*/6", 1), strings.Replace(line, "php", "'; id; '", 1), line + " ", "c='x" + cronLineRun + "0123456789abcdef" + cronLineEnd} {
		if got := string(plainCrontab([]byte(other + "\n"))); got != other+"\n" {
			t.Errorf("%q became %q", other, got)
		}
	}
}

func TestCronRunOf(t *testing.T) {
	zone := time.FixedZone("UTC+4", 4*3600)
	now := time.Unix(1_800_000_000, 0).In(zone)
	clock := func(s int64) string { return time.Unix(s, 0).In(zone).Format(time.RFC3339) }
	const at, done = "1799999000", "1799999010"
	worked := CronRun{Result: CronWorked, Started: clock(1799999000), Ended: clock(1799999010)}
	failed := CronRun{Result: CronFailed, Started: clock(1799999000), Ended: clock(1799999010), ExitCode: 3, Output: "no such table"}
	cases := map[string]struct {
		record  cronRecord
		last    *CronRun
		running string
	}{
		"nothing yet":                      {},
		"worked":                           {cronRecord{Mark: []byte("0\n9 1\n"), End: []byte(at + " " + done + " 0\x00old output\n\x00")}, &worked, ""},
		"failed":                           {cronRecord{Mark: []byte("0\n"), End: []byte(at + " " + done + " 3\nno such table\n\x00older and longer")}, &failed, ""},
		"ended before records were kept":   {record: cronRecord{End: []byte(at + " 1799999009 3\x00")}},
		"stopped before records were kept": {record: cronRecord{Mark: []byte("77 1799999009\n")}},
		"goes on since before":             {cronRecord{Mark: []byte("77 1799999009\n"), Alive: true}, nil, clock(1799999009)},
		"first run goes on":                {cronRecord{Mark: []byte("77 1799999500\n"), Alive: true}, nil, clock(1799999500)},
		"goes on after one":                {cronRecord{Mark: []byte("77 1799999500\n"), Alive: true, End: []byte(at + " " + done + " 3\nno such table\n\x00")}, &failed, clock(1799999500)},
		"stopped":                          {cronRecord{Mark: []byte("77 1799999500\n"), End: []byte(at + " " + done + " 0\x00")}, &CronRun{Result: CronStopped, Started: clock(1799999500)}, ""},
		"mark still to go":                 {cronRecord{Mark: []byte("77 " + at + "\n"), End: []byte(at + " " + done + " 0\x00")}, &worked, ""},
		"no output":                        {cronRecord{End: []byte(at + " " + done + " 127\x00")}, &CronRun{Result: CronFailed, Started: worked.Started, Ended: worked.Ended, ExitCode: 127}, ""},
		"half written":                     {record: cronRecord{End: []byte(at + " " + done + " 3\nno such")}},
		"time to come":                     {record: cronRecord{Mark: []byte("77 1800009999\n"), Alive: true, End: []byte(at + " 1800009999 0\x00")}},
		"start to come":                    {record: cronRecord{End: []byte("1800009999 " + done + " 0\x00")}},
		"code out of range":                {record: cronRecord{End: []byte(at + " " + done + " 256\x00")}},
		"signs and spaces":                 {record: cronRecord{Mark: []byte("-7 1799999500\n"), End: []byte(at + "  " + done + " 0\x00")}},
		"text":                             {record: cronRecord{Mark: []byte("<script>\n"), End: []byte("<script>alert(1)</script>\x00")}},
		"trailing words":                   {record: cronRecord{End: []byte(at + " " + done + " 0 root\x00")}},
		"process 1 is no mark":             {record: cronRecord{Mark: []byte("1 1799999500\n"), Alive: true}},
		"a mark that is no row":            {record: cronRecord{Mark: []byte("77 1799999500"), Alive: true}},
	}
	for name, c := range cases {
		last, running := cronRunOf(c.record, 1799999010, now)
		if running != c.running || (last == nil) != (c.last == nil) || last != nil && *last != *c.last {
			t.Errorf("%s: %+v %q", name, last, running)
		}
	}
}

func TestCronOutput(t *testing.T) {
	long := strings.Repeat("a line of output\n", 300)
	for name, c := range map[string][2]string{
		"colours and a bell":  {"\x1b[31mred\x1b[0m\a\r\n", "[31mred[0m"},
		"turned text":         {"a\u202eb\u2066c\u200f", "abc"},
		"not text":            {"a\xff\xfeb", "a\uFFFDb"},
		"tabs and unicode":    {"\tخطأ\n\nend\n\n", "\tخطأ\n\nend"},
		"last lines":          {long, strings.TrimSuffix(strings.Repeat("a line of output\n", maxCronOutputLines), "\n")},
		"cut first line":      {strings.Repeat("x", maxCronOutput-5) + "\nend\n", "end"},
		"one long line stays": {strings.Repeat("x", maxCronOutput+9), strings.Repeat("x", maxCronOutput)},
		"cut inside a letter": {"\x82\xac" + strings.Repeat("x", maxCronOutput-2), strings.Repeat("x", maxCronOutput-2)},
	} {
		if got := cronOutput(c[0]); got != c[1] {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// The job list carries the runs, on a read and after a save, and a save of
// the same list renews a crontab an earlier broker wrote.
func TestCronListCarriesTheLastRuns(t *testing.T) {
	s, f := webStore(t)
	a := createFixture(t, s)
	h := handler(s)
	call := func(method, body string) CronResult {
		t.Helper()
		req := httptest.NewRequest(method, "http://unix/v1/accounts/"+a.ID+"/cron", strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var out CronResult
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatalf("%s: %d %s", method, w.Code, w.Body)
		}
		return out
	}
	save := func(revision uint64) CronResult {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"input": map[string]any{"jobs": []CronJob{{"0 3 * * *", "worked"}, {"0 4 * * *", "failed"}, {"0 5 * * *", "new"}}, "expected_revision": revision, "reason": "Scheduled jobs changed"}, "actor": "admin"})
		return call("POST", string(b))
	}
	if out := call("GET", ""); !out.Recorded {
		t.Fatal("a website without jobs has nothing that is not recorded")
	}
	f.tools().cronRecords = map[string]cronRecord{
		cronRecordName(CronJob{"0 3 * * *", "worked"}): {End: []byte("1700000000 1700000001 0\x00")},
		cronRecordName(CronJob{"0 4 * * *", "failed"}): {End: []byte("1700000000 1700000001 1\nno disk\n\x00")},
	}
	first := save(a.Revision)
	for name, out := range map[string]CronResult{"save": first, "read": call("GET", "")} {
		if len(out.Jobs) != 3 || !out.Recorded || out.Jobs[0].LastRun == nil || out.Jobs[0].LastRun.Result != CronWorked || out.Jobs[1].LastRun == nil || out.Jobs[1].LastRun.Output != "no disk" || out.Jobs[1].LastRun.ExitCode != 1 || out.Jobs[2].LastRun != nil {
			t.Fatalf("%s: %+v", name, out)
		}
	}
	// The release before wrote the plain lines. They are told apart, and the
	// next save of the same list writes the ones that are recorded.
	jobs := []CronJob{{"0 3 * * *", "worked"}, {"0 4 * * *", "failed"}, {"0 5 * * *", "new"}}
	f.tools().crontabs[a.Username] = append([]byte(cronFileHeader), cronLines(jobs)...)
	unrecorded := func(name string, out CronResult, fault bool) {
		t.Helper()
		if out.Recorded || out.RecordFault != fault || len(out.Jobs) != 3 {
			t.Fatalf("%s: %+v", name, out)
		}
		// What a record of before says is not how the last run ended.
		for _, j := range out.Jobs {
			if j.LastRun != nil || j.RunningSince != "" {
				t.Fatalf("%s: a run is listed: %+v", name, j)
			}
		}
	}
	unrecorded("earlier crontab", call("GET", ""), false)
	again := save(first.Account.Revision)
	if !again.Recorded || again.Account.Revision == first.Account.Revision || string(f.tools().crontabs[a.Username]) != string(renderCrontab(jobs)) {
		t.Fatalf("renewed: %+v", again)
	}
	// The file the lines run is gone and cannot be written. Saving the same
	// list says so each time and changes nothing of the account.
	revision, writes, rows := again.Account.Revision, f.tools().cronWrites, len(historyRows(t, s, a.ID))
	f.tools().cronRunGone, f.tools().cronRunStuck = true, true
	unrecorded("no file", call("GET", ""), true)
	for range 3 {
		out := save(revision)
		unrecorded("save without the file", out, true)
		if out.Account.Revision != revision {
			t.Fatal("a save that gains nothing moved the revision on")
		}
	}
	// Once it can be written, the same save puts it back, still without a
	// change of the account.
	f.tools().cronRunStuck = false
	if out := save(revision); !out.Recorded || out.RecordFault || out.Account.Revision != revision || out.Jobs[1].LastRun == nil {
		t.Fatalf("file put back: %+v", out)
	}
	if f.tools().cronWrites != writes || len(historyRows(t, s, a.ID)) != rows {
		t.Fatal("a save that gains nothing was journaled")
	}
	// Since the file came back, no run was recorded.
	f.tools().cronSince = 1700000002
	if out := call("GET", ""); !out.Recorded || out.Jobs[1].LastRun != nil {
		t.Fatalf("a run of before the file came back: %+v", out)
	}
	f.tools().cronSince = 0
	// The list does not depend on the crontab directory.
	f.tools().cronRunGone, f.tools().cronDirGone = false, true
	if out := call("GET", ""); !out.Recorded || len(out.Jobs) != 3 {
		t.Fatalf("without the crontab directory: %+v", out)
	}
}
