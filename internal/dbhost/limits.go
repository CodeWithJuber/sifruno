package dbhost

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// DefaultMaxUserConnections is how many connections at once a database user
// gets when nobody chose a number. Without one MariaDB allows a user as many
// as the whole server has (max_connections, 151 by default), so one website
// could take them all. A website's PHP answers a handful of requests at once
// and each uses one connection, so 25 leaves room for its cron jobs, WP-CLI
// and phpMyAdmin.
//
// There is no default MAX_STATEMENT_TIME: it would also end a long ALTER
// TABLE or import, and the user can switch it off for its own session.
const DefaultMaxUserConnections = 25

// maxUserConnections is the largest limit an admin may choose.
const maxUserConnections = 1000

// capBatch is how many users CapExistingUsers reads and changes at a time.
const capBatch = 100

// sqlServerUserConnections reads the server-wide limit, which holds for a
// user whose own limit is 0. A user's own limit wins over it.
const sqlServerUserConnections = "SELECT @@GLOBAL.max_user_connections"

// capClause ends a CREATE USER or ALTER USER with a connection limit.
func capClause(limit int) string { return " WITH MAX_USER_CONNECTIONS " + strconv.Itoa(limit) }

func sqlUserConnections(user, host string) string {
	return fmt.Sprintf("SELECT max_user_connections FROM mysql.user WHERE User=%s AND Host=%s", quoteString(user), quoteString(host))
}

// sqlUsersConnections reads the limits of these users on every host, but
// never the user the panel itself signs in as.
func sqlUsersConnections(users []string) string {
	names := make([]string, len(users))
	for i, name := range users {
		names[i] = quoteString(name)
	}
	return fmt.Sprintf("SELECT User, Host, max_user_connections FROM mysql.user WHERE User IN (%s) AND CONCAT(User, '@', Host) <> CURRENT_USER() ORDER BY User, Host", strings.Join(names, ", "))
}

// sqlCapUsers changes the limit and nothing else: the passwords, the grants
// and the other limits stay. A user dropped meanwhile is no error.
func sqlCapUsers(accounts []string, limit int) string {
	return "ALTER USER IF EXISTS " + strings.Join(accounts, ", ") + capClause(limit)
}

// serverConnections is the server-wide limit; 0 means the server has none.
func (s *LocalService) serverConnections(ctx context.Context) (int, error) {
	rows, err := s.Run.Run(ctx, sqlServerUserConnections)
	if err != nil {
		return 0, err
	}
	if len(rows) != 1 {
		return 0, fmt.Errorf("the max_user_connections check answered %d rows, not 1", len(rows))
	}
	n, err := strconv.Atoi(rows[0])
	if err != nil {
		return 0, fmt.Errorf("the max_user_connections check answered %q, not a number", rows[0])
	}
	return n, nil
}

// defaultCap is what a new user's CREATE USER ends with when nobody chose a
// limit, and whether that is a limit of the user's own. A server whose admin
// set max_user_connections keeps that rule, since a limit on the user would
// override it. When the server does not say, the user gets the default.
func (s *LocalService) defaultCap(ctx context.Context) (clause string, own bool) {
	if n, err := s.serverConnections(ctx); err == nil && n != 0 {
		return "", false
	}
	return capClause(DefaultMaxUserConnections), true
}

// settledLimit reports whether CapExistingUsers has nothing to do for a user
// CreateUser finds on the server, which CREATE USER IF NOT EXISTS leaves as
// it is: the user has a limit, or the owner's entry says it was looked at.
func (s *LocalService) settledLimit(owner, name, limit string) bool {
	if n, err := strconv.Atoi(limit); err == nil && n != 0 {
		return true
	}
	return slices.ContainsFunc(s.Registry.users(owner), func(u User) bool { return u.Name == name && u.LimitChecked })
}

// clonedCap is the limit of user@host for a copy of it on another host.
func (s *LocalService) clonedCap(ctx context.Context, user, host string) (string, error) {
	rows, err := s.Run.Run(ctx, sqlUserConnections(user, host))
	if err != nil {
		return "", err
	}
	if len(rows) == 1 {
		if n, err := strconv.Atoi(rows[0]); err == nil {
			if n == 0 {
				return "", nil
			}
			return capClause(n), nil
		}
	}
	clause, _ := s.defaultCap(ctx)
	return clause, nil
}

// CapReport is what CapExistingUsers did.
type CapReport struct {
	Capped int // users given the default limit
	Kept   int // users that had a limit already
	// ServerWide is the server's own max_user_connections when that is set:
	// nothing was changed then.
	ServerWide int
}

// CapExistingUsers gives DefaultMaxUserConnections to the users made before
// new ones got it: the registry's users that have no limit, on localhost and
// on their account's access hosts. A limit somebody set stays as it is, and
// so does every user the registry does not list. Each user is looked at
// once (User.LimitChecked), so an admin who later takes a limit away keeps
// it that way. A batch that fails is reported and left for the next call;
// the others still run. With nothing to look at it does not call the server.
func (s *LocalService) CapExistingUsers(ctx context.Context) (CapReport, error) {
	var report CapReport
	users := slices.DeleteFunc(s.Registry.users(""), func(u User) bool {
		return u.LimitChecked || ValidateIdentifier("user", u.Name, MaxUserLen) != nil
	})
	if len(users) == 0 {
		return report, nil
	}
	if _, err := s.Probe(ctx); err != nil {
		return report, err
	}
	n, err := s.serverConnections(ctx)
	if err != nil {
		return report, err
	}
	if n != 0 {
		report.ServerWide = n
		return report, nil
	}
	var failed error
	for batch := range slices.Chunk(users, capBatch) {
		if err := s.capUsers(ctx, batch, &report); err != nil {
			failed = errors.Join(failed, err)
		}
	}
	return report, failed
}

// capUsers is one batch of CapExistingUsers.
func (s *LocalService) capUsers(ctx context.Context, users []User, report *CapReport) error {
	names, byName := make([]string, len(users)), map[string]User{}
	for i, u := range users {
		names[i], byName[u.Name] = u.Name, u
	}
	rows, err := s.Run.Run(ctx, sqlUsersConnections(names))
	if err != nil {
		return err
	}
	var accounts []string
	// The users the server has, and whether one of their hosts had no limit.
	uncapped := map[string]bool{}
	for _, row := range rows {
		fields := strings.Split(row, "\t")
		if len(fields) != 3 {
			return fmt.Errorf("the connection limits answered a row of %d fields, not 3", len(fields))
		}
		u, listed := byName[fields[0]]
		if !listed || !s.accessHost(u, fields[1]) {
			continue
		}
		n, err := strconv.Atoi(fields[2])
		if err != nil {
			return fmt.Errorf("the connection limit of %s answered %q, not a number", u.Name, fields[2])
		}
		uncapped[u.Name] = uncapped[u.Name] || n == 0
		if n == 0 {
			accounts = append(accounts, quoteString(u.Name)+"@"+quoteString(fields[1]))
		}
	}
	if len(accounts) > 0 {
		if _, err := s.Run.Run(ctx, sqlCapUsers(accounts, DefaultMaxUserConnections)); err != nil {
			return err
		}
	}
	var checked []User
	for _, u := range users {
		without, found := uncapped[u.Name]
		if !found {
			continue
		}
		checked = append(checked, u)
		if without {
			report.Capped++
		} else {
			report.Kept++
		}
	}
	return s.Registry.markLimitChecked(checked)
}

// accessHost reports whether host is one the panel made u on: localhost or
// one of its account's access hosts. MariaDB compares hosts without case.
func (s *LocalService) accessHost(u User, host string) bool {
	return slices.ContainsFunc(append(s.Registry.hosts(u.Owner), s.host()), func(h string) bool { return strings.EqualFold(h, host) })
}
