package activitylog

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// previousEntry is a line as the release from before Admin, AccessKey,
// TokenID and TokenName reads it: it knows no other field.
type previousEntry struct {
	Seq       uint64            `json:"seq"`
	At        time.Time         `json:"at"`
	Actor     string            `json:"actor"`
	Token     bool              `json:"token,omitempty"`
	Operation string            `json:"operation"`
	Method    string            `json:"method"`
	Route     string            `json:"route"`
	IDs       map[string]string `json:"ids,omitempty"`
	Variant   string            `json:"variant,omitempty"`
	Status    int               `json:"status"`
	Count     int               `json:"count,omitempty"`
	Since     time.Time         `json:"since,omitzero"`
	Skipped   int               `json:"skipped,omitempty"`
}

func previousReads(t *testing.T, line string) previousEntry {
	t.Helper()
	var e previousEntry
	d := json.NewDecoder(strings.NewReader(line))
	d.DisallowUnknownFields()
	if err := d.Decode(&e); err != nil {
		t.Fatalf("the previous release skips %s: %v", line, err)
	}
	if len(e.IDs) > maxIDs {
		t.Fatalf("the previous release skips %s: too many ids", line)
	}
	for name, value := range e.IDs {
		if !cleanName(name) || CleanID(value) != value {
			t.Fatalf("the previous release skips %s: id %q", line, name)
		}
	}
	return e
}

// A rollback keeps the panel's state: the older release reads every line
// written since, numbers its own after them, and after the next upgrade all
// of them are listed with who made each.
func TestThePreviousReleaseReadsEveryLine(t *testing.T) {
	s, _ := openTest(t)
	// The longest name a token can have, in characters of four bytes.
	name := strings.Repeat("𝔅", 64)
	key, admin, token := change(200, "a"), change(200, "b"), change(200, "c")
	key.AccessKey = true
	admin.Admin = "root"
	token.Token, token.TokenID, token.TokenName = true, "0123456789abcdef0123456789abcdef", name
	// The repeat rewrites the last line.
	for _, e := range []Entry{key, admin, token, token} {
		s.Record(e)
	}
	s.Sync()
	var last uint64
	written := lines(t, s)
	if len(written) != 3 {
		t.Fatalf("lines: %v", written)
	}
	for _, line := range written {
		last = max(last, previousReads(t, line).Seq)
	}
	// The older release's own change.
	older, err := json.Marshal(previousEntry{Seq: last + 1, At: at(time.Minute), Actor: "local-operator", Operation: "op", Method: "POST", Route: "/r", Status: 200})
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(s.dir, currentFile), os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(append(older, '\n')); err != nil || f.Close() != nil {
		t.Fatal(err)
	}
	again, err := Open(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	again.Record(admin)
	again.Sync()
	page, err := again.List(Query{})
	if err != nil || !slices.Equal(seqs(page.Items), []uint64{5, 4, 3, 2, 1}) {
		t.Fatalf("%v %v", seqs(page.Items), err)
	}
	got := page.Items
	if got[0].Admin != "root" || got[1].Admin != "" || got[2].TokenName != name || got[2].TokenID != token.TokenID || got[2].Count != 2 ||
		got[3].Admin != "root" || !got[4].AccessKey {
		t.Fatalf("%+v", got)
	}
	for _, e := range got {
		for id := range e.IDs {
			if strings.HasPrefix(id, whoPrefix) {
				t.Fatalf("a reserved id was listed: %v", e.IDs)
			}
		}
	}
}

// No id of a change may pass for who made it, and ids that fill the line
// are not pushed past what the previous release reads.
func TestReservedAndFullIDs(t *testing.T) {
	e := change(200, "a")
	e.IDs = map[string]string{"by_admin": "intruder", "by_token_name": "eA", "account_id": "a"}
	if got := Clean(e); len(got.IDs) != 1 || got.IDs["account_id"] != "a" {
		t.Fatalf("kept %v", got.IDs)
	}
	for n := 1; n <= maxIDs; n++ {
		e = change(200, "a")
		e.Seq, e.IDs = 1, map[string]string{}
		for i := range n {
			e.IDs["id"+strings.Repeat("x", i)] = "v"
		}
		e.Admin, e.TokenID, e.TokenName = "root", "0123456789abcdef0123456789abcdef", strings.Repeat("é", 128)
		line, err := json.Marshal(toLine(Clean(e)))
		if err != nil {
			t.Fatal(err)
		}
		got := previousReads(t, string(bytes.TrimSpace(line)))
		if got.IDs["id"] != "v" {
			t.Fatalf("%d: the change's own ids were dropped: %v", n, got.IDs)
		}
	}
}
