package activitylog

import (
	"strings"
	"time"
	"unicode/utf8"
)

// Entry is one change the panel admitted: when, who, what and how it
// ended. It holds no request or response body, query string, header,
// cookie, CSRF value, password, setup link, webhook address, file content
// or path inside a website: the API builds it from the principal, the
// route's pattern and the ids in the address only.
type Entry struct {
	// Seq numbers the entries in the order they were written; the read
	// route's cursor is a Seq. The store sets it.
	Seq uint64 `json:"seq"`
	// At is when the panel answered, in UTC.
	At time.Time `json:"at"`
	// Actor is the principal's actor as the request gate has it:
	// "local-operator" (an admin, or an API token), "customer:<name>", or
	// "admin:<name> as customer:<name>".
	Actor string `json:"actor"`
	// Token is true when the change came with an API token, not a session.
	Token bool `json:"token,omitempty"`
	// Operation is the route's operation id, or its method and pattern
	// ("POST /api/v1/session/customers") when it has none.
	Operation string `json:"operation"`
	// Method and Route are the request's method and the route's pattern,
	// with {names} where the address holds an id.
	Method string `json:"method"`
	Route  string `json:"route"`
	// IDs are the values the address held for the pattern's {names}: a
	// website's account id, a customer's username, a database's name.
	IDs map[string]string `json:"ids,omitempty"`
	// Status is the HTTP status the panel answered.
	Status int `json:"status"`
}

// Failed reports whether the change was refused or failed: any answer but
// a 2xx or 3xx.
func (e Entry) Failed() bool { return e.Status < 200 || e.Status >= 400 }

const (
	maxActor     = 200
	maxOperation = 200
	maxRoute     = 300
	maxMethod    = 10
	maxIDs       = 8
	maxIDName    = 32
	maxIDValue   = 128
)

// tokenPrefix starts every API token. An address value that starts with it
// is never kept, so a token pasted into an address by mistake is not
// written down.
const tokenPrefix = "sfr_"

// CleanID returns the value as the record keeps it, or "" when it is not
// kept: empty, longer than 128 bytes, a character other than a letter,
// digit, '.', '_', '-' or '@', or the start of an API token.
func CleanID(v string) string {
	if v == "" || len(v) > maxIDValue || strings.HasPrefix(strings.ToLower(v), tokenPrefix) {
		return ""
	}
	for _, c := range v {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-' || c == '@') {
			return ""
		}
	}
	return v
}

func cleanName(v string) bool {
	if v == "" || len(v) > maxIDName {
		return false
	}
	for _, c := range v {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

// clip cuts s to at most n bytes on a character boundary and drops
// control characters, so a line of the file stays one line.
func clip(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == utf8.RuneError {
			return -1
		}
		return r
	}, s)
	for len(s) > n {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	return s
}

// Clean bounds an entry before it is written: lengths cut, ids that are
// not kept dropped, the time in UTC to the millisecond.
func Clean(e Entry) Entry {
	out := Entry{Seq: e.Seq, At: e.At.UTC().Truncate(time.Millisecond), Actor: clip(e.Actor, maxActor), Token: e.Token,
		Operation: clip(e.Operation, maxOperation), Method: clip(e.Method, maxMethod), Route: clip(e.Route, maxRoute), Status: e.Status}
	for name, value := range e.IDs {
		if len(out.IDs) >= maxIDs {
			break
		}
		if v := CleanID(value); cleanName(name) && v != "" {
			if out.IDs == nil {
				out.IDs = map[string]string{}
			}
			out.IDs[name] = v
		}
	}
	return out
}

// valid is what a line read back must be; anything else is a damaged line
// and is skipped.
func valid(e Entry) bool {
	if e.Seq == 0 || e.At.IsZero() || e.Actor == "" || e.Operation == "" || e.Method == "" || e.Route == "" || e.Status < 100 || e.Status > 999 {
		return false
	}
	if len(e.Actor) > maxActor || len(e.Operation) > maxOperation || len(e.Method) > maxMethod || len(e.Route) > maxRoute || len(e.IDs) > maxIDs {
		return false
	}
	for name, value := range e.IDs {
		if !cleanName(name) || CleanID(value) != value {
			return false
		}
	}
	return true
}
