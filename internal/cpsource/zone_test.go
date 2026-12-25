package cpsource

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"sifruno/internal/zonefile"
)

func zoneAnswer(zone, text string) string {
	b, _ := json.Marshal(map[string]any{"metadata": map[string]any{"command": "export_zone_files", "version": 1, "result": 1, "reason": "OK"},
		"data": map[string]any{"payload": []map[string]any{{"zone": "other.example.test", "text_b64": "b3RoZXI="}, {"zone": zone, "text_b64": base64.StdEncoding.EncodeToString([]byte(text))}}}})
	return string(b)
}

func TestZoneOfTheOldServer(t *testing.T) {
	command, err := ZoneCommand("shop.example.test")
	if err != nil || command != "/usr/local/cpanel/bin/whmapi1 --output=json export_zone_files zone=shop.example.test" {
		t.Fatalf("command: %q %v", command, err)
	}
	const zone = "$TTL 14400\nmail IN A 192.0.2.10\n"
	for name, answer := range map[string]string{"as documented": zoneAnswer("shop.example.test", zone), "with a dot": zoneAnswer("Shop.example.test.", zone),
		"the result as text": strings.Replace(zoneAnswer("shop.example.test", zone), `"result":1`, `"result":"1"`, 1)} {
		if got, err := ParseZone([]byte(answer), "shop.example.test"); err != nil || got != zone {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
	// A server that is too old, or whose DNS role is off, says so.
	_, err = ParseZone([]byte(`{"metadata":{"result":0,"reason":"Unknown app \u001b[31m(\u201cexport_zone_files\u201d) requested."}}`), "shop.example.test")
	var refused *ZoneError
	if !errors.As(err, &refused) || strings.Contains(refused.Reason, "\x1b") {
		t.Fatalf("refused: %v", err)
	}
	if note := ZoneNotKept(ZoneFailure(err)); !strings.Contains(note, "(it answered: Unknown app [31m(\u201cexport_zone_files\u201d) requested).") {
		t.Errorf("note: %s", note)
	}
	for _, bad := range []string{``, `{`, `whmapi1: refused to run`, `{}`, `{"metadata":{"result":1}}`, zoneAnswer("other.example.test", zone), zoneAnswer("shop.example.test", " "),
		strings.Replace(zoneAnswer("shop.example.test", zone), `"text_b64":"JF`, `"text_b64":"!!`, 1)} {
		if _, err := ParseZone([]byte(bad), "shop.example.test"); !errors.Is(err, ErrOutput) {
			t.Errorf("%.80q: %v", bad, err)
		}
	}
	full := strings.Repeat("x", MaxZone)
	if got, err := ParseZone([]byte(zoneAnswer("shop.example.test", full)), "shop.example.test"); err != nil || got != full {
		t.Errorf("a full zone: %v", err)
	}
	for _, size := range []int{1, 2, 3, 4, 1 << 20} {
		if _, err := ParseZone([]byte(zoneAnswer("shop.example.test", full+strings.Repeat("x", size))), "shop.example.test"); !errors.Is(err, ErrZoneTooLarge) {
			t.Errorf("%d bytes past the bound: %v", size, err)
		}
	}
	// What a move keeps is what an import takes.
	if MaxZone != zonefile.MaxBytes {
		t.Error("a kept zone may be larger than the import reads")
	}
}
