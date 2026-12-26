package mailcopy

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"time"
)

// What the broker writes of a mailbox on its own disk is a listing to the
// program, whatever is in a name.
func TestWriteListedIsReadAsAListing(t *testing.T) {
	at := time.Date(2026, 12, 26, 2, 27, 19, 0, time.UTC)
	want := []listing{
		{kind: 'd', size: 0, path: ".", time: at.Unix()},
		{kind: '-', size: 1234567, path: "cur/1.a:2,S", time: at.Unix()},
		{kind: '-', size: 0, path: "cur/2.a line\nand a \\#012 back", time: at.Unix()},
		{kind: 'h', size: 0, path: ".Sent/cur/3.a:2,S", time: at.Unix()},
		{kind: '-', size: MaxMessageBytes + 1, path: ".Entw&APw-rfe/new/ 3 .\xe9", time: -86400},
	}
	var list bytes.Buffer
	for _, l := range want {
		if err := WriteListed(&list, Listed(l.kind), l.size, time.Unix(l.time, 0), l.path); err != nil {
			t.Fatal(err)
		}
	}
	n := 0
	if err := readList(bytes.NewReader(list.Bytes()), int64(list.Len()), func(l listing) error {
		if l.offset = 0; n >= len(want) || l != want[n] {
			t.Errorf("line %d is %+v", n, l)
		}
		n++
		return nil
	}); err != nil || n != len(want) {
		t.Fatalf("%d lines: %v", n, err)
	}
}

// A message that a backup file only names is counted and named as that, unless
// it is here already, from another source. It is in the listing: its copy does
// not answer for another message with the same bytes.
func TestAMessageThatIsOnlyNamed(t *testing.T) {
	s, o := newServer(t), newOldBox(t)
	b := newBroker(t, s.server)
	o.put("cur/1.a:2,S", body(1))
	b.mustCopy(o)
	o.put("cur/3.a:2,S", body(1))
	list := listLine('h', 0, 1_700_000_100, "cur/1.a:2,") + listLine('h', 0, 1_700_000_200, ".Sent/cur/2.a:2,S") + listLine('-', int64(len(body(1))), 1_700_000_300, "cur/3.a:2,S") +
		listLine('h', 0, 1, "Odd/cur/4.a") + listLine('h', 0, 1, "dovecot-keywords") + listLine('h', 0, 1, "tmp/5.a") + listLine('h', 0, 1, "cur/"+strings.Repeat("n", MaxPathBytes))
	c, names := b.chooseFrom([]byte(list), Place{})
	want := []NotCopied{{Folder: "Sent", Date: 1_700_000_200, Reason: NotInFile}, {Folder: "Odd", Date: 1, Reason: OddPlace}, {Folder: "INBOX", Date: 1, Reason: NameTooLong}}
	for i := range b.refused {
		b.refused[i].ID = ""
	}
	if c.Total != 5 || c.Here != 1 || c.Messages != 1 || !slices.Equal(names, []string{"cur/3.a:2,S"}) || !slices.Equal(b.refused, want) {
		t.Fatalf("chosen %+v, %q, named %+v", c, names, b.refused)
	}
	b.fetch(o)
	if a, err := b.add(c.Messages); err != nil || a.Copied != 1 || a.Moved != 0 {
		t.Errorf("added %+v %v", a, err)
	}
	s.want("INBOX", 1, 1)
}

func TestKindOfAFile(t *testing.T) {
	for path, want := range map[string]Kind{
		"cur/1.a": KindMessage, "new/1.a": KindMessage, ".Sent/cur/1.a": KindMessage, ".a.b/new/1": KindMessage,
		"dovecot-keywords": KindKeywords, ".Sent/dovecot-keywords": KindKeywords,
		"Sent/cur/1.a": KindOdd, ".a/b/new/1": KindOdd,
		"tmp/1.a": KindOther, "dovecot.index": KindOther, "cur": KindOther, "cur/.hidden": KindOther, "storage/m.1": KindOther, ".Sent/maildirfolder": KindOther,
	} {
		if got := KindOf(path); got != want {
			t.Errorf("%s: %d, want %d", path, got, want)
		}
		if want := want == KindMessage || want == KindKeywords; RoundName(path) != want {
			t.Errorf("%s in a round: %v", path, !want)
		}
	}
	for path, want := range map[string]bool{"cur": true, "new": true, ".Sent/cur": true, ".Sent": false, "tmp": false, "Sent/cur": false, ".": false} {
		if FolderOf(path) != want {
			t.Errorf("the folder %s: %v", path, !want)
		}
	}
	if RoundName("../cur/1") || RoundName("cur/1\x00") || RoundName("/cur/1") {
		t.Error("a name that leads elsewhere is a round's")
	}
}
