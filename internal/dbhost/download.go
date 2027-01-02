package dbhost

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// A copy of one database for its owner to download. mariadb-dump runs as the
// panel's own user and signs in as a temporary database user that may read
// that one database and nothing else, so neither the panel's database admin
// nor a website's own user and password take part. The dump goes straight to
// the writer: no file of it stays on the server.

// DumpUserPrefix starts every temporary download user's name. Like
// SignonUserPrefix it holds capitals, so no hosting account can own one.
const DumpUserPrefix = "SifrunoDump_"

var dumpUserPattern = regexp.MustCompile(`^SifrunoDump_[a-f0-9]{20}$`)

// DumpPrivileges are what a temporary download user gets on the database:
// enough to read its tables, views, triggers and events. None of them can
// write a row. Only mariadb-dump ever holds the login.
var DumpPrivileges = []string{"SELECT", "SHOW VIEW", "TRIGGER", "EVENT"}

// dumpDropWait is how long the temporary user's removal may take after the
// download has ended, whatever ended it.
const dumpDropWait = 15 * time.Second

// Dumper writes one database as SQL, signed in as user.
type Dumper interface {
	Dump(ctx context.Context, user, password, database string, leaveOut []string, w io.Writer) error
}

// CLIDumper runs mariadb-dump against the local server's socket.
type CLIDumper struct {
	Socket string
	Bin    string // default "/usr/bin/mariadb-dump"
}

// dumpConfig is the option file mariadb-dump reads its login from.
func dumpConfig(socket, user, password string) string {
	return "[client]\nprotocol=socket\nsocket=\"" + socket + "\"\nuser=" + user + "\npassword=" + password + "\n"
}

// dumpArgs dumps one database from one consistent view of its InnoDB tables,
// without locking the website out. The login comes on file descriptor 3 and
// never stands in an argument, in the environment or in a file.
func dumpArgs(database string, leaveOut []string) []string {
	args := []string{"--defaults-file=/dev/fd/3", "--single-transaction", "--quick", "--triggers", "--routines", "--events",
		"--hex-blob", "--no-tablespaces", "--default-character-set=utf8mb4", "--max-statement-time=0"}
	for _, view := range leaveOut {
		args = append(args, "--ignore-table="+database+"."+view)
	}
	return append(args, "--", database)
}

// Dump runs mariadb-dump to its end. An error means the SQL in w is not
// whole.
func (d CLIDumper) Dump(ctx context.Context, user, password, database string, leaveOut []string, w io.Writer) error {
	if strings.ContainsAny(d.Socket, "\"\\\x00\n\r") {
		return errors.New("the database server's socket has a name mariadb-dump cannot be given")
	}
	bin := d.Bin
	if bin == "" {
		bin = "/usr/bin/mariadb-dump"
	}
	r, config, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	// The text is far smaller than a pipe holds, so this does not wait for
	// a reader.
	_, err = io.WriteString(config, dumpConfig(d.Socket, user, password))
	if err = errors.Join(err, config.Close()); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, bin, dumpArgs(database, leaveOut)...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8"}
	cmd.ExtraFiles = []*os.File{r}
	cmd.Stdout = w
	said := &firstBytes{max: 4096}
	cmd.Stderr = said
	cmd.WaitDelay = 10 * time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if text := strings.TrimSpace(said.String()); text != "" {
			return fmt.Errorf("mariadb-dump: %w: %s", err, text)
		}
		return fmt.Errorf("mariadb-dump: %w", err)
	}
	return nil
}

// firstBytes keeps the start of what is written to it and drops the rest.
type firstBytes struct {
	bytes.Buffer
	max int
}

func (f *firstBytes) Write(p []byte) (int, error) {
	if room := f.max - f.Len(); room > 0 {
		f.Buffer.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

// dumpUsers are the temporary users of the downloads that run now.
type dumpUsers struct {
	mu    sync.Mutex
	names map[string]bool
}

func (d *dumpUsers) set(name string, running bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !running {
		delete(d.names, name)
		return
	}
	if d.names == nil {
		d.names = map[string]bool{}
	}
	d.names[name] = true
}

func (d *dumpUsers) has(name string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.names[name]
}

const sqlDumpUsers = `SELECT User FROM mysql.user WHERE Host='localhost' AND User LIKE 'SifrunoDump\\_%' ORDER BY User`

// sqlCreateDumpUser makes the temporary user. A stored routine's text stands
// in mysql.proc and no privilege on the database alone reads it there, so
// the user may read that table too; mariadb-dump asks it for the one
// database's routines.
func sqlCreateDumpUser(user, host, password, database string) string {
	return strings.Join([]string{
		sqlCreateUserStrict(user, host, password) + capClause(2),
		sqlGrant(database, user, host, DumpPrivileges),
		"GRANT SELECT ON mysql.proc TO " + quoteString(user) + "@" + quoteString(host),
	}, ";\n")
}

// sqlViews lists the database's views. The names come as hexadecimal, so
// none can break the answer's lines.
func sqlViews(database string) string {
	return "SELECT HEX(TABLE_NAME) FROM information_schema.VIEWS WHERE TABLE_SCHEMA=" + quoteString(database) + " ORDER BY TABLE_NAME"
}

// sqlCheckView asks whether a view can be read. MariaDB opens what the view
// names and reads no rows.
func sqlCheckView(database, view string) string {
	return "CHECK TABLE " + quoteIdent(database) + "." + quoteIdent(view)
}

// BrokenViews names the views of the owner's database that the database
// server itself cannot read, such as one whose table was deleted. One of
// them would end the whole dump, so a download leaves them out.
func (s *LocalService) BrokenViews(ctx context.Context, owner, name string) ([]string, error) {
	if err := s.mayDump(ctx, owner, name); err != nil {
		return nil, err
	}
	rows, err := s.Run.Run(ctx, sqlViews(name))
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, row := range rows {
		b, err := hex.DecodeString(row)
		if err != nil {
			return nil, errors.New("the database server's list of views could not be read")
		}
		answer, err := s.Run.Run(ctx, sqlCheckView(name, string(b)))
		if err != nil {
			return nil, err
		}
		if len(answer) == 0 || !strings.HasSuffix(answer[len(answer)-1], "\tstatus\tOK") {
			out = append(out, string(b))
		}
	}
	return out, nil
}

func (s *LocalService) mayDump(ctx context.Context, owner, name string) error {
	if owner == "" {
		return errors.New("a download needs the owner of the database")
	}
	if err := ValidateIdentifier("database", name, MaxDatabaseLen); err != nil {
		return err
	}
	if err := s.ownCheck("database", owner, name); err != nil {
		return err
	}
	_, err := s.Probe(ctx)
	return err
}

// DumpDatabase writes the owner's database to w as SQL. An error means what w
// has is not whole. The temporary user is dropped before it returns.
func (s *LocalService) DumpDatabase(ctx context.Context, owner, name string, w io.Writer) (err error) {
	if s.Dumper == nil {
		return ErrUnavailable
	}
	leaveOut, err := s.BrokenViews(ctx, owner, name)
	if err != nil {
		return err
	}
	// What an earlier panel left behind goes first; a server that refuses
	// this refuses the next step too, with its reason.
	_ = s.SweepDumpUsers(ctx)
	var b [26]byte
	if _, err := rand.Read(b[:]); err != nil {
		return err
	}
	user, password := DumpUserPrefix+hex.EncodeToString(b[:10]), hex.EncodeToString(b[10:])
	s.dumps.set(user, true)
	defer s.dumps.set(user, false)
	defer func() {
		end, cancel := context.WithTimeout(context.WithoutCancel(ctx), dumpDropWait)
		defer cancel()
		// A user that stays is tried again by the next sweep. The dump
		// itself is whole or not whatever becomes of it.
		_ = s.dropDumpUser(end, user)
		if err != nil {
			err = withoutSecret(err, password)
		}
	}()
	if _, err := s.Run.Run(ctx, sqlCreateDumpUser(user, s.host(), password, name)); err != nil {
		return err
	}
	return s.Dumper.Dump(ctx, user, password, name, leaveOut, w)
}

// withoutSecret is err with the password taken out of its text: a refused
// statement can come back in the server's answer.
func withoutSecret(err error, password string) error {
	if !strings.Contains(err.Error(), password) {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), password, "[secret]"))
}

func (s *LocalService) dropDumpUser(ctx context.Context, name string) error {
	_, err := s.Run.Run(ctx, sqlDropUser(name, s.host())+";\n"+sqlEndSessions(name, s.host()))
	return err
}

// SweepDumpUsers drops the temporary download users that no running download
// has: a panel that was stopped in the middle of one leaves its user behind.
func (s *LocalService) SweepDumpUsers(ctx context.Context) error {
	if _, err := s.Probe(ctx); err != nil {
		return err
	}
	rows, err := s.Run.Run(ctx, sqlDumpUsers)
	if err != nil {
		return err
	}
	var errs []error
	for _, name := range rows {
		if !dumpUserPattern.MatchString(name) || s.dumps.has(name) {
			continue
		}
		if err := s.dropDumpUser(ctx, name); err != nil {
			errs = append(errs, fmt.Errorf("drop %s: %w", name, err))
		}
	}
	return errors.Join(errs...)
}
