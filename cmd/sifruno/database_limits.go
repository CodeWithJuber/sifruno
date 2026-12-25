package main

import (
	"context"
	"fmt"
	"io"
	"time"

	"sifruno/internal/dbhost"
)

const (
	databaseLimitTries   = 12
	databaseLimitRetry   = 5 * time.Minute
	databaseLimitTimeout = 2 * time.Minute
)

// capDatabaseUsers gives the database users made before new ones got a
// connection limit the default one, once each (dbhost.CapExistingUsers).
// It runs beside the panel, never before it: MariaDB may still be starting
// or be down, so it tries again for an hour and then leaves the rest for
// the panel's next start. It logs its first failure, its last, and what it
// changed.
func capDatabaseUsers(ctx context.Context, limit func(context.Context) (dbhost.CapReport, error), retry time.Duration, out io.Writer) {
	for try := 1; ; try++ {
		tryCtx, cancel := context.WithTimeout(ctx, databaseLimitTimeout)
		report, err := limit(tryCtx)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if report.Capped > 0 {
			fmt.Fprintf(out, "Database connection limits: %d database users had none and may now hold %d connections at once each\n", report.Capped, dbhost.DefaultMaxUserConnections)
		}
		if err == nil {
			if report.ServerWide != 0 {
				fmt.Fprintf(out, "Database connection limits: MariaDB's own max_user_connections is %d, so database users without a limit follow that\n", report.ServerWide)
			}
			return
		}
		if try == databaseLimitTries {
			fmt.Fprintf(out, "Database connection limits: some older database users still have none after %d tries: %v. The panel tries again at its next start (systemctl restart sifruno)\n", try, err)
			return
		}
		if try == 1 {
			fmt.Fprintf(out, "Database connection limits: some older database users have none yet: %v. Trying again every %s\n", err, retry)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(retry):
		}
	}
}
