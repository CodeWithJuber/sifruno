package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"sifruno/internal/dbhost"
)

func TestCapDatabaseUsersTriesAgainAndLogsLittle(t *testing.T) {
	down := errors.New("database server unavailable")
	for name, tc := range map[string]struct {
		answers []dbhost.CapReport // the last without an error, unless always
		always  bool
		calls   int
		want    []string
	}{
		"nothing to do":          {answers: []dbhost.CapReport{{}}, calls: 1},
		"users capped":           {answers: []dbhost.CapReport{{Capped: 3, Kept: 1}}, calls: 1, want: []string{"3 database users had none and may now hold 25 connections at once each"}},
		"a server-wide limit":    {answers: []dbhost.CapReport{{ServerWide: 40}}, calls: 1, want: []string{"max_user_connections is 40"}},
		"MariaDB starts later":   {answers: []dbhost.CapReport{{}, {}, {Capped: 2}}, calls: 3, want: []string{"none yet: database server unavailable", "2 database users had none"}},
		"part of them the first": {answers: []dbhost.CapReport{{Capped: 1}, {Capped: 1}}, calls: 2, want: []string{"1 database users had none", "none yet", "1 database users had none"}},
		"never answers":          {always: true, calls: databaseLimitTries, want: []string{"none yet", "still have none after 12 tries: database server unavailable"}},
	} {
		calls := 0
		var out bytes.Buffer
		capDatabaseUsers(context.Background(), func(ctx context.Context) (dbhost.CapReport, error) {
			if _, bounded := ctx.Deadline(); !bounded {
				t.Errorf("%s: a try has no time limit", name)
			}
			calls++
			if tc.always {
				return dbhost.CapReport{}, down
			}
			if calls < len(tc.answers) {
				return tc.answers[calls-1], down
			}
			return tc.answers[calls-1], nil
		}, time.Millisecond, &out)
		lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
		if out.Len() == 0 {
			lines = nil
		}
		if calls != tc.calls || len(lines) != len(tc.want) {
			t.Errorf("%s: %d calls, log %q", name, calls, lines)
			continue
		}
		for i, want := range tc.want {
			if !strings.Contains(lines[i], want) {
				t.Errorf("%s: line %d is %q, not %q", name, i, lines[i], want)
			}
		}
	}
}

// The panel's stop ends the wait at once and logs nothing more.
func TestCapDatabaseUsersStopsWithThePanel(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	var out bytes.Buffer
	done := make(chan struct{})
	go func() {
		defer close(done)
		capDatabaseUsers(ctx, func(context.Context) (dbhost.CapReport, error) {
			stop()
			return dbhost.CapReport{}, context.Canceled
		}, time.Hour, &out)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("still waiting after the panel stopped")
	}
	if out.Len() != 0 {
		t.Fatalf("log %q", out.String())
	}
}
