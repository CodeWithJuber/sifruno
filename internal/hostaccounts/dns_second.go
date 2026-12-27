package hostaccounts

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// A second name server (install.sh --dns-second) copies every zone from
// this PowerDNS. A catalog zone (RFC 9432) carries the list of zones to it,
// so a zone removed here goes there too, and only the installer's transfer
// key (TSIG) is given a copy. The broker keeps each zone in the catalog and
// tied to that key; the key itself it never reads: the installer puts it in
// PowerDNS. Nothing here runs without --dns-second.

const (
	// The catalog's name and the transfer key's are fixed; install.sh and
	// nameserver.sh name the same ones (a test checks they agree).
	dnsCatalogZone = "catalog.sifruno.invalid."
	dnsTransferKey = "sifruno-transfer."

	secondRetry = 30 * time.Second
	secondEvery = time.Hour

	// dnsCatalogMade is a file in the broker's state: the catalog was made.
	dnsCatalogMade = "second-catalog"
)

// DNSSecond is the second name server: its public IPv4 address and the name
// server name that is its own (--dns-ns2). The zero value is none.
type DNSSecond struct{ Address, Name string }

// Valid is whether d is none, or an address and a name a zone may hold.
func (d DNSSecond) Valid() bool {
	return d == DNSSecond{} || ValidDNSZoneAddress(d.Address) && ValidDNSNameserver(d.Name)
}

// names says whether name, in domain's zone, is the second server's own, so
// that its address there is that server's. A name the website or the panel
// serves is not: its address stays this server's.
func (d DNSSecond) names(name, domain string, served []string) bool {
	return d.Address != "" && name == d.Name && dnsUnder(name, domain) &&
		name != domain && name != "www."+domain && !slices.Contains(served, name)
}

// ensureCatalog makes the catalog zone, or ties an existing one to the key.
//
// One that was made before and is gone means PowerDNS lost its zones (the
// second server may hold the only copy of them). A new, emptier list would
// have it drop them all, so none is made until an admin says so.
func (s *store) ensureCatalog(ctx context.Context) error {
	z, hosted, err := s.dns.Zone(ctx, dnsCatalogZone)
	if err != nil {
		return err
	}
	made := filepath.Join(s.opts.StateDir, dnsCatalogMade)
	if !hosted {
		if _, err := os.Lstat(made); !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("PowerDNS no longer has the list of zones it gave the second name server, so no new one is made: the second server keeps its copies. Restore /var/lib/pdns, or, to have it drop what is not hosted here, remove %s", made)
		}
		set := func(typ, content string) pdnsRRSet {
			return pdnsRRSet{Name: dnsCatalogZone, Type: typ, TTL: dnsDefaultTTL, ChangeType: "REPLACE", Records: []pdnsRecord{{Content: content}}}
		}
		// The second server asks again after the SOA's 60 seconds when a
		// NOTIFY is lost. RFC 9432 gives the NS set this form.
		// Its serial starts at the time, as PowerDNS writes it later on: one
		// that started higher and came down would leave a second server
		// that copied it in between with a copy it never replaces.
		err := s.dns.CreateZone(ctx, pdnsZone{Name: dnsCatalogZone, Kind: "Producer", SOAEditAPI: "EPOCH", Nameservers: []string{}, TransferKeys: []string{dnsTransferKey},
			RRSets: []pdnsRRSet{set("SOA", "invalid. invalid. 0 60 30 2419200 3600"), set("NS", "invalid.")}})
		if err != nil {
			return err
		}
		return os.WriteFile(made, nil, 0o600)
	}
	if err := os.WriteFile(made, nil, 0o600); err != nil {
		return err
	}
	if z.Kind == "Producer" && slices.Equal(z.TransferKeys, []string{dnsTransferKey}) {
		return nil
	}
	return s.dns.Transfer(ctx, dnsCatalogZone, "Producer", "")
}

// joinCatalog puts one zone in the catalog and ties it to the key. One that
// is so already is left alone: the second server takes a zone listed anew as
// another zone and drops its copy first. A zone someone made here as a
// secondary is none of Sifruno's.
func (s *store) joinCatalog(ctx context.Context, z pdnsZone) error {
	switch {
	case z.Kind == "Master" && z.Catalog == dnsCatalogZone && slices.Equal(z.TransferKeys, []string{dnsTransferKey}):
		return nil
	case z.Kind != "Native" && z.Kind != "Master":
		return nil
	}
	return s.dns.Transfer(ctx, z.Name, "Master", dnsCatalogZone)
}

// addressedZone notes, under dnsMu, that a zone's second name has been seen
// to since the broker started.
func (s *store) addressedZone(name string) {
	if s.addressed == nil {
		s.addressed = map[string]bool{}
	}
	s.addressed[name] = true
}

// shareZone is a new zone's way into the catalog. A failure leaves the zone
// as it works here, for the next pass of keepSecond.
func (s *store) shareZone(ctx context.Context, name string) {
	if s.second.Address == "" {
		return
	}
	err := s.ensureCatalog(ctx)
	if err == nil {
		var z pdnsZone
		var hosted bool
		if z, hosted, err = s.dns.Zone(ctx, name); err == nil && hosted {
			if err = s.joinCatalog(ctx, z); err == nil {
				// A new zone has the second name's address already.
				s.addressedZone(name)
			}
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "sifruno broker: %s is not yet listed for the second name server; the zone works here, and the broker tries again within an hour\n", name)
	}
}

// keepSecond brings the zones into line: at the broker's start, so also
// after an update or after the option was added, and every hour for what a
// pass or shareZone could not do. The second name's address is put right once
// in each zone while this broker runs, so that an admin's later change of
// that record is not undone. A restart of the broker puts it right once more.
func (s *store) keepSecond(ctx context.Context) {
	said := false
	for {
		wait := secondEvery
		if failed := s.shareZones(ctx); failed != nil {
			wait = secondRetry
			if !said {
				fmt.Fprintln(os.Stderr, "sifruno broker: the zones could not all be listed for the second name server; each works here, and the broker tries again:", failed)
				said = true
			}
		} else {
			said = false
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// shareZones is one pass, a zone at a time, each under dnsMu so that no
// change to it runs meanwhile. A zone that fails does not stop the others.
func (s *store) shareZones(ctx context.Context) error {
	work, cancel := context.WithTimeout(ctx, pdnsTimeout)
	names, err := s.dns.Zones(work)
	if err == nil {
		err = s.ensureCatalog(work)
	}
	cancel()
	// Without --dns there is no key, and nothing to keep.
	if errors.Is(err, ErrDNSOff) {
		return nil
	}
	if err != nil {
		return err
	}
	var failed error
	for _, name := range names {
		if name == dnsCatalogZone || ctx.Err() != nil {
			continue
		}
		if err := s.shareOne(ctx, name); err != nil {
			failed = fmt.Errorf("%s: %w", name, err)
		}
	}
	return failed
}

func (s *store) shareOne(ctx context.Context, name string) error {
	s.dnsMu.Lock()
	defer s.dnsMu.Unlock()
	work, cancel := context.WithTimeout(ctx, pdnsTimeout*3)
	defer cancel()
	z, hosted, err := s.dns.Zone(work, name)
	if err != nil || !hosted {
		return err
	}
	if err = s.joinCatalog(work, z); err != nil || s.addressed[name] {
		return err
	}
	if err = s.secondAddress(work, z); err == nil {
		s.addressedZone(name)
	}
	return err
}

// secondAddress gives the second name's A record that server's address in
// the zone of an account that holds the name: the one record a pass changes.
// A CNAME there is someone's own choice and stays.
func (s *store) secondAddress(ctx context.Context, z pdnsZone) error {
	abs := s.second.Name + "."
	if len(z.Name) < 2 || !dnsUnder(s.second.Name, z.Name[:len(z.Name)-1]) {
		return nil
	}
	domain := z.Name[:len(z.Name)-1]
	s.mu.Lock()
	items, err := s.records()
	s.mu.Unlock()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(items, func(r record) bool { return r.Account.Domain == domain })
	if i < 0 {
		return nil
	}
	served := recordSiteDomains(items[i]).Aliases
	if s.web != nil {
		served = append(served, s.web.PanelHosts...)
	}
	if !s.second.names(s.second.Name, domain, served) {
		return nil
	}
	set := pdnsRRSet{Name: abs, Type: "A", TTL: dnsDefaultTTL}
	for _, other := range z.RRSets {
		if other.Name != abs {
			continue
		}
		switch other.Type {
		case "CNAME":
			return nil
		case "A":
			if len(other.Records) == 1 && other.Records[0].Content == s.second.Address {
				return nil
			}
			set.TTL = other.TTL
		}
	}
	set.ChangeType, set.Records = "REPLACE", []pdnsRecord{{Content: s.second.Address}}
	if !dnsZoneFits(z, domain, set) {
		return ErrInvalid
	}
	name, ok := dnsRelative(abs, domain)
	if !ok {
		return ErrInvalid
	}
	event := DNSEvent{AccountID: items[i].Account.ID, Domain: domain, Action: "set", Name: name, Type: "A", Values: []string{s.second.Address}, Actor: "second name server"}
	return s.dnsJournaled(event, func() error { return s.dns.PatchZone(ctx, z.Name, []pdnsRRSet{set}) })
}
