package hostaccounts

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	bolt "go.etcd.io/bbolt"
)

// Services (README, Services). The panel's admin sees the services the
// websites run on, starts one of them again, and reads the end of its log.
// Which services there are is the fixed list below: a request names one by
// its word here, never a systemd unit, a path or a program. Starting one
// again is `systemctl restart` of that one unit. Each restart is journaled
// in its own bucket (who, which service, why, how it ended); it changes no
// account, so it is in no account's history.

// hostService is one service of the fixed list.
type hostService struct {
	id   string
	unit string
	// restart says that the panel may start it again. SSH, the panel and
	// this broker are only looked at: a failed SSH start locks the admin
	// out, and the other two answer the request.
	restart bool
	// file is the log the program writes itself; its journal has only what
	// it says as it starts. "" reads the journal.
	file string
	// journal is the name its rows in the journal have, where unit is
	// another name of it: journalctl, unlike systemctl, looks for the name
	// it was given.
	journal string
	// fields says that the journal's rows carry what they are about (who a
	// message was from, why it was refused) in fields of their own, as
	// Stalwart's do.
	fields bool
}

// serverLog names the whole server's journal: only what is a warning or
// worse, from every program. It is a log, not a service.
const serverLog = "server"

// hostServices is every service, in the order the panel lists them.
var hostServices = []hostService{
	{id: "web", unit: "lsws.service", restart: true, file: "/usr/local/lsws/logs/error.log", journal: "lshttpd.service"},
	{id: "database", unit: "mariadb.service", restart: true, file: "/var/log/mariadb/mariadb.log"},
	{id: "email", unit: "stalwart.service", restart: true, fields: true},
	{id: "dns", unit: "pdns.service", restart: true},
	{id: "cron", unit: "crond.service", restart: true},
	{id: "ssh", unit: "sshd.service"},
	{id: "panel", unit: "sifruno.service"},
	{id: "helper", unit: "sifruno-broker.service"},
}

const (
	// serviceRestartTimeout bounds one restart: Stalwart gets two minutes to
	// stop (its unit), and MariaDB writes out what it holds. systemd goes on
	// with a restart whose systemctl was cut short.
	serviceRestartTimeout = 3 * time.Minute
	// serviceReadTimeout bounds the reading of the states or of a log.
	serviceReadTimeout = 20 * time.Second
	// maxServiceLogLines is how many lines of a log are answered, and
	// maxServiceLogText how long one may be.
	maxServiceLogLines = 300
	maxServiceLogText  = 2000
	// maxServiceEvents bounds the journal; the oldest rows go first.
	maxServiceEvents    = 64
	recentServiceEvents = 16
)

// HostService is one service as it is now. State is "running", "starting",
// "stopping", "stopped" or "failed" (it ended by itself; systemd may start
// it again and again). Since is when it last became running.
type HostService struct {
	ID      string    `json:"id"`
	Unit    string    `json:"unit"`
	State   string    `json:"state"`
	Since   time.Time `json:"since,omitzero"`
	Restart bool      `json:"restart"`
}

// HostServices is every service of the list that this server has, and the
// newest rows of the restarts' journal, oldest first.
type HostServices struct {
	Items  []HostService  `json:"items"`
	Recent []ServiceEvent `json:"recent"`
}

// ServiceEvent is one journal row: "requested" before the restart, then
// "restarted", or "failed" with what systemd said.
type ServiceEvent struct {
	Sequence    uint64    `json:"sequence"`
	OperationID string    `json:"operation_id"`
	Service     string    `json:"service"`
	Status      string    `json:"status"`
	Actor       string    `json:"actor"`
	Reason      string    `json:"reason"`
	Detail      string    `json:"detail,omitempty"`
	RecordedAt  time.Time `json:"recorded_at"`
}

// RestartServiceInput starts one service again. EvenIfBusy does it although
// work that needs the service runs (ServiceBusyError), which then fails.
type RestartServiceInput struct {
	Service    string `json:"service"`
	EvenIfBusy bool   `json:"even_if_busy"`
	Reason     string `json:"reason"`
}

// ServiceLog is the end of one service's log, oldest line first. More says
// that the log has older lines than these.
type ServiceLog struct {
	Service  string           `json:"service"`
	Problems bool             `json:"problems"`
	More     bool             `json:"more"`
	Lines    []ServiceLogLine `json:"lines"`
}

// ServiceLogLine is one line. Level is "error", "warning" or "" for
// anything less; Program is who wrote it, where the journal says.
type ServiceLogLine struct {
	At      time.Time `json:"at,omitzero"`
	Level   string    `json:"level,omitempty"`
	Program string    `json:"program,omitempty"`
	Text    string    `json:"text"`
}

// ServiceBusyError is a restart that was not made because of other work. By
// is "update" (an update of Sifruno, which starts services itself) or
// "restart" (another restart), which nothing overrides, or "backup",
// "website", "email", "mail_copy" or "dns", which EvenIfBusy does.
type ServiceBusyError struct{ By string }

func (e *ServiceBusyError) Error() string { return "service not restarted: busy with " + e.By }

// Overridable says whether EvenIfBusy makes the restart all the same.
func (e *ServiceBusyError) Overridable() bool { return e.By != "update" && e.By != "restart" }

func validServiceBusy(by string) bool {
	return slices.Contains([]string{"update", "restart", "backup", "website", "email", "mail_copy", "dns"}, by)
}

// ServiceRestartError is a restart that failed. Step is "config" (the web
// server's settings have an error, so it was left running as it is),
// "restart" (systemd could not start it again), "after" (it started, and
// stopped within seconds) or "kept" (the web server goes on with the process
// it had). Detail is printable ASCII.
type ServiceRestartError struct{ Step, Detail string }

func (e *ServiceRestartError) Error() string {
	return "service restart failed at " + e.Step + ": " + e.Detail
}

func validServiceStep(step string) bool {
	return step == "config" || step == "restart" || step == "after" || step == "kept"
}

// HostServicesService is the broker's services surface.
type HostServicesService interface {
	HostServices(ctx context.Context) (HostServices, error)
	RestartService(ctx context.Context, in RestartServiceInput, actor string) (HostServices, error)
	ServiceLog(ctx context.Context, service string, problems bool) (ServiceLog, error)
}

// unitState is what systemd says of one unit.
type unitState struct {
	id      string // its own name, where the list names an alias (lsws)
	present bool
	state   string
	since   time.Time
	pid     int // its main process, while it runs
}

// servicesSystem is the Linux side of services; tests use a fake. Each
// takes a service of the fixed list.
type servicesSystem interface {
	// States reads the units of the services, one answer for each in order.
	States(ctx context.Context, services []hostService) ([]unitState, error)
	// Restart starts the service again and waits until it runs. On a
	// failure it answers a *ServiceRestartError.
	Restart(ctx context.Context, service hostService) error
	// TestWeb tests the web server's settings without touching it.
	TestWeb(ctx context.Context) error
	// Log reads the last lines of the service's log, at most one more than
	// maxServiceLogLines, oldest first.
	Log(ctx context.Context, service hostService, problems bool) ([]ServiceLogLine, error)
}

var serviceBucket = []byte("hostbroker-services-v1")

func findHostService(id string) (hostService, bool) {
	i := slices.IndexFunc(hostServices, func(s hostService) bool { return s.id == id })
	if i < 0 {
		return hostService{}, false
	}
	return hostServices[i], true
}

func validRestartService(in RestartServiceInput, actor string) bool {
	spec, ok := findHostService(in.Service)
	return ok && spec.restart && validText(in.Reason, 500) && validText(actor, 120)
}

func validServiceLog(service string, problems bool) bool {
	if service == serverLog {
		return problems
	}
	_, ok := findHostService(service)
	return ok
}

// serviceState puts systemd's ActiveState and SubState into the words of
// HostService. A service that ended by itself and waits for systemd to start
// it once more is down, not starting: one that cannot start stays so.
func serviceState(active, sub string) (string, bool) {
	switch active {
	case "active", "reloading", "refreshing":
		return "running", true
	case "activating":
		if sub == "auto-restart" || sub == "auto-restart-queued" {
			return "failed", true
		}
		return "starting", true
	case "deactivating":
		return "stopping", true
	case "inactive":
		return "stopped", true
	case "failed":
		return "failed", true
	}
	return "", false
}

// serviceLine makes a line fit to show: valid UTF-8, no control character,
// at most maxServiceLogText bytes. What it says stays as it was written.
func serviceLine(line ServiceLogLine) ServiceLogLine {
	clean := func(s string, limit int) string {
		s = strings.Map(func(r rune) rune {
			switch {
			case r == '\t' || r == '\n':
				return ' '
			case r < 0x20 || r == 0x7f || r >= 0x80 && r < 0xa0:
				return -1
			}
			return r
		}, strings.ToValidUTF8(s, "\uFFFD"))
		if len(s) <= limit {
			return s
		}
		s = s[:limit-len("…")]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
		return s + "…"
	}
	line.Text, line.Program = clean(line.Text, maxServiceLogText), clean(line.Program, 64)
	return line
}

// validHostServices and validServiceLogAnswer check what the broker says
// before the panel uses it.
func validHostServices(r HostServices) bool {
	if r.Items == nil || r.Recent == nil || len(r.Items) > len(hostServices) || len(r.Recent) > recentServiceEvents {
		return false
	}
	seen := map[string]bool{}
	for _, item := range r.Items {
		spec, ok := findHostService(item.ID)
		if !ok || seen[item.ID] || item.Restart != spec.restart || !validUnitName(item.Unit) ||
			!slices.Contains([]string{"running", "starting", "stopping", "stopped", "failed"}, item.State) {
			return false
		}
		seen[item.ID] = true
	}
	return !slices.ContainsFunc(r.Recent, func(e ServiceEvent) bool { return !e.valid() })
}

func validServiceLogAnswer(l ServiceLog, service string, problems bool) bool {
	return l.Service == service && l.Problems == problems && l.Lines != nil && len(l.Lines) <= maxServiceLogLines &&
		!slices.ContainsFunc(l.Lines, func(line ServiceLogLine) bool {
			return line != serviceLine(line) || line.Level != "" && line.Level != "error" && line.Level != "warning"
		})
}

// validUnitName is a systemd service's name as the list or systemd gives it.
func validUnitName(name string) bool {
	base, ok := strings.CutSuffix(name, ".service")
	return ok && base != "" && len(name) <= 128 && !strings.ContainsFunc(base, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' || r == '@')
	})
}

func (e ServiceEvent) valid() bool {
	_, known := findHostService(e.Service)
	return e.Sequence > 0 && idPattern.MatchString(e.OperationID) && known &&
		(e.Status == "requested" || e.Status == "restarted" || e.Status == "failed") && validText(e.Actor, 120) && validText(e.Reason, 500) &&
		len(e.Detail) <= maxPHPDetail && !e.RecordedAt.IsZero()
}

// serviceEvents reads the journal, oldest first. A row that does not read
// back as one the broker wrote is ErrUnavailable. Rows are keyed as the PHP
// journal's are (phpKey: the sequence, 8 bytes big-endian).
func (s *store) serviceEvents() ([]ServiceEvent, error) {
	out := []ServiceEvent{}
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(serviceBucket)
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			var e ServiceEvent
			d := json.NewDecoder(bytes.NewReader(v))
			d.DisallowUnknownFields()
			if len(out) >= maxServiceEvents+1 || d.Decode(&e) != nil || !e.valid() || !bytes.Equal(k, phpKey(e.Sequence)) {
				return ErrUnavailable
			}
			out = append(out, e)
			return nil
		})
	})
	return out, err
}

// appendServiceEvent journals one row after the newest, and drops the
// oldest rows past maxServiceEvents, in one transaction.
func (s *store) appendServiceEvent(e ServiceEvent) error {
	e.RecordedAt = time.Now().UTC()
	e.Detail = installDetail([]byte(e.Detail))
	return s.db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(serviceBucket)
		if err != nil {
			return err
		}
		e.Sequence = 1
		if k, _ := b.Cursor().Last(); k != nil {
			if len(k) != 8 {
				return ErrUnavailable
			}
			e.Sequence = binary.BigEndian.Uint64(k) + 1
		}
		if !e.valid() {
			return ErrInvalid
		}
		raw, err := json.Marshal(e)
		if err != nil {
			return err
		}
		if err = b.Put(phpKey(e.Sequence), raw); err != nil {
			return err
		}
		var keys [][]byte
		c := b.Cursor()
		for k, _ := c.First(); k != nil; k, _ = c.Next() {
			keys = append(keys, slices.Clone(k))
		}
		for len(keys) > maxServiceEvents {
			if b.Delete(keys[0]) != nil {
				return ErrUnavailable
			}
			keys = keys[1:]
		}
		return nil
	})
}

// hostServicesNow reads every service of the list that this server has.
func (s *store) hostServicesNow(ctx context.Context) (HostServices, error) {
	if ctx == nil {
		return HostServices{}, ErrInvalid
	}
	if s.services == nil {
		return HostServices{}, ErrUnavailable
	}
	recent, err := s.serviceEvents()
	if err != nil {
		return HostServices{}, err
	}
	if len(recent) > recentServiceEvents {
		recent = recent[len(recent)-recentServiceEvents:]
	}
	reading, cancel := context.WithTimeout(ctx, serviceReadTimeout)
	defer cancel()
	states, err := s.services.States(reading, hostServices)
	if err != nil || len(states) != len(hostServices) {
		return HostServices{}, ErrUnavailable
	}
	out := HostServices{Items: []HostService{}, Recent: recent}
	for i, spec := range hostServices {
		if states[i].present {
			out.Items = append(out.Items, HostService{ID: spec.id, Unit: states[i].id, State: states[i].state, Since: states[i].since, Restart: spec.restart})
		}
	}
	return out, nil
}

// serviceLog reads the end of one service's log, or with "server" what
// went wrong on the whole server.
func (s *store) serviceLog(ctx context.Context, service string, problems bool) (ServiceLog, error) {
	if ctx == nil || !validServiceLog(service, problems) {
		return ServiceLog{}, ErrInvalid
	}
	if s.services == nil {
		return ServiceLog{}, ErrUnavailable
	}
	spec, _ := findHostService(service) // the server's journal has no unit
	reading, cancel := context.WithTimeout(ctx, serviceReadTimeout)
	defer cancel()
	lines, err := s.services.Log(reading, spec, problems)
	if err != nil {
		return ServiceLog{}, err
	}
	out := ServiceLog{Service: service, Problems: problems, Lines: make([]ServiceLogLine, 0, len(lines))}
	if over := len(lines) - maxServiceLogLines; over > 0 {
		lines, out.More = lines[over:], true
	}
	for _, line := range lines {
		out.Lines = append(out.Lines, serviceLine(line))
	}
	return out, nil
}

// holdForRestart takes what the service's own work in this broker runs
// under, so that none starts while it is away, and answers how to give it
// back. Work that runs is a *ServiceBusyError, or with anyway is left to
// fail. Nothing here waits, but for the web server: changes of its settings
// are made under mu and are short.
func (s *store) holdForRestart(service string, anyway bool) (release func(), err error) {
	nothing := func() {}
	busy := func(by string) (func(), error) {
		if anyway {
			return nothing, nil
		}
		return nil, &ServiceBusyError{By: by}
	}
	switch service {
	case "web":
		s.mu.Lock()
		return s.mu.Unlock, nil
	case "database":
		if !s.backupMu.TryLock() {
			return busy("backup")
		}
		s.mu.Lock()
		working := len(s.installing) > 0
		s.mu.Unlock()
		if working && !anyway {
			s.backupMu.Unlock()
			return busy("website")
		}
		return s.backupMu.Unlock, nil
	case "email":
		if s.copies.running() != nil && !anyway {
			return busy("mail_copy")
		}
		if !s.emailMu.TryLock() {
			return busy("email")
		}
		return s.emailMu.Unlock, nil
	case "dns":
		if !s.dnsMu.TryLock() {
			return busy("dns")
		}
		return s.dnsMu.Unlock, nil
	}
	return nothing, nil
}

// restartService starts one service of the list again. The request is
// journaled before systemctl runs, and its end after. It does not follow the
// caller's context, so a client that gives up does not leave the journal
// without its result.
func (s *store) restartService(ctx context.Context, in RestartServiceInput, actor string) (HostServices, error) {
	if ctx == nil || !validRestartService(in, actor) {
		return HostServices{}, ErrInvalid
	}
	if s.services == nil || s.update == nil {
		return HostServices{}, ErrUnavailable
	}
	spec, _ := findHostService(in.Service)
	if !s.servicesRun.TryLock() {
		return HostServices{}, &ServiceBusyError{By: "restart"}
	}
	defer s.servicesRun.Unlock()
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), serviceRestartTimeout)
	defer cancel()
	switch updating, err := s.update.UpdateRunning(work); {
	case err != nil:
		return HostServices{}, ErrUnavailable
	case updating:
		return HostServices{}, &ServiceBusyError{By: "update"}
	}
	states, err := s.services.States(work, []hostService{spec})
	if err != nil || len(states) != 1 {
		return HostServices{}, ErrUnavailable
	}
	if !states[0].present {
		return HostServices{}, ErrNotFound
	}
	release, err := s.holdForRestart(spec.id, in.EvenIfBusy)
	if err != nil {
		return HostServices{}, err
	}
	err = s.journalRestart(work, spec, states[0].state == "running", in, actor)
	release()
	if err != nil {
		return HostServices{}, err
	}
	return s.hostServicesNow(context.WithoutCancel(ctx))
}

// journalRestart makes the restart, with its two rows in the journal. A web
// server that runs is left alone when its settings have an error: it would
// stop, and then not start.
func (s *store) journalRestart(ctx context.Context, spec hostService, running bool, in RestartServiceInput, actor string) error {
	id, err := randomID()
	if err != nil {
		return err
	}
	row := ServiceEvent{OperationID: id, Service: spec.id, Status: "requested", Actor: actor, Reason: in.Reason}
	if s.appendServiceEvent(row) != nil {
		return ErrUnavailable
	}
	if spec.id == "web" && running {
		err = s.services.TestWeb(ctx)
	}
	if err == nil {
		err = s.services.Restart(ctx, spec)
	}
	row.Status = "restarted"
	if err != nil {
		var failed *ServiceRestartError
		if !errors.As(err, &failed) {
			failed = &ServiceRestartError{Step: "restart", Detail: "systemctl could not run."}
		}
		failed.Detail = installDetail([]byte(failed.Detail))
		row.Status, row.Detail, err = "failed", failed.Detail, failed
	}
	if s.appendServiceEvent(row) != nil {
		return ErrUnavailable
	}
	return err
}
