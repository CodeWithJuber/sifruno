package cpsource

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
)

// MaxZone bounds the DNS zone a move keeps, the size of file the panel
// imports (internal/zonefile).
const MaxZone = 256 << 10

// ErrZoneTooLarge is a zone past MaxZone.
var ErrZoneTooLarge = errors.New("the DNS zone is larger than 256 KiB")

// ZoneError is the old server's own answer that it gives no zone, as when it
// is too old for the function or its DNS role is off.
type ZoneError struct{ Reason string }

func (e *ZoneError) Error() string { return "the old server gave no DNS zone: " + e.Reason }

// ParseZone reads whmapi1 --output=json export_zone_files and returns the
// zone of domain as text. Another zone's is never taken for it. The text is
// not read any further here: the panel judges it when a person imports it.
func ParseZone(out []byte, domain string) (string, error) {
	var raw struct {
		Data struct {
			Payload []struct {
				Zone string `json:"zone"`
				Text string `json:"text_b64"`
			} `json:"payload"`
		} `json:"data"`
		Metadata struct {
			Result json.RawMessage `json:"result"`
			Reason string          `json:"reason"`
		} `json:"metadata"`
	}
	if len(out) > MaxOutput || json.Unmarshal(out, &raw) != nil || len(raw.Metadata.Result) == 0 {
		return "", ErrOutput
	}
	if !flag(raw.Metadata.Result) {
		return "", &ZoneError{Reason: clean(raw.Metadata.Reason, 200)}
	}
	for _, z := range raw.Data.Payload {
		if strings.TrimSuffix(strings.ToLower(z.Zone), ".") != domain {
			continue
		}
		if base64.StdEncoding.DecodedLen(len(z.Text)) > MaxZone+2 {
			return "", ErrZoneTooLarge
		}
		text, err := base64.StdEncoding.DecodeString(z.Text)
		if err != nil {
			return "", ErrOutput
		}
		return ZoneText(text)
	}
	return "", ErrOutput
}

// ZoneText is a zone file's bytes as the text a move keeps. A zone may hold
// any byte; one that is not UTF-8 becomes U+FFFD, so its record is left out
// at the import instead of taken with another value.
func ZoneText(b []byte) (string, error) {
	switch {
	case len(b) > MaxZone:
		return "", ErrZoneTooLarge
	case strings.TrimSpace(string(b)) == "":
		return "", ErrOutput
	}
	text := strings.ToValidUTF8(string(b), "\uFFFD")
	if len(text) > MaxZone {
		return "", ErrZoneTooLarge
	}
	return text, nil
}

// ZoneKept is what a move says of a zone it keeps, before it runs.
const ZoneKept = "The move changes no DNS record. It keeps the old DNS zone's records, to take over on the website's Domains and SSL page if this server is to host the domain's DNS."

// ZoneNone is what a move from a backup file says when the file holds no zone
// of the website's domain: pkgacct leaves zones out when asked to
// (--skipdnszones), and Sifruno's own export has none. Nothing went wrong, so
// it is no note, which would close the cutover gate.
const ZoneNone = "The backup file holds no DNS zone for this domain, so there are no old records to take over later. The move changes no DNS record. If this server is to host the domain's DNS, download the zone file from the domain's DNS host and import it on the website's Domains and SSL page."

// ZoneNotKept is a move's note about a zone it could not keep, and what to do
// instead. why is a clause without a full stop.
func ZoneNotKept(why string) string {
	return "The old DNS zone's records are not kept with this move: " + why + ". The domain's DNS stays where it is. If this server is to host it, download the zone file from the domain's DNS host and import it on the website's Domains and SSL page."
}

// ZoneFailure says why a zone could not be kept, as ZoneNotKept's why.
func ZoneFailure(err error) string {
	var refused *ZoneError
	switch {
	case errors.Is(err, ErrZoneTooLarge):
		return "it is larger than 256 KiB"
	case errors.As(err, &refused):
		if refused.Reason == "" {
			return "the old server did not give it"
		}
		return "the old server did not give it (it answered: " + strings.TrimRight(refused.Reason, ". ") + ")"
	}
	return "the old server did not give it, or not in the form cPanel documents"
}
