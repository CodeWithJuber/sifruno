package activitylog

import (
	"encoding/base64"
	"maps"
	"net/netip"
	"strconv"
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
	// "admin:<name> as customer:<name>". The panel's own work has none of
	// these: "automatic" (a deploy) or "ai-help" (a PHP limit it raised).
	Actor string `json:"actor"`
	// Token is true when the change came with an API token, not a session.
	Token bool `json:"token,omitempty"`
	// Which admin or token is behind "local-operator": the signed-in admin's
	// username, or AccessKey for a session opened with the access key, or the
	// API token's ID and its name as it was then (never the token or any part
	// of it). Entries written before these have none. In the file they are
	// ids under reserved names (toLine), not fields of their own.
	Admin     string `json:"-"`
	AccessKey bool   `json:"-"`
	TokenID   string `json:"-"`
	TokenName string `json:"-"`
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
	// Variant is a fixed word the change's handler added, from a list the
	// API keeps per operation ("suspended", "active"): what a body said
	// that the address does not.
	Variant string `json:"variant,omitempty"`
	// Status is the HTTP status the panel answered.
	Status int `json:"status"`
	// Address is the internet address a sign-in came from; only the record of
	// sign-ins has it. A release from before that record never reads its
	// files, so this one can be a field of its own.
	Address string `json:"address,omitempty"`
	// Count is how many times the same change was made in a row (the
	// store folds repeats into one line); 0 and 1 both mean once. At is the
	// latest of them and Since the first. The store sets both.
	Count int       `json:"count,omitempty"`
	Since time.Time `json:"since,omitzero"`
	// Skipped is how many changes by the same customer login before this
	// one were not written: too many in a short time. The store sets it.
	Skipped int `json:"skipped,omitempty"`
}

// Times is how many times the entry's change was made: Count, or 1.
func (e Entry) Times() int { return max(e.Count, 1) }

// First is when the entry's run of repeats began: Since, or At.
func (e Entry) First() time.Time {
	if e.Since.IsZero() {
		return e.At
	}
	return e.Since
}

// same reports whether two entries are the same change: everything but
// when, how often, and what was skipped before it.
func same(a, b Entry) bool {
	if a.Actor != b.Actor || a.Token != b.Token || a.Admin != b.Admin || a.AccessKey != b.AccessKey ||
		a.TokenID != b.TokenID || a.TokenName != b.TokenName || a.Operation != b.Operation || a.Method != b.Method || a.Route != b.Route ||
		a.Variant != b.Variant || a.Address != b.Address || a.Status != b.Status || len(a.IDs) != len(b.IDs) {
		return false
	}
	for k, v := range a.IDs {
		if w, ok := b.IDs[k]; !ok || w != v {
			return false
		}
	}
	return true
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
	maxTokenName = 256 // bytes: a token's name is at most 64 characters
	maxVariant   = 32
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

// cleanTokenName returns a token's name as the record keeps it: on one line
// and bounded, and not at all when someone named a token after a token.
func cleanTokenName(v string) string {
	if strings.Contains(strings.ToLower(v), tokenPrefix) {
		return ""
	}
	return clip(v, maxTokenName)
}

// cleanAddress returns an IP address in its usual form, or "" for anything
// else.
func cleanAddress(v string) string {
	a, err := netip.ParseAddr(v)
	if err != nil {
		return ""
	}
	return a.WithZone("").Unmap().String()
}

// CleanVariant returns the word as the record keeps it, or "" when it is
// not kept: 1 to 32 lower-case letters, digits or '-'.
func CleanVariant(v string) string {
	if v == "" || len(v) > maxVariant {
		return ""
	}
	for _, c := range v {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return ""
		}
	}
	return v
}

// CleanIDName reports whether a name may name an id: 1 to 32 letters,
// digits or '_'.
func CleanIDName(v string) bool { return cleanName(v) }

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
// not kept dropped, the time in UTC to the millisecond. Count, Since and
// Skipped are the store's to set and are dropped.
func Clean(e Entry) Entry {
	out := Entry{Seq: e.Seq, At: e.At.UTC().Truncate(time.Millisecond), Actor: clip(e.Actor, maxActor), Token: e.Token,
		Admin: CleanID(e.Admin), AccessKey: e.AccessKey, TokenID: CleanID(e.TokenID), TokenName: cleanTokenName(e.TokenName),
		Operation: clip(e.Operation, maxOperation), Method: clip(e.Method, maxMethod), Route: clip(e.Route, maxRoute),
		Variant: CleanVariant(e.Variant), Address: cleanAddress(e.Address), Status: e.Status}
	for name, value := range e.IDs {
		if len(out.IDs) >= maxIDs {
			break
		}
		if v := CleanID(value); cleanName(name) && !strings.HasPrefix(name, whoPrefix) && v != "" {
			if out.IDs == nil {
				out.IDs = map[string]string{}
			}
			out.IDs[name] = v
		}
	}
	return out
}

// A line of the file keeps who made the change among its ids, under names
// that start with whoPrefix, which no other id may use. A release from
// before these refuses a line with a field it does not know, and after a
// rollback would hide the change and give its number to another, which
// the next upgrade then shows only one of. It reads any id, so the line
// stays one it can read: within maxIDs, values as CleanID keeps them. A
// token's name is free text, so it is kept as base64url, cut into values
// of at most maxIDValue.
const (
	whoPrefix    = "by_"
	whoAdmin     = whoPrefix + "admin"
	whoAccessKey = whoPrefix + "access_key"
	whoTokenID   = whoPrefix + "token"
	whoTokenName = whoPrefix + "token_name" // then "2", "3"
)

// toLine returns a cleaned entry as its line holds it. A token's name that
// does not fit beside the other ids is left out; its ID stays.
func toLine(e Entry) Entry {
	who := map[string]string{}
	if e.Admin != "" {
		who[whoAdmin] = e.Admin
	}
	if e.AccessKey {
		who[whoAccessKey] = "true"
	}
	if e.TokenID != "" {
		who[whoTokenID] = e.TokenID
	}
	if len(e.IDs)+len(who) > maxIDs {
		return e
	}
	name := map[string]string{}
	for rest, n := base64.RawURLEncoding.EncodeToString([]byte(e.TokenName)), 1; rest != ""; n++ {
		size := min(len(rest), maxIDValue)
		name[tokenNamePart(n)], rest = rest[:size], rest[size:]
	}
	if len(e.IDs)+len(who)+len(name) <= maxIDs {
		maps.Copy(who, name)
	}
	if len(who) > 0 {
		maps.Copy(who, e.IDs)
		e.IDs = who
	}
	return e
}

// fromLine takes who made the change back out of a line's ids. ok is false
// when what is there is not what toLine writes.
func fromLine(e Entry) (Entry, bool) {
	var encoded strings.Builder
	for n := 1; e.IDs[tokenNamePart(n)] != ""; n++ {
		encoded.WriteString(e.IDs[tokenNamePart(n)])
		delete(e.IDs, tokenNamePart(n))
	}
	name, err := base64.RawURLEncoding.DecodeString(encoded.String())
	if err != nil {
		return e, false
	}
	e.Admin, e.AccessKey, e.TokenID, e.TokenName = e.IDs[whoAdmin], e.IDs[whoAccessKey] == "true", e.IDs[whoTokenID], string(name)
	delete(e.IDs, whoAdmin)
	delete(e.IDs, whoAccessKey)
	delete(e.IDs, whoTokenID)
	if len(e.IDs) == 0 {
		e.IDs = nil
	}
	return e, true
}

func tokenNamePart(n int) string {
	if n == 1 {
		return whoTokenName
	}
	return whoTokenName + strconv.Itoa(n)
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
	if e.Admin != CleanID(e.Admin) || e.TokenID != CleanID(e.TokenID) || e.TokenName != cleanTokenName(e.TokenName) {
		return false
	}
	if e.Variant != CleanVariant(e.Variant) || e.Address != cleanAddress(e.Address) || e.Count < 0 || e.Count == 1 || e.Skipped < 0 || (!e.Since.IsZero() && (e.Count == 0 || e.Since.After(e.At))) {
		return false
	}
	for name, value := range e.IDs {
		if !cleanName(name) || CleanID(value) != value {
			return false
		}
	}
	return true
}
