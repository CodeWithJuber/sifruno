package dbhost

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// CLIRunner runs SQL through the mysql client over the local unix socket,
// batch mode without column names. The client — never a network DSN — is
// the transport, matching how the reference host tools talk to MariaDB.
type CLIRunner struct {
	Socket string // e.g. /var/lib/mysql/mysql.sock
	Bin    string // mysql client path; default "mysql"
	// DefaultsFile is an option file holding the panel's database admin
	// credentials (0600, controller-only), cPanel's /root/.my.cnf analogue.
	DefaultsFile string
}

func (r CLIRunner) Run(ctx context.Context, sql string) ([]string, error) {
	bin := r.Bin
	if bin == "" {
		bin = "mysql"
	}
	args := []string{"--protocol=socket", "--socket=" + r.Socket,
		"--batch", "--skip-column-names", "--raw"}
	if r.DefaultsFile != "" {
		args = append([]string{"--defaults-extra-file=" + r.DefaultsFile}, args...)
	}
	// SQL goes on stdin, never in an argument: statements carry passwords
	// (CREATE USER ... IDENTIFIED BY), and every local user can read a
	// process's arguments.
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdin = strings.NewReader(sql + ";\n")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(msg)
	}
	out := []string{}
	for _, line := range strings.Split(strings.TrimRight(stdout.String(), "\n"), "\n") {
		if line != "" {
			out = append(out, line)
		}
	}
	return out, nil
}

// LocalService implements Service against the local MariaDB via a Runner.
// All operations validate identifiers and check ownership in the registry
// before touching the server — fail-closed on both fences.
type LocalService struct {
	Run      Runner
	Registry *Registry
	// Host is the grant host; cPanel 138 grants 'localhost' by default.
	Host string
	// Dumper writes a database for its download (DumpDatabase). Nil means
	// this server makes none.
	Dumper Dumper

	dumps dumpUsers
}

func (s *LocalService) host() string {
	if s.Host == "" {
		return "localhost"
	}
	return s.Host
}

// Probe checks socket presence first (cheap fail-closed) then VERSION().
func (s *LocalService) Probe(ctx context.Context) (string, error) {
	if r, ok := s.Run.(CLIRunner); ok {
		if _, err := os.Stat(r.Socket); err != nil {
			return "", ErrUnavailable
		}
	}
	rows, err := s.Run.Run(ctx, sqlVersion)
	if err != nil || len(rows) == 0 {
		return "", ErrUnavailable
	}
	return rows[0], nil
}

// PrefixedName joins account and suffix per the 138 prefix convention.
func PrefixedName(account, suffix string) string {
	if strings.HasPrefix(suffix, account+"_") {
		return suffix
	}
	return account + "_" + suffix
}

// ownCheck asks about one kind, "database" or "user": both may have the same
// name, and owning one says nothing about the other.
func (s *LocalService) ownCheck(kind, owner, name string) error {
	o, ok := s.Registry.ownerOf(kind, name)
	if !ok {
		return errors.New("not found: " + name)
	}
	if owner != "" && o != owner {
		return errors.New("access denied: " + name + " belongs to another account")
	}
	return nil
}

// freeFor refuses a name another account holds, as a database or as a user:
// the creates that adopt what exists would hand it to the caller. Usernames
// may hold "_", so abc's d_shop is the abc_d_shop of account abc_d.
func (s *LocalService) freeFor(owner, name string) error {
	for _, kind := range []string{"database", "user"} {
		if o, ok := s.Registry.ownerOf(kind, name); ok && o != owner {
			return errors.New("access denied: " + name + " belongs to another account")
		}
	}
	return nil
}

func (s *LocalService) CreateDatabase(ctx context.Context, owner, name string) error {
	if err := ValidateIdentifier("database", name, MaxDatabaseLen); err != nil {
		return err
	}
	if err := s.freeFor(owner, name); err != nil {
		return err
	}
	if _, err := s.Probe(ctx); err != nil {
		return err
	}
	if _, err := s.Run.Run(ctx, sqlCreateDatabase(name)); err != nil {
		return err
	}
	if _, ok := s.Registry.ownerOf("database", name); ok {
		return nil // made again by its own account: its users stay recorded
	}
	return s.Registry.putDatabase(Database{Name: name, Owner: owner})
}

func (s *LocalService) DropDatabase(ctx context.Context, owner, name string) error {
	if err := s.ownCheck("database", owner, name); err != nil {
		return err
	}
	if _, err := s.Probe(ctx); err != nil {
		return err
	}
	if err := s.dropDatabaseAndGrants(ctx, name); err != nil {
		return err
	}
	return s.Registry.dropDatabase(name)
}

// revokeAll revokes every privilege user holds on db, under the escaped
// spelling grants have now and under the plain one from before grantDB.
// MariaDB answers 1141 for a spelling with no grant, which is no failure
// here; held reports whether either spelling had one.
func (s *LocalService) revokeAll(ctx context.Context, db, user string) (held bool, err error) {
	for _, sql := range []string{sqlRevokeAll(db, user, s.host()), sqlRevokeAllPlain(db, user, s.host())} {
		if _, err = s.Run.Run(ctx, sql); err == nil {
			held = true
		} else if !isNoSuchGrant(err) {
			return held, err
		}
	}
	return held, nil
}

// dropDatabaseAndGrants drops the database, then every grant on it, so no
// user keeps access to a later database of the same name. Both steps are
// safe to repeat after a failure.
func (s *LocalService) dropDatabaseAndGrants(ctx context.Context, name string) error {
	if _, err := s.Run.Run(ctx, sqlDropDatabase(name)); err != nil {
		return err
	}
	_, err := s.Run.Run(ctx, sqlForgetGrants(name))
	return err
}

func (s *LocalService) CreateUser(ctx context.Context, owner, name, password string) error {
	if err := ValidateIdentifier("user", name, MaxUserLen); err != nil {
		return err
	}
	if err := s.freeFor(owner, name); err != nil {
		return err
	}
	if strings.ContainsAny(password, "\x00\n\r") {
		return errors.New("password contains control characters")
	}
	if _, err := s.Probe(ctx); err != nil {
		return err
	}
	there, err := s.Run.Run(ctx, sqlUserConnections(name, s.host()))
	if err != nil {
		return err
	}
	limit, settled := s.defaultCap(ctx)
	if len(there) > 0 {
		settled = s.settledLimit(owner, name, there[0])
	}
	if _, err := s.Run.Run(ctx, sqlCreateUser(name, s.host(), password)+limit); err != nil {
		return err
	}
	return s.Registry.putUser(User{Name: name, Owner: owner, Hosts: []string{s.host()}, LimitChecked: settled})
}

// CreateDatabaseStrict creates a database that must not exist yet, for a
// caller that removes what it made when a later step fails (the website
// wizard). Unlike CreateDatabase it never adopts: a name already in the
// registry or on the server is ErrExists and nothing changes. ErrNotRegistered
// means the server made the database but the registry write failed.
func (s *LocalService) CreateDatabaseStrict(ctx context.Context, owner, name string) error {
	if err := ValidateIdentifier("database", name, MaxDatabaseLen); err != nil {
		return err
	}
	if slices.ContainsFunc(s.Registry.databases(""), func(d Database) bool { return d.Name == name }) {
		return fmt.Errorf("%w: the registry already lists the database %s", ErrExists, name)
	}
	if _, err := s.Probe(ctx); err != nil {
		return err
	}
	if _, err := s.Run.Run(ctx, sqlCreateDatabaseStrict(name)); err != nil {
		if isServerError(err, 1007) {
			return fmt.Errorf("%w: %v", ErrExists, err)
		}
		return err
	}
	if err := s.Registry.putDatabase(Database{Name: name, Owner: owner}); err != nil {
		return fmt.Errorf("%w: database %s: %v", ErrNotRegistered, name, err)
	}
	return nil
}

// CreateUserStrict is CreateUser without adoption: a user already in the
// registry or on the server for this host is ErrExists and nothing changes;
// ErrNotRegistered means the server made the user but the registry write
// failed. The user gets DefaultMaxUserConnections, unless the server has a
// limit of its own for every user.
func (s *LocalService) CreateUserStrict(ctx context.Context, owner, name, password string) error {
	return s.createUserStrict(ctx, owner, name, password, 0)
}

// CreateUserStrictWithLimit sets the concurrent connection limit an admin
// chose at creation. Zero would mean no limit of its own, so it is refused;
// createUserStrict reads it as the default.
func (s *LocalService) CreateUserStrictWithLimit(ctx context.Context, owner, name, password string, limit int) error {
	if limit < 1 || limit > maxUserConnections {
		return fmt.Errorf("connection limit must be between 1 and %d", maxUserConnections)
	}
	return s.createUserStrict(ctx, owner, name, password, limit)
}

func (s *LocalService) createUserStrict(ctx context.Context, owner, name, password string, limit int) error {
	if err := ValidateIdentifier("user", name, MaxUserLen); err != nil {
		return err
	}
	if strings.ContainsAny(password, "\x00\n\r") {
		return errors.New("password contains control characters")
	}
	if slices.ContainsFunc(s.Registry.users(""), func(u User) bool { return u.Name == name }) {
		return fmt.Errorf("%w: the registry already lists the user %s", ErrExists, name)
	}
	if _, err := s.Probe(ctx); err != nil {
		return err
	}
	clause, own := capClause(limit), true
	if limit == 0 {
		clause, own = s.defaultCap(ctx)
	}
	if _, err := s.Run.Run(ctx, sqlCreateUserStrict(name, s.host(), password)+clause); err != nil {
		if isServerError(err, 1396) {
			return fmt.Errorf("%w: %v", ErrExists, err)
		}
		return err
	}
	if err := s.Registry.putUser(User{Name: name, Owner: owner, Hosts: []string{s.host()}, LimitChecked: own}); err != nil {
		return fmt.Errorf("%w: user %s: %v", ErrNotRegistered, name, err)
	}
	return nil
}

// NativePasswordHash is the form of a mysql_native_password hash: "*" and
// 40 upper-case hex digits, as MariaDB and MySQL store it.
var NativePasswordHash = regexp.MustCompile(`^\*[0-9A-F]{40}$`)

// CreateUserWithHashStrict is CreateUserStrict for a user moved from
// another server: it takes the user's mysql_native_password hash instead of
// a password, so the site's configuration keeps working unchanged. The hash
// is a credential: it travels inside the statement on the client's standard
// input, as a password does, and is never registered or returned in an
// error. The old server's connection limit is not carried over: the user
// gets the default, as CreateUserStrict's does.
func (s *LocalService) CreateUserWithHashStrict(ctx context.Context, owner, name, hash string) error {
	if err := ValidateIdentifier("user", name, MaxUserLen); err != nil {
		return err
	}
	if !NativePasswordHash.MatchString(hash) {
		return errors.New("the password hash is not a mysql_native_password hash")
	}
	if slices.ContainsFunc(s.Registry.users(""), func(u User) bool { return u.Name == name }) {
		return fmt.Errorf("%w: the registry already lists the user %s", ErrExists, name)
	}
	if _, err := s.Probe(ctx); err != nil {
		return err
	}
	clause, own := s.defaultCap(ctx)
	if _, err := s.Run.Run(ctx, sqlCreateUserWithHashStrict(name, s.host(), hash)+clause); err != nil {
		if isServerError(err, 1396) {
			return fmt.Errorf("%w: %v", ErrExists, strings.ReplaceAll(err.Error(), hash, "[hash]"))
		}
		return errors.New(strings.ReplaceAll(err.Error(), hash, "[hash]"))
	}
	if err := s.Registry.putUser(User{Name: name, Owner: owner, Hosts: []string{s.host()}, LimitChecked: own}); err != nil {
		return fmt.Errorf("%w: user %s: %v", ErrNotRegistered, name, err)
	}
	return nil
}

// ServerHas reports whether the server itself has a database (kind
// "database") or a user on any host (kind "user") with this name, whether
// the registry lists it or not. It only reads.
func (s *LocalService) ServerHas(ctx context.Context, kind, name string) (bool, error) {
	var sql string
	switch kind {
	case "database":
		if err := ValidateIdentifier(kind, name, MaxDatabaseLen); err != nil {
			return false, err
		}
		sql = sqlServerHasDatabase(name)
	case "user":
		if err := ValidateIdentifier(kind, name, MaxUserLen); err != nil {
			return false, err
		}
		sql = sqlServerHasUser(name)
	default:
		return false, fmt.Errorf("unknown kind %q: use database or user", kind)
	}
	if _, err := s.Probe(ctx); err != nil {
		return false, err
	}
	rows, err := s.Run.Run(ctx, sql)
	if err != nil {
		return false, err
	}
	if len(rows) != 1 {
		return false, fmt.Errorf("the %s check answered %d rows, not 1", kind, len(rows))
	}
	n, err := strconv.Atoi(rows[0])
	if err != nil || n < 0 {
		return false, fmt.Errorf("the %s check answered %q, not a count", kind, rows[0])
	}
	return n > 0, nil
}

func (s *LocalService) DropUser(ctx context.Context, owner, name string) error {
	if err := s.ownCheck("user", owner, name); err != nil {
		return err
	}
	if _, err := s.Probe(ctx); err != nil {
		return err
	}
	if _, err := s.Run.Run(ctx, sqlDropUser(name, s.host())); err != nil {
		return err
	}
	// detach from every database entry
	for _, d := range s.Registry.databases("") {
		users := d.Users[:0]
		for _, u := range d.Users {
			if u != name {
				users = append(users, u)
			}
		}
		if len(users) != len(d.Users) {
			d.Users = users
			if err := s.Registry.putDatabase(d); err != nil {
				return err
			}
		}
	}
	return s.Registry.dropUser(name)
}

func (s *LocalService) SetPassword(ctx context.Context, owner, name, password string) error {
	if err := s.ownCheck("user", owner, name); err != nil {
		return err
	}
	if strings.ContainsAny(password, "\x00\n\r") {
		return errors.New("password contains control characters")
	}
	if _, err := s.Probe(ctx); err != nil {
		return err
	}
	_, err := s.Run.Run(ctx, sqlSetPassword(name, s.host(), password))
	return err
}

func (s *LocalService) SetPrivileges(ctx context.Context, owner, user, db string, privs []string) error {
	if err := s.ownCheck("user", owner, user); err != nil {
		return err
	}
	if err := s.ownCheck("database", owner, db); err != nil {
		return err
	}
	if len(privs) == 0 {
		return errors.New("at least one privilege is required")
	}
	if _, err := s.Probe(ctx); err != nil {
		return err
	}
	// set semantics: revoke then grant — matches the reference's replace.
	// Nothing granted yet is the normal first-grant path, not a failure.
	if _, err := s.revokeAll(ctx, db, user); err != nil {
		return err
	}
	if _, err := s.Run.Run(ctx, sqlGrant(db, user, s.host(), privs)); err != nil {
		return err
	}
	d, _ := s.Registry.ownerOf("database", db)
	entry := Database{Name: db, Owner: d}
	for _, x := range s.Registry.databases("") {
		if x.Name == db {
			entry = x
		}
	}
	found := false
	for _, u := range entry.Users {
		if u == user {
			found = true
		}
	}
	if !found {
		entry.Users = append(entry.Users, user)
	}
	return s.Registry.putDatabase(entry)
}

func (s *LocalService) RevokeAccess(ctx context.Context, owner, user, db string) error {
	if err := s.ownCheck("user", owner, user); err != nil {
		return err
	}
	if err := s.ownCheck("database", owner, db); err != nil {
		return err
	}
	if _, err := s.Probe(ctx); err != nil {
		return err
	}
	if held, err := s.revokeAll(ctx, db, user); err != nil || !held {
		if err == nil {
			err = errors.New("no such grant: " + user + " has no privileges on " + db)
		}
		return err
	}
	for _, x := range s.Registry.databases("") {
		if x.Name == db {
			users := x.Users[:0]
			for _, u := range x.Users {
				if u != user {
					users = append(users, u)
				}
			}
			x.Users = users
			return s.Registry.putDatabase(x)
		}
	}
	return nil
}

func (s *LocalService) RenameUser(ctx context.Context, owner, name, newName string) error {
	if err := s.ownCheck("user", owner, name); err != nil {
		return err
	}
	if err := ValidateIdentifier("user", newName, MaxUserLen); err != nil {
		return err
	}
	// The WHM view gives no owner: the user's own account decides then.
	holder, _ := s.Registry.ownerOf("user", name)
	if err := s.freeFor(holder, newName); err != nil {
		return err
	}
	if _, err := s.Probe(ctx); err != nil {
		return err
	}
	if _, err := s.Run.Run(ctx, sqlRenameUser(name, s.host(), newName)); err != nil {
		return err
	}
	u := User{Name: newName, Owner: owner, Hosts: []string{s.host()}}
	for _, x := range s.Registry.users("") {
		if x.Name == name {
			u = x
			u.Name = newName
		}
	}
	for _, d := range s.Registry.databases("") {
		changed := false
		for i, x := range d.Users {
			if x == name {
				d.Users[i] = newName
				changed = true
			}
		}
		if changed {
			if err := s.Registry.putDatabase(d); err != nil {
				return err
			}
		}
	}
	if err := s.Registry.dropUser(name); err != nil {
		return err
	}
	return s.Registry.putUser(u)
}

func (s *LocalService) ListDatabases(ctx context.Context, owner string) ([]Database, error) {
	if _, err := s.Probe(ctx); err != nil {
		return nil, err
	}
	return s.Registry.databases(owner), nil
}

func (s *LocalService) ListUsers(ctx context.Context, owner string) ([]User, error) {
	if _, err := s.Probe(ctx); err != nil {
		return nil, err
	}
	return s.Registry.users(owner), nil
}

func (s *LocalService) AllDatabases(ctx context.Context) ([]Database, error) {
	return s.ListDatabases(ctx, "")
}

func (s *LocalService) AllUsers(ctx context.Context) ([]User, error) {
	return s.ListUsers(ctx, "")
}

// isNoSuchGrant reports MariaDB error 1141 (no grant defined yet).
func isNoSuchGrant(err error) bool {
	return strings.Contains(err.Error(), "1141") || strings.Contains(err.Error(), "no such grant")
}

// isServerError reports whether err is the mysql client's report of one
// server error number: "ERROR 1007 (HY000) at line 1: ...".
func isServerError(err error, code int) bool {
	return strings.Contains(err.Error(), fmt.Sprintf("ERROR %d (", code))
}

// GrantsFor returns raw SHOW GRANTS lines for a user (diagnostics).
func (s *LocalService) GrantsFor(ctx context.Context, user string) ([]string, error) {
	if _, err := s.Probe(ctx); err != nil {
		return nil, err
	}
	return s.Run.Run(ctx, sqlPrivileges(user))
}
