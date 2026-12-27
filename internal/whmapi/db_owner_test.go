package whmapi

import (
	"context"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"sifruno/internal/dbhost"
)

// answeringDB is a database server that answers every statement.
type answeringDB struct{ stmts []string }

func (d *answeringDB) Run(_ context.Context, sql string) ([]string, error) {
	d.stmts = append(d.stmts, sql)
	if strings.HasPrefix(sql, "SELECT VERSION") {
		return []string{"10.11.19-MariaDB"}, nil
	}
	return nil, nil
}

// Usernames may hold "_", so abc's d_shop would be the abc_d_shop of account
// abc_d. No call for abc makes, takes or renames to such a name, whether or
// not abc_d has made it; abc_d keeps the use of its whole prefix.
func TestMysqlNamesStayWithTheirAccount(t *testing.T) {
	reg, err := dbhost.OpenRegistry(filepath.Join(t.TempDir(), "dbmap.json"))
	if err != nil {
		t.Fatal(err)
	}
	server := &answeringDB{}
	s, token := newLifecycleServer(t, &fakeHost{})
	s.SetDBService(&dbhost.LocalService{Run: server, Registry: reg})
	for _, u := range []string{"abc", "abc_d"} {
		post(t, s, "/json-api/createacct?api.version=1&username="+u+"&domain="+strings.ReplaceAll(u, "_", "")+".example.com", token)
	}
	call := func(account, fn string, args ...string) bool {
		q := url.Values{"api.version": {"3"}, "cpanel.user": {account}}
		for i := 0; i < len(args); i += 2 {
			q.Set(args[i], args[i+1])
		}
		return uapiResultOf(t, uapiCall(t, s, token, "/execute/Mysql/"+fn+"?"+q.Encode()))["status"].(float64) == 1
	}
	if !call("abc", "create_database", "name", "own") || !call("abc", "create_user", "name", "own", "password", "a-pass-1") {
		t.Fatal("abc could not make its own database and user")
	}
	taken := func(when string) {
		t.Helper()
		server.stmts = nil
		for _, c := range [][]string{
			{"create_database", "name", "d_shop"},
			{"create_database", "name", "abc_d_shop"},
			{"create_user", "name", "d_shop", "password", "a-pass-2"},
			{"setup_db_and_user", "db", "d_shop", "password", "a-pass-3"},
			{"rename_database", "old_name", "abc_own", "new_name", "d_shop"},
			{"rename_user", "name", "abc_own", "newname", "d_shop"},
			{"set_password", "user", "abc_d_shop", "password", "a-pass-4"},
			{"delete_user", "name", "abc_d_shop"},
			{"delete_database", "name", "abc_d_shop"},
		} {
			if call("abc", c[0], c[1:]...) {
				t.Errorf("%s: abc's %v was allowed", when, c)
			}
		}
		if len(server.stmts) != 0 {
			t.Errorf("%s: the database server was asked %q", when, server.stmts)
		}
	}
	taken("before abc_d makes it")
	if !call("abc_d", "create_database", "name", "shop") || !call("abc_d", "create_user", "name", "shop", "password", "d-pass-1") {
		t.Fatal("abc_d could not make a name in its own prefix")
	}
	taken("after abc_d made it")
	if !call("abc_d", "delete_database", "name", "abc_d_shop") {
		t.Fatal("abc_d lost its database")
	}
}
