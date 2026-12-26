//go:build linux

package main

import (
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"sifruno/internal/hostaccounts"
)

// Account commands reuse the same loopback-only operator session transport.
// They never run an OS utility or open privileged broker state directly.
func runAccounts(args []string, state, base string, out, errs io.Writer) error {
	if len(args) == 0 {
		return errors.New("accounts requires capability, list, web-preview, create, state, plan, disk or delete")
	}
	if args[0] == "plan" || args[0] == "disk" {
		endpoint, body, err := accountResourceChange(args)
		if err != nil {
			return err
		}
		return sendAccountRequest(state, base, http.MethodPost, endpoint, body, out)
	}
	f := flag.NewFlagSet("accounts "+args[0], flag.ContinueOnError)
	f.SetOutput(io.Discard)
	username := f.String("username", "", "Native Linux username")
	domain := f.String("domain", "", "Reserved domain metadata")
	reason := f.String("reason", "", "Operator reason")
	id := f.String("id", "", "Managed account ID")
	wanted := f.String("state", "", "active or suspended")
	revision := f.Uint64("revision", 0, "Expected account revision")
	if f.Parse(args[1:]) != nil || f.NArg() != 0 {
		return errors.New("invalid accounts flags; run panelctl help")
	}
	allowed := map[string]bool{}
	method, endpoint := http.MethodGet, "/api/v1/accounts"
	var body any
	switch args[0] {
	case "capability":
		endpoint += "/capability"
	case "list":
	case "web-preview":
		endpoint += "/web-preview"
	case "create":
		allowed = map[string]bool{"username": true, "domain": true, "reason": true}
		if *username == "" || *domain == "" || strings.TrimSpace(*reason) == "" || len(*username) > 32 || len(*domain) > 253 || len(*reason) > 500 {
			return errors.New("create requires bounded --username, --domain and --reason")
		}
		method = http.MethodPost
		// The panel admits exactly these keys on a create; CreateInput would
		// also send "plan", which it refuses.
		body = struct {
			Username string `json:"username"`
			Domain   string `json:"domain"`
			Reason   string `json:"reason"`
		}{*username, *domain, *reason}
	case "state":
		allowed = map[string]bool{"id": true, "state": true, "revision": true, "reason": true}
		if len(*id) < 1 || len(*id) > 64 || strings.ContainsAny(*id, "/\\?#%") || (*wanted != "active" && *wanted != "suspended") || *revision == 0 || strings.TrimSpace(*reason) == "" || len(*reason) > 500 {
			return errors.New("state requires --id, --state active|suspended, --revision and bounded --reason")
		}
		endpoint += "/" + *id + "/state"
		method = http.MethodPost
		body = hostaccounts.StateInput{State: *wanted, ExpectedRevision: *revision, Reason: *reason}
	case "delete":
		allowed = map[string]bool{"id": true, "revision": true, "reason": true}
		if len(*id) < 1 || len(*id) > 64 || strings.ContainsAny(*id, "/\\?#%") || *revision == 0 || strings.TrimSpace(*reason) == "" || len(*reason) > 500 {
			return errors.New("delete requires --id, --revision and bounded --reason")
		}
		endpoint += "/" + *id + "/delete"
		method = http.MethodPost
		body = hostaccounts.DeleteInput{ExpectedRevision: *revision, Reason: *reason}
	default:
		return errors.New("unknown accounts subcommand; run panelctl help")
	}
	invalidFlag := false
	f.Visit(func(v *flag.Flag) {
		if !allowed[v.Name] {
			invalidFlag = true
		}
	})
	if invalidFlag {
		return errors.New("flag is not valid for this accounts subcommand")
	}
	return sendAccountRequest(state, base, method, endpoint, body, out)
}

func accountResourceFlags(args []string) (map[string]string, error) {
	// Every option takes a value. flag.Parse would consume the next option
	// as text, even for --reason --help. Dash-leading text needs an explicit =.
	for i := 1; i+1 < len(args); i++ {
		if strings.HasPrefix(args[i], "-") && !strings.Contains(args[i], "=") && strings.HasPrefix(args[i+1], "-") {
			return nil, errors.New("missing flag value; use = for text starting with a dash, for example --plan=-trial")
		}
	}
	names := []string{"id", "revision", "disk"}
	if args[0] == "plan" {
		names = []string{"id", "revision", "plan", "reason", "processes", "memory", "cpu", "io", "iops"}
	}
	flags := flag.NewFlagSet("accounts "+args[0], flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	values := make(map[string]string)
	for _, name := range names {
		flags.Func(name, "", func(value string) error {
			if value == "" || values[name] != "" {
				return errors.New("missing or repeated flag")
			}
			values[name] = value
			return nil
		})
	}
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
		return nil, errors.New("invalid or repeated flags; run panelctl help and change plan and disk separately")
	}
	return values, nil
}

// A plan and a disk increase each require the current revision. Never turn
// one command into two writes that could succeed only in part.
func accountResourceChange(args []string) (string, any, error) {
	values, err := accountResourceFlags(args)
	if err != nil {
		return "", nil, err
	}
	id := values["id"]
	revision, err := strconv.ParseUint(values["revision"], 10, 64)
	if !transferID(id) || err != nil || revision == 0 || strings.HasPrefix(values["revision"], "0") {
		return "", nil, errors.New("provide a valid --id and positive --revision from accounts list")
	}
	if args[0] == "disk" {
		quota := accountLimit(values["disk"], 64, 1<<20)
		if quota == 0 {
			return "", nil, errors.New("disk requires --disk as a new total from 64 to 1048576 MiB, greater than the current quota")
		}
		body := struct {
			QuotaMiB         int    `json:"quota_mib"`
			ExpectedRevision uint64 `json:"expected_revision"`
		}{quota, revision}
		return "/api/v1/websites/sites/" + id + "/disk", body, nil
	}
	body, err := accountPlan(values, revision)
	return "/api/v1/accounts/" + id + "/plan", body, err
}

func accountPlan(values map[string]string, revision uint64) (hostaccounts.PlanInput, error) {
	plain := func(text string, max int) bool {
		return text != "" && len(text) <= max && strings.TrimSpace(text) == text && utf8.ValidString(text) && !strings.ContainsFunc(text, unicode.IsControl)
	}
	if !plain(values["plan"], 64) || !plain(values["reason"], 500) {
		return hostaccounts.PlanInput{}, errors.New("plan requires --plan (1 to 64 bytes) and --reason (1 to 500 bytes) as plain text without surrounding spaces")
	}
	body := hostaccounts.PlanInput{Plan: values["plan"], ExpectedRevision: revision, Reason: values["reason"]}
	// PlanInput omits zero limits, which keeps the existing limits on a rename.
	if values["processes"] == "" && values["memory"] == "" && values["cpu"] == "" && values["io"] == "" && values["iops"] == "" {
		return body, nil
	}
	body.Limits = hostaccounts.AccountLimits{
		Processes:  accountLimit(values["processes"], 32, 4096),
		MemoryMiB:  accountLimit(values["memory"], 256, 65536),
		CPUPercent: accountLimit(values["cpu"], 10, 6400),
		// Left out, each stays as it is.
		IOMiBPerSecond: accountLimit(values["io"], 1, 10240),
		IOPS:           accountLimit(values["iops"], 100, 1000000),
	}
	if body.Limits.Processes == 0 || body.Limits.MemoryMiB == 0 || body.Limits.CPUPercent == 0 {
		return hostaccounts.PlanInput{}, errors.New("set all three limits together: --processes 32 to 4096, --memory 256 to 65536 MiB and --cpu 10 to 6400 percent")
	}
	if values["io"] != "" && body.Limits.IOMiBPerSecond == 0 || values["iops"] != "" && body.Limits.IOPS == 0 {
		return hostaccounts.PlanInput{}, errors.New("a disk limit is out of range: --io 1 to 10240 MiB a second, --iops 100 to 1000000 operations a second")
	}
	return body, nil
}

// Zero is outside every limit's range. Parse decimal only, never octal or hex.
func accountLimit(text string, min, max uint64) int {
	value, err := strconv.ParseUint(text, 10, 64)
	if err != nil || strings.HasPrefix(text, "0") || value < min || value > max {
		return 0
	}
	return int(value)
}

func sendAccountRequest(state, base, method, endpoint string, body any, out io.Writer) error {
	c, err := newSiteClient(base)
	if err != nil {
		return err
	}
	const sessionTimeout = 50 * time.Second
	c.client.Timeout = sessionTimeout
	// Allow the panel's full response window for a web change (api.go).
	wait := sessionTimeout
	if strings.HasSuffix(endpoint, "/disk") {
		wait = 11*time.Minute + 30*time.Second
	} else if strings.HasSuffix(endpoint, "/plan") {
		wait = 65 * time.Second
	}
	if transport, ok := c.client.Transport.(*http.Transport); ok {
		transport.ResponseHeaderTimeout = wait
	}
	key, err := readOperatorKey(state)
	if err != nil {
		return err
	}
	if err = c.login(key); err != nil {
		return err
	}
	key = ""
	defer func() { _, _ = c.request(http.MethodPost, "/api/v1/session/logout", map[string]any{}) }()
	c.client.Timeout = wait
	raw, err := c.request(method, endpoint, body)
	c.client.Timeout = sessionTimeout
	if err != nil {
		return err
	}
	e := json.NewEncoder(out)
	e.SetIndent("", "  ")
	return e.Encode(raw)
}
