package hostaccounts

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// How a cron job's last run ended (README, Scheduled jobs). crond 1.5.7
// keeps no exit status: its log has a line when a job starts and one when it
// ends, and do_command.c only debug-prints the status. So each crontab line
// has the job's own shell, as the website's user, run the command and write
// two small files in the home, and the broker reads them when the job list
// is read:
//
//	~/.sifruno-cron/<name>.run  "<pid> <start>\n" while a run goes on, "0\n" after
//	~/.sifruno-cron/<name>.end  "<start> <end> <code>", for a code other than 0
//	                            a new line and the end of the output, a NUL
//
// Each is written over in place, never appended to: what follows the first
// new line of the one and the NUL of the other is an older, longer record.

// cronRunsFolder is the records' folder in the home. Backups and exports
// leave it out.
const cronRunsFolder = ".sifruno-cron"

// cronRunPath is cron_run.sh as the crontab lines run it, beside the
// broker's own program. An update leaves it. An uninstall takes it, and so
// does going back to a release that has none, since sifruno-rollback puts the
// whole folder of that release in place: the jobs then run without it, until a
// broker that knows it starts.
const cronRunPath = "/usr/local/lib/sifruno/bin/cron-run.sh"

//go:embed cron_run.sh
var cronRunScript []byte

// A line sets the command, and its shell becomes cron_run.sh, with the
// record's name as its argument and the command in its environment: one
// process has the command in its arguments while the job runs, the command's
// own shell, as under crond. Where that file is gone the line's shell becomes
// the command itself. The line holds no "%", which crond would change, and it
// is short: crond logs it twice for each run.
const (
	cronLineCommand = "c='"
	cronLineRun     = "';[ -r " + cronRunPath + ` ]&&c="$c" exec /bin/sh ` + cronRunPath + " "
	cronLineEnd     = `;exec /bin/sh -c "$c"`
	cronQuote       = `'\''`
)

// maxCrontabBytes bounds the file renderCrontab makes of an admitted set: at
// worst every byte of the jobs is a quote, which takes four. One line stays
// far below cronie's MAX_COMMAND, 128 KiB (macros.h).
const maxCrontabBytes = len(cronFileHeader) + len(cronQuote)*maxCronLines + MaxCronJobs*(len(cronLineCommand)+len(cronLineRun)+cronNameLength+len(cronLineEnd))

const cronNameLength = 16

// cronRecordName names a job's record by what the job is, so that it stays
// the job's when others are added or removed. Two equal jobs share one.
func cronRecordName(j CronJob) string {
	sum := sha256.Sum256(cronLines([]CronJob{j}))
	return hex.EncodeToString(sum[:])[:cronNameLength]
}

func recordedCommand(j CronJob) string {
	return cronLineCommand + strings.ReplaceAll(j.Command, "'", cronQuote) + cronLineRun + cronRecordName(j) + cronLineEnd
}

// plainCrontab gives the lines recordedCommand made their job's own command
// again and leaves every other line: what a move reads from a server that
// runs Sifruno too.
func plainCrontab(crontab []byte) []byte {
	lines := strings.Split(string(crontab), "\n")
	for i, line := range lines {
		at := strings.LastIndex(line, cronLineRun)
		if at < 0 {
			continue
		}
		rest := line[:at]
		fields := strings.SplitN(rest, " ", 6)
		if len(fields) != 6 {
			continue
		}
		quoted, ok := strings.CutPrefix(fields[5], cronLineCommand)
		if !ok {
			continue
		}
		job := CronJob{Schedule: strings.Join(fields[:5], " "), Command: strings.ReplaceAll(quoted, cronQuote, "'")}
		if job.Schedule+" "+recordedCommand(job) == line {
			lines[i] = job.Schedule + " " + job.Command
		}
	}
	return []byte(strings.Join(lines, "\n"))
}

// How a run ended.
const (
	CronWorked  = "worked"  // exit code 0
	CronFailed  = "failed"  // any other exit code; 128 and the signal's number when one ended it
	CronStopped = "stopped" // ended before it could say: a restart, a suspend, a limit
)

// CronRun is one run of a job that is over.
type CronRun struct {
	Result   string `json:"result"`
	Started  string `json:"started"`
	Ended    string `json:"ended,omitempty"` // not known for a stopped one
	ExitCode int    `json:"exit_code"`
	// Output is the end of what a failed run printed, as plain text.
	Output string `json:"output,omitempty"`
	// ByHand is true for a run that Run now started. Who presses it watches
	// how it goes, so no email follows (internal/cronmail).
	ByHand bool `json:"by_hand,omitempty"`
}

// maxCronOutput and maxCronOutputLines bound a run's output; cron_run.sh
// keeps as many bytes. maxCronRecord is what the broker reads of a file.
const (
	maxCronOutput      = 2000
	maxCronOutputLines = 20
	maxCronRecord      = 4096
)

// cronRecord is a job's two files as they were read, each at most
// maxCronRecord bytes, and whether the process the first names runs.
type cronRecord struct {
	Mark, End []byte
	Alive     bool
}

var (
	cronMarkLine = regexp.MustCompile(`^([0-9]{1,10}) ([0-9]{1,10})\n`)
	cronEndLine  = regexp.MustCompile(`^([0-9]{1,10}) ([0-9]{1,10}) ([0-9]{1,3})(?:\n|$)`)
)

// cronMark reads the mark of a run that has not ended.
func cronMark(b []byte) (pid int, started int64, ok bool) {
	m := cronMarkLine.FindSubmatch(b)
	if m == nil {
		return 0, 0, false
	}
	pid, e := strconv.Atoi(string(m[1]))
	started, e2 := strconv.ParseInt(string(m[2]), 10, 64)
	return pid, started, e == nil && e2 == nil && pid > 1 && started > 0
}

// cronEnd reads the record of a run that ended.
func cronEnd(b []byte) (started, ended int64, code int, output string, ok bool) {
	b, _, whole := bytes.Cut(b, []byte{0})
	m := cronEndLine.FindSubmatch(b)
	if !whole || m == nil {
		return 0, 0, 0, "", false
	}
	started, e := strconv.ParseInt(string(m[1]), 10, 64)
	ended, e2 := strconv.ParseInt(string(m[2]), 10, 64)
	code, e3 := strconv.Atoi(string(m[3]))
	if e != nil || e2 != nil || e3 != nil || started <= 0 || code > 255 {
		return 0, 0, 0, "", false
	}
	return started, ended, code, string(b[len(m[0]):]), true
}

// cronRunOf says what a record holds. The account's user can write anything
// there, so a record is taken whole or not at all, and a time that is still
// to come is no record. since is when this server could keep records last
// began (CronRecords): what ended before it may not be the last run, because
// later ones may have gone by unrecorded.
func cronRunOf(r cronRecord, since int64, now time.Time) (last *CronRun, runningSince string) {
	clock := func(t int64) string { return time.Unix(t, 0).In(now.Location()).Format(time.RFC3339) }
	// A minute for a clock that was set back.
	latest := now.Add(time.Minute).Unix()
	started, ended, code, output, over := cronEnd(r.End)
	if over = over && started <= latest && ended <= latest && ended >= since; over {
		last = &CronRun{Result: CronWorked, Started: clock(started), Ended: clock(ended), ExitCode: code}
		if code != 0 {
			last.Result, last.Output = CronFailed, cronOutput(output)
		}
	}
	_, mark, marked := cronMark(r.Mark)
	// The same start in both: that run ended, and its mark is still to go.
	if !marked || mark > latest || over && mark <= started {
		return last, ""
	}
	if r.Alive {
		return last, clock(mark)
	}
	if mark < since {
		return last, ""
	}
	return &CronRun{Result: CronStopped, Started: clock(mark)}, ""
}

// cronOutput is the output as the panel may show it: text, whole lines where
// its start was cut, without control characters (a terminal's colours) and
// without the marks that turn the direction of what follows.
func cronOutput(s string) string {
	if len(s) > maxCronOutput {
		s = s[len(s)-maxCronOutput:]
	}
	if len(s) == maxCronOutput {
		if _, rest, ok := strings.Cut(s, "\n"); ok && rest != "" {
			s = rest
		}
		for len(s) > 0 && !utf8.RuneStart(s[0]) {
			s = s[1:]
		}
	}
	s = strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "\uFFFD"))
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	return strings.Join(lines[max(0, len(lines)-maxCronOutputLines):], "\n")
}
