package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

func actionsOf(z DNSZone) []string {
	out := []string{}
	for _, e := range z.Recent {
		out = append(out, e.Action)
	}
	return out
}

// Signing and stopping: one key and its DS record come and go, the records
// stay as they are but for the serial, and each change is journaled once.
func TestSignDNSAndStop(t *testing.T) {
	s, f, a := dnsStore(t)
	ctx := context.Background()
	z := enableFixture(t, s, a)
	if z.Signed || z.Keys != nil {
		t.Fatalf("a new zone is signed: %+v", z)
	}
	signed, err := s.signDNS(ctx, a.ID, SignDNSInput{a.Revision, z.Serial}, "test operator")
	if err != nil || !signed.Signed || len(signed.Keys) != 1 || signed.Serial != z.Serial+1 {
		t.Fatalf("%+v %v", signed, err)
	}
	if k := signed.Keys[0]; k.KeyTag != 50001 || k.Algorithm != 13 || k.Flags != 257 || k.Digest != strings.Repeat("01", 32) || !k.valid() {
		t.Fatalf("%+v", k)
	}
	if len(signed.RecordSets) != len(z.RecordSets) {
		t.Fatalf("signing changed the records: %+v", signed.RecordSets)
	}
	// The page's old serial is refused, for signing as for any change.
	for _, err := range []error{
		func() error {
			_, err := s.signDNS(ctx, a.ID, SignDNSInput{a.Revision, z.Serial}, "test operator")
			return err
		}(),
		func() error {
			_, err := s.unsignDNS(ctx, a.ID, UnsignDNSInput{a.Revision, z.Serial}, "test operator")
			return err
		}(),
		func() error {
			_, err := s.signDNS(ctx, a.ID, SignDNSInput{a.Revision + 1, signed.Serial}, "test operator")
			return err
		}(),
	} {
		if !errors.Is(err, ErrConflict) {
			t.Fatal(err)
		}
	}
	// A signed zone is answered as it is: no new key, serial or journal row.
	again, err := s.signDNS(ctx, a.ID, SignDNSInput{a.Revision, signed.Serial}, "test operator")
	if err != nil || again.Serial != signed.Serial || again.Keys[0] != signed.Keys[0] || len(again.Recent) != 2 || f.signs != 1 {
		t.Fatalf("%+v %v", again, err)
	}
	// Its records change as before, and it stays signed with the same key.
	changed, err := s.setDNSRecords(ctx, a.ID, DNSRecordsInput{ExpectedRevision: a.Revision, ExpectedSerial: signed.Serial, Name: "_dmarc", Type: "TXT", TTL: 300, Values: []string{"v=DMARC1; p=none"}}, "test operator")
	if err != nil || !changed.Signed || changed.Keys[0] != signed.Keys[0] {
		t.Fatalf("%+v %v", changed, err)
	}
	off, err := s.unsignDNS(ctx, a.ID, UnsignDNSInput{a.Revision, changed.Serial}, "test operator")
	if err != nil || off.Signed || off.Keys != nil || !off.Hosted || len(off.RecordSets) != len(changed.RecordSets) {
		t.Fatalf("%+v %v", off, err)
	}
	still, err := s.unsignDNS(ctx, a.ID, UnsignDNSInput{a.Revision, off.Serial}, "test operator")
	if err != nil || still.Serial != off.Serial {
		t.Fatalf("%+v %v", still, err)
	}
	if got := actionsOf(still); !slices.Equal(got, []string{"enabled", "signed", "set", "unsigned"}) || still.Recent[1].Actor != "test operator" {
		t.Fatalf("%q", got)
	}
	// Signed again, the zone has another key: the old DS record fits it no more.
	back, err := s.signDNS(ctx, a.ID, SignDNSInput{a.Revision, still.Serial}, "test operator")
	if err != nil || back.Keys[0].Digest == signed.Keys[0].Digest {
		t.Fatalf("%+v %v", back, err)
	}
}

func TestSignDNSRefusals(t *testing.T) {
	s, f, a := dnsStore(t)
	ctx := context.Background()
	if _, err := s.signDNS(ctx, a.ID, SignDNSInput{a.Revision, 1}, "test operator"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no zone: %v", err)
	}
	z := enableFixture(t, s, a)
	for name, call := range map[string]func() error{
		"no revision": func() error { _, err := s.signDNS(ctx, a.ID, SignDNSInput{0, z.Serial}, "admin"); return err },
		"no serial":   func() error { _, err := s.signDNS(ctx, a.ID, SignDNSInput{a.Revision, 0}, "admin"); return err },
		"no actor":    func() error { _, err := s.unsignDNS(ctx, a.ID, UnsignDNSInput{a.Revision, z.Serial}, ""); return err },
		"no account id": func() error {
			_, err := s.unsignDNS(ctx, "example.com", UnsignDNSInput{a.Revision, z.Serial}, "admin")
			return err
		},
	} {
		if err := call(); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if f.signs != 0 {
		t.Fatal("a refused request reached PowerDNS")
	}
	// PowerDNS did not confirm: the journal says so after the change's own row.
	f.failSign = ErrUnavailable
	if _, err := s.signDNS(ctx, a.ID, SignDNSInput{a.Revision, z.Serial}, "admin"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	f.failSign = nil
	z, err := s.dnsZone(ctx, a.ID)
	if err != nil || z.Signed || !slices.Equal(actionsOf(z), []string{"enabled", "signed", "failed"}) {
		t.Fatalf("%+v %v", z, err)
	}
	// A signed zone whose keys cannot be read is not shown as one without.
	if z, err = s.signDNS(ctx, a.ID, SignDNSInput{a.Revision, z.Serial}, "admin"); err != nil {
		t.Fatal(err)
	}
	f.failKeys = ErrUnavailable
	if _, err = s.dnsZone(ctx, a.ID); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	f.failKeys = nil
	// Removing the zone takes its keys along.
	if _, err = s.disableDNS(ctx, a.ID, DisableDNSInput{a.Revision, z.Serial}, "admin"); err != nil || len(f.keys) != 0 {
		t.Fatalf("%v %v", err, f.keys)
	}
}

// A suspended account's zone may stop being signed, but not start.
func TestSignDNSForASuspendedAccount(t *testing.T) {
	s, _, live := dnsLiveStore(t)
	ctx := context.Background()
	z, err := s.enableDNS(ctx, live.ID, EnableDNSInput{ExpectedRevision: live.Revision, Nameservers: testNameservers, Address: "203.0.113.10"}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if z, err = s.signDNS(ctx, live.ID, SignDNSInput{live.Revision, z.Serial}, "admin"); err != nil {
		t.Fatal(err)
	}
	held, err := s.setState(ctx, live.ID, StateInput{State: "suspended", Reason: "Synthetic", ExpectedRevision: live.Revision}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if z, err = s.unsignDNS(ctx, live.ID, UnsignDNSInput{held.Revision, z.Serial}, "admin"); err != nil || z.Signed {
		t.Fatalf("%+v %v", z, err)
	}
	if _, err = s.signDNS(ctx, live.ID, SignDNSInput{held.Revision, z.Serial}, "admin"); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
}

// The keys a DS record may name, from PowerDNS's list of a zone whose keys
// were also changed by hand; and nothing at all from one not in its form.
func TestDNSSigningKeysReadPowerDNSsList(t *testing.T) {
	csk, ksk, zsk, inactive, hidden := testKey(1), testKey(2), testKey(3), testKey(4), testKey(5)
	ksk.KeyType = "ksk"
	zsk.KeyType, zsk.DNSKey, zsk.DS = "zsk", strings.Replace(zsk.DNSKey, "257", "256", 1), nil
	inactive.Active, hidden.Published = false, false
	keys, err := dnsSigningKeys([]pdnsKey{csk, ksk, zsk, inactive, hidden})
	if err != nil || len(keys) != 2 || keys[0].KeyTag != 50001 || keys[1].KeyTag != 50002 {
		t.Fatalf("%+v %v", keys, err)
	}
	if keys, err = dnsSigningKeys([]pdnsKey{inactive}); err != nil || len(keys) != 0 {
		t.Fatalf("%+v %v", keys, err)
	}
	upper := testKey(171)
	upper.DS[0] = strings.ToUpper(upper.DS[0])
	if keys, err = dnsSigningKeys([]pdnsKey{upper}); err != nil || keys[0].Digest != strings.Repeat("ab", 32) {
		t.Fatalf("%+v %v", keys, err)
	}
	for name, spoil := range map[string]func(*pdnsKey){
		"no DNSKEY":        func(k *pdnsKey) { k.DNSKey = "" },
		"another protocol": func(k *pdnsKey) { k.DNSKey = strings.Replace(k.DNSKey, "257 3", "257 2", 1) },
		"not base64":       func(k *pdnsKey) { k.DNSKey = "257 3 13 ****" },
		"flags too large":  func(k *pdnsKey) { k.DNSKey = strings.Replace(k.DNSKey, "257", "65536", 1) },
		"no algorithm": func(k *pdnsKey) {
			k.DNSKey = strings.Replace(k.DNSKey, " 13 ", " 0 ", 1)
			k.DS = []string{"1 0 2 " + strings.Repeat("a", 64)}
		},
		"no SHA-256 DS":        func(k *pdnsKey) { k.DS = k.DS[1:] },
		"no DS":                func(k *pdnsKey) { k.DS = nil },
		"DS of another key":    func(k *pdnsKey) { k.DS[0] = "50001 8 2 " + strings.Repeat("a", 64) },
		"DS cut short":         func(k *pdnsKey) { k.DS[0] = "50001 13 2 abcd" },
		"DS that is not a hex": func(k *pdnsKey) { k.DS[0] = "50001 13 2 " + strings.Repeat("z", 64) },
		"key tag too large":    func(k *pdnsKey) { k.DS[0] = "65536 13 2 " + strings.Repeat("a", 64) },
	} {
		k := testKey(1)
		spoil(&k)
		if keys, err := dnsSigningKeys([]pdnsKey{k}); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: %+v %v", name, keys, err)
		}
	}
	if _, err = dnsSigningKeys(slices.Repeat([]pdnsKey{csk}, maxDNSKeys+1)); !errors.Is(err, ErrUnavailable) {
		t.Fatal("more keys than a zone has were read")
	}
}

// The client takes keys only with a signed, hosted zone, and only whole ones.
func TestClientChecksASignedZone(t *testing.T) {
	keys, _ := dnsSigningKeys([]pdnsKey{testKey(1)})
	id := strings.Repeat("a", 32)
	good := DNSZone{Available: true, Domain: "fixture.test", Hosted: true, Serial: 1, RecordSets: []DNSRecordSet{}, Recent: []DNSEvent{}, Signed: true, Keys: keys}
	if _, err := checkedDNSZone(good, id); err != nil {
		t.Fatal(err)
	}
	byHand := good
	byHand.Keys = nil
	if _, err := checkedDNSZone(byHand, id); err != nil {
		t.Fatal(err)
	}
	for name, spoil := range map[string]func(*DNSZone){
		"keys of an unsigned zone":  func(z *DNSZone) { z.Signed = false },
		"a signed zone not hosted":  func(z *DNSZone) { z.Hosted, z.Serial = false, 0 },
		"a digest in capitals":      func(z *DNSZone) { z.Keys[0].Digest = strings.Repeat("AB", 32) },
		"a digest that is none":     func(z *DNSZone) { z.Keys[0].Digest = "x" },
		"a public key that is none": func(z *DNSZone) { z.Keys[0].PublicKey = "Private-key-format: v1.2" },
		"seventeen keys":            func(z *DNSZone) { z.Keys = slices.Repeat(z.Keys, maxDNSKeys+1) },
	} {
		z := good
		z.Keys = slices.Clone(good.Keys)
		spoil(&z)
		if _, err := checkedDNSZone(z, id); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// What the broker writes has no field a private key could be in.
	raw, _ := json.Marshal(good)
	if strings.Contains(strings.ToLower(string(raw)), "priv") {
		t.Fatalf("%s", raw)
	}
}
