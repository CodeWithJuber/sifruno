package hostaccounts

import (
	"fmt"
	"slices"
)

// What the panel asks before it offers the broker records that came from
// elsewhere, such as a zone file (issue #159): the broker's own rules, so
// that what a preview says is what a write then does. Nothing here changes a
// zone, and the broker checks every write itself (setDNSRecords).

// ErrDNSRecordName refuses a record whose name is no name inside a zone.
var ErrDNSRecordName = fmt.Errorf("%w: not a name a record may have", ErrInvalid)

// DNSTypeHosted says whether a request may set records of typ.
func DNSTypeHosted(typ string) bool { return slices.Contains(dnsTypes, typ) }

// DNSTTL is the time to live nearest to ttl that a request may set.
func DNSTTL(ttl uint32) uint32 { return min(max(ttl, dnsMinTTL), dnsMaxTTL) }

// CheckDNSRecordSet says why the broker would refuse set in domain's zone
// whatever else the zone holds, nil when it would not: ErrDNSRecordName,
// ErrDNSSetTooLarge for too many values or too large ones, or ErrInvalid.
func CheckDNSRecordSet(domain string, set DNSRecordSet) error {
	if _, ok := dnsAbsolute(set.Name, domain); !ok {
		return ErrDNSRecordName
	}
	if len(set.Values) > maxDNSValues {
		return ErrDNSSetTooLarge
	}
	in := DNSRecordsInput{ExpectedRevision: 1, ExpectedSerial: 1, Name: set.Name, Type: set.Type, TTL: set.TTL, Values: set.Values}
	if _, ok := dnsRecordsChange(in, "panel", domain); !ok || len(set.Values) == 0 {
		return ErrInvalid
	}
	if dnsSetBytes(set.Type, set.Values) > maxDNSSetBytes {
		return ErrDNSSetTooLarge
	}
	return nil
}

// DNSSetsFit says whether one zone may hold sets (dnsZoneFits).
func DNSSetsFit(sets []DNSRecordSet) bool {
	var size dnsByteCount
	return len(sets) <= maxDNSRecordSets && encodeDNS(&size, sets) == nil && size <= maxDNSZoneJSON
}

// DNSNameOfOther says whether a record at name, relative to domain, would
// answer for one of others: the names other accounts serve.
func DNSNameOfOther(name, domain string, others []string) bool {
	return dnsNameOf(dnsFullName(name, domain), domain, others)
}

// DNSKeptChanges is DNSKept for each of changes, each made to the zone as
// sets hold it.
func DNSKeptChanges(sets []DNSRecordSet, domain string, keep DNSKeep, changes []DNSRecordSet) []string {
	k := newDNSKeeper(sets, domain, keep)
	why := make([]string, len(changes))
	for i, c := range changes {
		why[i] = k.kept(c)
	}
	return why
}
