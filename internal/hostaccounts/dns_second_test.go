package hostaccounts

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

var testSecond = DNSSecond{Address: "198.51.100.20", Name: "ns2.host.test"}

func zoneA(z pdnsZone, name string) []string {
	var out []string
	for _, set := range z.RRSets {
		if set.Name == name && set.Type == "A" {
			for _, r := range set.Records {
				out = append(out, r.Content)
			}
		}
	}
	return out
}

func TestWithoutASecondNameServerZonesStayAsTheyWere(t *testing.T) {
	s, f, a := dnsStore(t)
	enableFixture(t, s, a)
	z := f.zones["fixture.test."]
	if z.Kind != "Native" || z.Catalog != "" || z.TransferKeys != nil || len(f.transfers) != 0 {
		t.Fatalf("%+v %v", z, f.transfers)
	}
	if _, ok := f.zones[dnsCatalogZone]; ok {
		t.Fatal("a catalog was made without a second name server")
	}
}

func TestANewZoneGoesIntoTheCatalog(t *testing.T) {
	s, f, a := dnsStore(t)
	s.second = testSecond
	enableFixture(t, s, a)
	z := f.zones["fixture.test."]
	if z.Kind != "Master" || z.Catalog != dnsCatalogZone || !slices.Equal(z.TransferKeys, []string{dnsTransferKey}) {
		t.Fatalf("%+v", z)
	}
	c := f.zones[dnsCatalogZone]
	if c.Kind != "Producer" || !slices.Equal(c.TransferKeys, []string{dnsTransferKey}) {
		t.Fatalf("%+v", c)
	}
}

func TestAZoneThatCannotBeListedStillWorks(t *testing.T) {
	s, f, a := dnsStore(t)
	s.second, f.failTransfer = testSecond, "*"
	if z := enableFixture(t, s, a); !z.Hosted {
		t.Fatalf("%+v", z)
	}
	if got := f.zones["fixture.test."]; got.Kind != "Native" {
		t.Fatalf("%+v", got)
	}
}

func TestExistingZonesAreBroughtIntoTheCatalogOnce(t *testing.T) {
	s, f, a := dnsStore(t)
	enableFixture(t, s, a)
	before := f.zones["fixture.test."]
	f.zones["other.test."] = pdnsZone{Name: "other.test.", Kind: "Native"}
	f.zones["theirs.test."] = pdnsZone{Name: "theirs.test.", Kind: "Slave"}
	s.second = DNSSecond{Address: testSecond.Address, Name: "ns2.elsewhere.test"}

	// One zone that fails stops no other one.
	f.failTransfer = "other.test."
	if err := s.shareZones(context.Background()); err == nil {
		t.Fatal("a failed zone was not reported")
	}
	after := f.zones["fixture.test."]
	if after.Kind != "Master" || after.Catalog != dnsCatalogZone || after.Serial != before.Serial || len(after.RRSets) != len(before.RRSets) {
		t.Fatalf("%+v", after)
	}
	f.failTransfer = ""
	if err := s.shareZones(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.zones["theirs.test."]; got.Kind != "Slave" || got.Catalog != "" {
		t.Fatalf("a secondary zone was changed: %+v", got)
	}
	// A zone that is in line is not written again.
	n := len(f.transfers)
	if err := s.shareZones(context.Background()); err != nil || len(f.transfers) != n {
		t.Fatal(err, f.transfers)
	}
}

// The second name server's name, inside a hosted zone, has to be that
// server's address: in a new zone, and once in a zone made before.
func TestTheSecondNameServersNameGetsItsAddress(t *testing.T) {
	names := []string{"ns1.fixture.test", "ns2.fixture.test"}
	second := DNSSecond{Address: testSecond.Address, Name: names[1]}
	for _, when := range []string{"new zone", "zone made before"} {
		s, f, a := dnsStore(t)
		if when == "new zone" {
			s.second = second
		}
		if _, err := s.enableDNS(context.Background(), a.ID, EnableDNSInput{ExpectedRevision: a.Revision, Nameservers: names, Address: "203.0.113.10"}, "test operator"); err != nil {
			t.Fatal(err)
		}
		s.second = second
		if err := s.shareZones(context.Background()); err != nil {
			t.Fatal(err)
		}
		z := f.zones["fixture.test."]
		if got := zoneA(z, "ns2.fixture.test."); !slices.Equal(got, []string{second.Address}) {
			t.Fatal(when, got)
		}
		if got := zoneA(z, "ns1.fixture.test."); !slices.Equal(got, []string{"203.0.113.10"}) {
			t.Fatal(when, got)
		}
		if got := zoneA(z, "fixture.test."); !slices.Equal(got, []string{"203.0.113.10"}) {
			t.Fatal(when, got)
		}
	}
}

func TestASecondNameAWebsiteServesKeepsThisServersAddress(t *testing.T) {
	d := DNSSecond{Address: testSecond.Address, Name: "www.fixture.test"}
	if d.names("www.fixture.test", "fixture.test", nil) {
		t.Fatal("the website's www took the second server's address")
	}
	d.Name = "shop.fixture.test"
	if d.names(d.Name, "fixture.test", []string{d.Name}) || !d.names(d.Name, "fixture.test", nil) {
		t.Fatal("an alias was not told from a name server name")
	}
}

func TestDNSSecondIsAPublicAddressAndAName(t *testing.T) {
	for _, d := range []DNSSecond{{}, testSecond} {
		if !d.Valid() {
			t.Fatalf("refused %+v", d)
		}
	}
	for _, d := range []DNSSecond{{Address: "10.0.0.2", Name: "ns2.host.test"}, {Address: "198.51.100.20"}, {Name: "ns2.host.test"}, {Address: "2001:db8::1", Name: "ns2.host.test"}} {
		if d.Valid() {
			t.Fatalf("accepted %+v", d)
		}
	}
}

// PowerDNS lost its zones and the broker kept its state: a new list would have
// the second server drop the copies it holds, so none is made.
func TestALostCatalogIsNotMadeAnew(t *testing.T) {
	s, f, a := dnsStore(t)
	s.second = testSecond
	enableFixture(t, s, a)
	delete(f.zones, dnsCatalogZone)
	delete(f.zones, "fixture.test.")
	if err := s.shareZones(context.Background()); err == nil {
		t.Fatal("a lost catalog was not reported")
	}
	f.zones["new.test."] = pdnsZone{Name: "new.test.", Kind: "Native"}
	s.shareZone(context.Background(), "new.test.")
	if _, ok := f.zones[dnsCatalogZone]; ok || f.zones["new.test."].Kind != "Native" {
		t.Fatal("a new catalog was made")
	}
	if err := os.Remove(filepath.Join(s.opts.StateDir, dnsCatalogMade)); err != nil {
		t.Fatal(err)
	}
	if err := s.shareZones(context.Background()); err != nil || f.zones["new.test."].Catalog != dnsCatalogZone {
		t.Fatal(err, f.zones["new.test."])
	}
}

// An admin's own change of the second name's record stays, also while another
// zone keeps failing and passes follow one another.
func TestTheSecondNamesAddressIsPutRightOnce(t *testing.T) {
	names := []string{"ns1.fixture.test", "ns2.fixture.test"}
	s, f, a := dnsStore(t)
	if _, err := s.enableDNS(context.Background(), a.ID, EnableDNSInput{ExpectedRevision: a.Revision, Nameservers: names, Address: "203.0.113.10"}, "test operator"); err != nil {
		t.Fatal(err)
	}
	s.second = DNSSecond{Address: testSecond.Address, Name: names[1]}
	f.zones["other.test."] = pdnsZone{Name: "other.test.", Kind: "Native"}
	f.failTransfer = "other.test."
	if err := s.shareZones(context.Background()); err == nil {
		t.Fatal("a failed zone was not reported")
	}
	z := f.zones["fixture.test."]
	for i, set := range z.RRSets {
		if set.Name == "ns2.fixture.test." && set.Type == "A" {
			z.RRSets[i].Records = []pdnsRecord{{Content: "203.0.113.99"}}
		}
	}
	f.zones["fixture.test."] = z
	s.shareZones(context.Background())
	if got := zoneA(f.zones["fixture.test."], "ns2.fixture.test."); !slices.Equal(got, []string{"203.0.113.99"}) {
		t.Fatal(got)
	}
}
