package zonefile

import (
	"net/netip"
	"strings"
	"testing"
	"time"
)

// FuzzRead feeds Read arbitrary text. It must never panic or run long, and
// what it gives must come from the text: no more records than it has lines
// ($GENERATE makes many of one, $INCLUDE brings a file's), each name and
// type once with values, and an address that is one or is empty.
func FuzzRead(f *testing.F) {
	f.Add(load(f, "cpanel.db"))
	f.Add(load(f, "cloudflare.txt"))
	f.Add("$ORIGIN example.com.\n@ 1h IN MX 10 mail\nmail A 192.0.2.1\n*.x TXT ( \"a\" ; c\n \"b\\\"\" )\n")
	f.Add("a TYPE1 \\# 4 c0000201\nb CLASS3 TYPE16 \\# 2 0161\nc HTTPS 1 . alpn=h2\n")
	f.Add("()$GEN(\n)ERATE 1-65535/1 h${0,255,d} A 192.0.2.1\n$INCLUDE /etc/passwd\n")
	f.Fuzz(func(t *testing.T, text string) {
		began := time.Now()
		sets, err := Read(text, "example.com")
		if took := time.Since(began); took > 5*time.Second {
			t.Fatalf("took %v", took)
		}
		if err != nil {
			if sets != nil {
				t.Fatal("a refused text gave records")
			}
			return
		}
		values, seen := 0, map[string]bool{}
		for _, s := range sets {
			values += len(s.Values)
			key := s.Name + " " + s.Type
			if s.Outside {
				key = "outside " + key
			}
			if s.Name == "" && !s.Outside || s.Type == "" || len(s.Values) == 0 || seen[key] {
				t.Fatalf("%+v", s)
			}
			seen[key] = true
			if !s.Outside && (s.Name == "example.com." || strings.HasSuffix(s.Name, ".") && !strings.HasSuffix(s.Name, `\.`)) {
				t.Fatalf("name %q", s.Name)
			}
			if s.Type == "A" || s.Type == "AAAA" {
				for _, v := range s.Values {
					if ip, err := netip.ParseAddr(v); !s.Broken && v != "" && (err != nil || ip.Is4() != (s.Type == "A")) {
						t.Fatalf("%s %q", s.Type, v)
					}
				}
			}
		}
		if lines := strings.Count(text, "\n") + 1; values > lines || values > MaxRecords {
			t.Fatalf("%d values from %d lines", values, lines)
		}
	})
}
