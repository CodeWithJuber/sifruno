package hostaccounts

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
)

// DNSSEC for an account's zone (issue #159): two operations, sign and stop
// signing, and the zone's public keys in every read of a signed one.
// PowerDNS makes the key, keeps it in its own database and signs each answer
// itself; a record change needs nothing more than it did.
//
// A private key never passes here. The broker reads PowerDNS's list of a
// zone's keys, which leaves the private parts out, and never asks for one
// key by its number, which would hold it; pdnsKey has no field for one.
//
// The registrar is not the broker's business: whether the domain has a DS
// record there, and what stopping would then break, is asked and told by the
// panel before it calls unsign or disable.

// maxDNSKeys is far more keys than a zone has: one, or two while someone
// changes it by hand with pdnsutil.
const maxDNSKeys = 16

// dnsSigningNSEC3 is how a signed zone proves that a name does not exist:
// NSEC3 with SHA-1, no extra rounds and no salt, as RFC 9276 asks. Names of
// the zone cannot be read from it one after another, as with NSEC.
const dnsSigningNSEC3 = "1 0 0 -"

// DNSKey is one of a signed zone's public keys that a DS record at the
// registrar may name. Digest is the DS record's, made with SHA-256 (digest
// type 2), in lowercase hexadecimal; PublicKey is the DNSKEY record's, in
// base64.
type DNSKey struct {
	KeyTag    uint16 `json:"key_tag"`
	Algorithm uint8  `json:"algorithm"`
	Flags     uint16 `json:"flags"`
	PublicKey string `json:"public_key"`
	Digest    string `json:"digest"`
}

// SignDNSInput signs the account's zone. A zone that is signed already is
// answered as it is.
type SignDNSInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	ExpectedSerial   uint32 `json:"expected_serial"`
}

// UnsignDNSInput stops signing the account's zone and deletes its keys:
// signing it again makes a new key, which the old DS record does not fit. A
// zone that is not signed is answered as it is.
type UnsignDNSInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	ExpectedSerial   uint32 `json:"expected_serial"`
}

// pdnsKey is one key of PowerDNS's list (http-api/cryptokey.html).
type pdnsKey struct {
	KeyType   string   `json:"keytype"`
	Active    bool     `json:"active"`
	Published bool     `json:"published"`
	DNSKey    string   `json:"dnskey"`
	DS        []string `json:"ds"`
}

func (k DNSKey) valid() bool {
	key, err := base64.StdEncoding.Strict().DecodeString(k.PublicKey)
	digest, hexErr := hex.DecodeString(k.Digest)
	return err == nil && len(key) > 0 && len(key) <= 1024 && hexErr == nil && len(digest) == 32 && strings.ToLower(k.Digest) == k.Digest && k.Algorithm != 0
}

// dnsSigningKeys are the keys a DS record may name: those that sign now and
// that the zone answers with, but for a key that signs only the zone's
// records and has another above it (zsk). Anything not in PowerDNS's form is
// ErrUnavailable: a wrong DS record at a registrar stops the domain.
func dnsSigningKeys(listed []pdnsKey) ([]DNSKey, error) {
	keys := []DNSKey{}
	for _, k := range listed {
		if !k.Active || !k.Published || k.KeyType == "zsk" {
			continue
		}
		// "257 3 13 <base64>": flags, protocol (always 3), algorithm, key.
		f := strings.Fields(k.DNSKey)
		if len(f) != 4 || f[1] != "3" {
			return nil, ErrUnavailable
		}
		flags, err1 := strconv.ParseUint(f[0], 10, 16)
		algorithm, err2 := strconv.ParseUint(f[2], 10, 8)
		if err1 != nil || err2 != nil {
			return nil, ErrUnavailable
		}
		key := DNSKey{Flags: uint16(flags), Algorithm: uint8(algorithm), PublicKey: f[3]}
		for _, ds := range k.DS {
			// "52252 13 2 <hex>": key tag, algorithm, digest type, digest.
			d := strings.Fields(ds)
			if len(d) != 4 || d[1] != f[2] {
				return nil, ErrUnavailable
			}
			if d[2] != "2" {
				continue
			}
			tag, err := strconv.ParseUint(d[0], 10, 16)
			if err != nil {
				return nil, ErrUnavailable
			}
			key.KeyTag, key.Digest = uint16(tag), strings.ToLower(d[3])
		}
		if !key.valid() || len(keys) == maxDNSKeys {
			return nil, ErrUnavailable
		}
		keys = append(keys, key)
	}
	return keys, nil
}

// validDNSSigning checks a zone's signing as the broker answers it: keys
// come only with a signed zone, and only a hosted zone is signed. A signed
// one may have none to show: its keys were changed by hand.
func validDNSSigning(z DNSZone) bool {
	return (z.Hosted || !z.Signed) && (z.Signed || len(z.Keys) == 0) && len(z.Keys) <= maxDNSKeys &&
		!slices.ContainsFunc(z.Keys, func(k DNSKey) bool { return !k.valid() })
}

// signDNS signs the account's zone, when its serial is still the caller's.
func (s *store) signDNS(ctx context.Context, id string, in SignDNSInput, actor string) (DNSZone, error) {
	return s.setDNSSigning(ctx, id, in.ExpectedRevision, in.ExpectedSerial, true, actor)
}

// unsignDNS stops signing the account's zone. A suspended account's may
// stop too, as it may go altogether (disableDNS).
func (s *store) unsignDNS(ctx context.Context, id string, in UnsignDNSInput, actor string) (DNSZone, error) {
	return s.setDNSSigning(ctx, id, in.ExpectedRevision, in.ExpectedSerial, false, actor)
}

func (s *store) setDNSSigning(ctx context.Context, id string, revision uint64, serial uint32, sign bool, actor string) (DNSZone, error) {
	if ctx == nil || revision == 0 || serial == 0 || !validText(actor, 120) {
		return DNSZone{}, ErrInvalid
	}
	if s.dns == nil {
		return DNSZone{}, ErrUnavailable
	}
	s.dnsMu.Lock()
	defer s.dnsMu.Unlock()
	r, _, err := s.dnsAccount(ctx, id, revision, true, sign)
	if err != nil {
		return DNSZone{}, err
	}
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), pdnsTimeout*3)
	defer cancel()
	domain := r.Account.Domain
	z, err := s.hostedZone(work, domain, serial)
	if err != nil {
		return DNSZone{}, err
	}
	// PowerDNS would raise the serial for nothing.
	if z.DNSSEC == sign {
		return s.readDNSZone(work, r)
	}
	event := DNSEvent{AccountID: id, Domain: domain, Action: "unsigned", Actor: actor}
	if sign {
		event.Action = "signed"
	}
	if err = s.dnsJournaled(event, func() error { return s.dns.SignZone(work, domain+".", sign) }); err != nil {
		return DNSZone{}, err
	}
	return s.readDNSZone(work, r)
}
