//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"sifruno/internal/api"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
)

func TestAccountsCLIUnavailableAndAdmission(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	op, err := operator.Open(filepath.Join(state, "operator"))
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + l.Addr().String()
	s := httptest.NewUnstartedServer(api.New(api.Options{Operator: op, AllowedOrigins: []string{base}}))
	s.Listener = l
	s.Start()
	defer s.Close()
	var out, errs bytes.Buffer
	args := []string{"--state", state, "--panel-url", base, "accounts", "capability"}
	if err = run(args, &out, &errs); err != nil {
		t.Fatal(err)
	}
	var cap hostaccounts.Capability
	if json.Unmarshal(out.Bytes(), &cap) != nil || cap.Available || cap.Reason == "" {
		t.Fatal("missing broker reported available")
	}
	key, err := readOperatorKey(state)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String()+errs.String(), key) || strings.Contains(out.String(), "csrf_token") {
		t.Fatal("CLI leaked operator credentials")
	}
	for _, tail := range [][]string{{"list", "--id", "unexpected"}, {"state", "--id", "../../etc/passwd", "--state", "active", "--revision", "1", "--reason", "fixture"}, {"create", "--username", "nativeuser", "--domain", "fixture.example"}, {"unknown"}} {
		out.Reset()
		errs.Reset()
		args = append([]string{"--state", state, "--panel-url", base, "accounts"}, tail...)
		if run(args, &out, &errs) == nil || out.Len() != 0 {
			t.Fatal("invalid CLI operation admitted")
		}
	}
	// A create reaches the account service: with no broker the panel answers
	// that the broker is unavailable (503), not that the request was
	// malformed (400). The panel admits only username, domain and reason.
	out.Reset()
	errs.Reset()
	err = run([]string{"--state", state, "--panel-url", base, "accounts", "create", "--username", "nativeuser", "--domain", "fixture.example", "--reason", "fixture"}, &out, &errs)
	if err == nil || strings.Contains(err.Error(), "panel operation rejected") {
		t.Fatalf("create did not reach the account service: %v", err)
	}
	// A remote destination is refused before reading or sending an access key.
	if runAccounts([]string{"capability"}, "missing", "https://remote.example:443", &out, &errs) == nil {
		t.Fatal("remote account destination admitted")
	}
}

func TestAccountsCLIResourceRequests(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	const planPath = "/api/v1/accounts/" + id + "/plan"
	const diskPath = "/api/v1/websites/sites/" + id + "/disk"
	for _, tc := range []struct {
		name, flags, path, body string
		status                  int
	}{
		{"plan only keeps limits", "plan --plan gold --reason rename", planPath,
			`{"plan":"gold","expected_revision":7,"reason":"rename"}`, 200},
		{"plan name starts with dash", "plan --plan=-trial --reason rename", planPath,
			`{"plan":"-trial","expected_revision":7,"reason":"rename"}`, 200},
		{"explicit flag-shaped reason", "plan --plan gold --reason=--help", planPath,
			`{"plan":"gold","expected_revision":7,"reason":"--help"}`, 200},
		{"minimum limits", "plan --plan gold --reason resize --processes 32 --memory 256 --cpu 10", planPath,
			`{"plan":"gold","expected_revision":7,"reason":"resize","limits":{"processes":32,"memory_mib":256,"cpu_percent":10}}`, 200},
		{"maximum limits", "plan --plan gold --reason resize --processes=4096 --memory=65536 --cpu=6400", planPath,
			`{"plan":"gold","expected_revision":7,"reason":"resize","limits":{"processes":4096,"memory_mib":65536,"cpu_percent":6400}}`, 200},
		{"disk limits", "plan --plan gold --reason resize --processes 100 --memory 1024 --cpu 100 --io 1 --iops=1000000", planPath,
			`{"plan":"gold","expected_revision":7,"reason":"resize","limits":{"processes":100,"memory_mib":1024,"cpu_percent":100,"io_mib_per_second":1,"iops":1000000}}`, 200},
		{"one disk limit", "plan --plan gold --reason resize --processes 100 --memory 1024 --cpu 100 --iops 100", planPath,
			`{"plan":"gold","expected_revision":7,"reason":"resize","limits":{"processes":100,"memory_mib":1024,"cpu_percent":100,"iops":100}}`, 200},
		{"disk total", "disk --disk 1048576", diskPath, `{"quota_mib":1048576,"expected_revision":7}`, 200},
		{"disk did not increase", "disk --disk 64", diskPath, `{"quota_mib":64,"expected_revision":7}`, 422},
		{"stale revision", "disk --disk 2048", diskPath, `{"quota_mib":2048,"expected_revision":7}`, 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			state, base := accountResourceFixture(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodPost || r.URL.RequestURI() != tc.path || r.Header.Get("Content-Type") != "application/json" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
				}
				var got, want map[string]any
				if json.NewDecoder(r.Body).Decode(&got) != nil || json.Unmarshal([]byte(tc.body), &want) != nil || !reflect.DeepEqual(got, want) {
					t.Errorf("request body = %v, want %s", got, tc.body)
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, `{"revision":8}`)
			})
			args := append(strings.Fields(tc.flags), "--id", id, "--revision", "7")
			var out bytes.Buffer
			err := runAccounts(args, state, base, &out, io.Discard)
			if calls.Load() != 1 || (tc.status == 200) != (err == nil) {
				t.Fatalf("got %d requests and error %v", calls.Load(), err)
			}
			if err != nil {
				if !strings.Contains(err.Error(), "HTTP "+strconv.Itoa(tc.status)) || out.Len() != 0 {
					t.Fatalf("expected only the panel rejection: %v", err)
				}
				return
			}
			var result struct{ Revision uint64 }
			if json.Unmarshal(out.Bytes(), &result) != nil || result.Revision != 8 {
				t.Fatal("missing new revision in panel response")
			}
		})
	}
}

// Keep the real loopback session and inspect only the mutation, before JSON
// decoding can hide an unwanted limits field on a plan-only request.
func accountResourceFixture(t *testing.T, change http.HandlerFunc) (string, string) {
	t.Helper()
	state := filepath.Join(t.TempDir(), "state")
	op, err := operator.Open(filepath.Join(state, "operator"))
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	mux.Handle("/api/v1/session/", api.New(api.Options{Operator: op, AllowedOrigins: []string{server.URL}}))
	mux.HandleFunc("/", change)
	return state, server.URL
}

func TestAccountsCLIRejectsInvalidResourceFlagsBeforeLogin(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	const plan = "plan --id " + id + " --plan gold --revision 7 --reason resize "
	const disk = "disk --id " + id + " --revision 7 "
	const limits = "--processes 100 --memory 1024 --cpu 100"
	state := t.TempDir()
	if _, err := operator.Open(filepath.Join(state, "operator")); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	for _, flags := range []string{
		plan + "--processes 100 --memory 1024", plan + "--memory 1024 --cpu 100", plan + "--processes 100 --cpu 100",
		plan + "--cpu 0", plan + "--processes 0 --memory 0 --cpu 0", plan + "--cpu=",
		plan + "--processes 31 --memory 1024 --cpu 100", plan + "--processes 4097 --memory 1024 --cpu 100",
		plan + "--processes 100 --memory 255 --cpu 100", plan + "--processes 100 --memory 65537 --cpu 100",
		plan + "--processes 100 --memory 1024 --cpu 9", plan + "--processes 100 --memory 1024 --cpu 6401",
		plan + "--processes 100 --memory 1024 --cpu 10.5", plan + "--processes 100 --memory 1024 --cpu 0x64",
		plan + limits + " --io 0", plan + limits + " --io 10241", plan + limits + " --io 1.5", plan + limits + " --io=50MB",
		plan + limits + " --iops 99", plan + limits + " --iops 1000001", plan + limits + " --iops=", plan + limits + " --iops 100 --iops 200",
		plan + "--io 50", plan + "--iops 2000", plan + "--io 50 --iops 2000", disk + "--disk 2048 --iops 2000",
		plan + limits + " --cpu=200", plan + "--disk 2048", plan + limits + " --disk 2048",
		"plan --id " + id + " --revision 7 --reason resize " + limits,
		"plan --id " + id + " --plan gold --reason resize " + limits,
		"plan --id " + id + " --plan gold --revision 7 " + limits,
		"plan --id " + id + " --plan gold --revision 7 --reason --disk=2048",
		"plan --id " + id + " --plan --cpu=100 --revision 7 --reason resize",
		"plan --id " + id + " --plan gold --revision 7 --reason --help",
		"plan --id " + id + " --plan --bogus --revision 7 --reason resize",
		"plan --id " + id + " --plan gold --revision 7 --reason -h " + limits,
		"plan --id " + id + " --plan -trial --revision 7 --reason resize",
		"plan --id " + id + " --plan gold --revision 7 --reason --unknown=value",
		"plan --id " + id + " --plan gold --revision 7 --reason",
		plan + "--plan=silver", plan + "--reason=again", plan + "--disk=2048",
		"plan --id " + strings.ToUpper(id) + " --plan gold --revision 7 --reason rename",
		"plan --id " + id + " --plan " + strings.Repeat("a", 65) + " --revision 7 --reason resize",
		"plan --id " + id + " --plan gold --revision 7 --reason " + strings.Repeat("a", 501),
		"plan --id " + id + " --plan gold --revision 7 --reason bad\x01text",
		disk, disk + "--disk 63", disk + "--disk 1048577", disk + "--disk -1", disk + "--disk 2e3",
		disk + "--disk 01024", disk + "--disk 2048 extra", disk + "--disk 2048 --id " + id,
		disk + "--disk 1024 --disk=2048", disk + "--disk 2048 --plan gold", disk + "--disk 2048 " + limits,
		disk + "--disk 2048 --reason resize", disk + "--disk 2048 --revision 8",
		"disk --disk 2048 --id " + id, "disk --disk 2048 --id " + id + " --revision 0",
		"disk --disk 2048 --id " + id + " --revision 18446744073709551616",
		"disk --disk 2048 --id ../bad --revision 7", "disk --disk 2048 --revision 7",
		"list --disk 2048", "list " + limits,
	} {
		var out, errs bytes.Buffer
		err := runAccounts(strings.Fields(flags), state, server.URL, &out, &errs)
		if err == nil || calls.Swap(0) != 0 || out.Len() != 0 || errs.Len() != 0 {
			t.Errorf("%q was not rejected before login: %v", flags, err)
		}
	}
}

func TestAccountsCLIDiskConflictGuidance(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
	}))
	defer server.Close()
	client, err := newSiteClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	const id = "0123456789abcdef0123456789abcdef"
	_, err = client.request(http.MethodPost, "/api/v1/websites/sites/"+id+"/disk", nil)
	for _, want := range []string{"disk", "active", "folder", "current revision", "panelctl accounts list", "HTTP 409"} {
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "hash") {
			t.Fatalf("disk conflict should mention %q and no hash: %v", want, err)
		}
	}
	_, err = client.request(http.MethodPut, "/api/v1/sites/"+id+"/file", nil)
	if err == nil || !strings.Contains(err.Error(), "file hash") || strings.Contains(err.Error(), "accounts list") {
		t.Fatalf("unexpected file conflict guidance: %v", err)
	}
}

func TestAccountsCLIResourceHelp(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"help"}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{
		"accounts plan --id ID --plan NAME --revision N --reason TEXT",
		"[--processes TASKS --memory MiB --cpu PERCENT [--io MiB] [--iops N]]",
		"accounts disk --id ID --revision N --disk MiB",
	} {
		if !strings.Contains(out.String(), text) {
			t.Errorf("help missing %q", text)
		}
	}
}
