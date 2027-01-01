package hostaccounts

import (
	"bytes"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The firewall's audit log (sifruno-waf.conf) in libmodsecurity's native
// format: one record per request a rule matched, each in parts, every line
// of it written by the module, which writes a record whole (SecAuditLogType
// Serial). Seen in the lab (docs/proofs/security-waf-lab, audit-*.log):
//
//	---Rw8LWLm1---A--
//	[01/Jan/2027:12:52:16 +0000] 179880793630.397990 127.0.0.1 40408 plain.test 18080
//
//	---Rw8LWLm1---H--
//	ModSecurity: Access denied with code 403 (phase 2). Matched "Operator `Ge' ..." [file "..."] [line "222"] [id "949110"] [rev ""] [msg "..."] [data "..."] [severity "0"] [ver "..."] [maturity "0"] [accuracy "0"] [tag "..."] [hostname "plain.test"] [uri "/app/"] [unique_id "179880793630.397990"] [ref ""]
//	ModSecurity: Warning. ... [id "200030"] ... [msg "Sifruno request"] [data "GET 403 /app/?id=1"] ...
//
//	---Rw8LWLm1---Z--
//
// Part A is the time, the request's ID, the visitor's address and port, and
// the host name OpenLiteSpeed matched (lower case, no port). Part H is a
// line per rule message; Sifruno's rule 200030 adds the method, the status
// and the address asked for. The boundary's eight characters are not unique
// per request: a record starts at its A line and ends at its Z line.
//
// What a request controls in a message line: the matched value's excerpt
// before [file (cut at about 100 characters and not escaped), the data
// (escaped as \xHH, so it holds no quote or newline of its own) and the
// decoded path in [uri] (not escaped). No value holds a newline, so a
// request cannot make a line, a part or a record of its own. A message
// line is read only when its fields from [file to [hostname appear once,
// with the record's host name, and it ends with the record's request ID:
// a line with a second such run (a path can hold one) is left out.

// firewallHidden replaces the value of a password, a cookie or such a
// header in what the panel shows. The raw log on disk may still hold up to
// 200 characters of it; only root reads that folder.
const firewallHidden = "[hidden]"

const (
	// firewallReadLimit bounds one read of the audit log; a longer backlog
	// is skipped to its last firewallReadLimit bytes.
	firewallReadLimit = 8 << 20
	// firewallRecordLimit bounds the unfinished record kept for the next
	// read; firewallLineLimit one line read; firewallRecordMessages the
	// message lines read of one record.
	firewallRecordLimit    = 1 << 20
	firewallLineLimit      = 64 << 10
	firewallRecordMessages = 64
	// maxSiteFirewallEvents is how many recent events the broker keeps for
	// one website, and firewallEventBudget about how many bytes all the
	// websites' lists take together: past it, the longest list loses its
	// oldest events, so one website's noise never pushes another's out.
	maxSiteFirewallEvents = 50
	firewallEventBudget   = 16 << 20
	// firewallFresh: a read within this long answers from the lists.
	firewallFresh = 3 * time.Second
	// firewallLogCap: the broker copies the log to audit.log.1 and empties
	// it once it is this long (FirewallLogRotate); logrotate keeps older
	// copies.
	firewallLogCap = 16 << 20
	// firewallMark is how many bytes before a read's end say whether a
	// file is the one read before.
	firewallMark = 64
)

// firewallLogPos is where the last read of the audit log ended: the file
// (device and inode), the offset in it, and the bytes just before the
// offset. After a rotation the rest of that file is audit.log.1, where the
// same bytes are at the same offset (logrotate's copytruncate, or the
// broker's own copy); a file without them is another file.
type firewallLogPos struct {
	Dev, Ino uint64
	Offset   int64
	Mark     []byte
}

// auditTimeLayout is part A's time.
const auditTimeLayout = "02/Jan/2006:15:04:05 -0700"

var (
	auditMessageStart = regexp.MustCompile(`^ModSecurity: (?:Warning|Access denied with code ([1-5][0-9]{2}) \(phase [1-5]\))\. `)
	auditFields       = regexp.MustCompile(` \[file "[^"]*"\] \[line "[0-9]{1,9}"\] \[id "([0-9]{1,9})"\] \[rev "[^"]*"\] \[msg "([^"]*)"\] \[data "([^"]*)"\] \[severity "[0-9]{1,2}"\] \[ver "[^"]*"\] \[maturity "[0-9]{1,2}"\] \[accuracy "[0-9]{1,2}"\](?: \[tag "[^"]*"\])* \[hostname "([^"]*)"\] \[uri "`)
	auditOmitted      = regexp.MustCompile(` \([0-9]+ characters omitted\)$`)
	auditHex          = regexp.MustCompile(`\\x[0-9a-fA-F]{2}`)
)

// auditBoundary reads a part's boundary line: ---XXXXXXXX---P--.
func auditBoundary(line []byte) (byte, bool) {
	if len(line) != 17 || string(line[:3]) != "---" || string(line[11:14]) != "---" || string(line[15:]) != "--" || line[14] < 'A' || line[14] > 'Z' {
		return 0, false
	}
	for _, c := range line[3:11] {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
			return 0, false
		}
	}
	return line[14], true
}

type auditRecord struct {
	part     byte
	a        string
	messages []string
}

// parseAuditRecords reads the whole records in buf, in the log's order,
// and answers the rest: the record not finished yet, or the last partial
// line. Lines before a record's A boundary, and records without their Z
// boundary, are not events.
func parseAuditRecords(buf []byte) ([]FirewallEvent, []byte) {
	var out []FirewallEvent
	var cur *auditRecord
	start, recordStart := 0, -1
	for start < len(buf) {
		nl := bytes.IndexByte(buf[start:], '\n')
		if nl < 0 {
			break
		}
		lineStart := start
		line := bytes.TrimSuffix(buf[start:start+nl], []byte{'\r'})
		start += nl + 1
		if len(line) > firewallLineLimit {
			continue
		}
		if part, ok := auditBoundary(line); ok {
			switch part {
			case 'A':
				cur, recordStart = &auditRecord{part: 'A'}, lineStart
			case 'Z':
				if cur != nil {
					if v, ok := cur.event(); ok {
						out = append(out, v)
					}
				}
				cur, recordStart = nil, -1
			default:
				if cur != nil {
					cur.part = part
				}
			}
			continue
		}
		switch {
		case cur == nil:
		case cur.part == 'A' && cur.a == "" && len(line) > 0:
			cur.a = string(line)
		case cur.part == 'H' && len(cur.messages) < firewallRecordMessages && bytes.HasPrefix(line, []byte("ModSecurity: ")):
			cur.messages = append(cur.messages, string(line))
		}
	}
	if cur != nil {
		return out, buf[recordStart:]
	}
	return out, buf[start:]
}

// event is a finished record as an event, if it is one: a valid part A,
// and its message lines as rules, the address asked for and the outcome.
func (r *auditRecord) event() (FirewallEvent, bool) {
	a := strings.Split(r.a, " ")
	if len(a) != 7 || !strings.HasPrefix(a[0], "[") || !strings.HasSuffix(a[1], "]") {
		return FirewallEvent{}, false
	}
	at, err := time.Parse(auditTimeLayout, a[0][1:]+" "+strings.TrimSuffix(a[1], "]"))
	address := net.ParseIP(a[3])
	host := strings.ToLower(a[5])
	if err != nil || address == nil || !firewallWord(a[2], 64) || !validFirewallHost(host) {
		return FirewallEvent{}, false
	}
	v := FirewallEvent{At: at.UTC(), Host: host, Address: address.String(), ID: a[2], Detected: true, Rules: []FirewallRule{}}
	for _, line := range r.messages {
		m, ok := auditMessage(line, a[5], a[2])
		if !ok {
			continue
		}
		if m.refused != 0 {
			v.Detected = false
			if v.Status == 0 {
				v.Status = m.refused
			}
		}
		if m.id == firewallRequestRule {
			// Sifruno's own: "METHOD STATUS URI".
			method, rest, _ := strings.Cut(m.data, " ")
			status, uri, _ := strings.Cut(rest, " ")
			if n, err := strconv.Atoi(status); err == nil && n >= 100 && n <= 599 && firewallWord(method, 16) {
				v.Method, v.Status, v.URI = method, n, firewallClean(firewallHideQuery(uri), maxFirewallURI)
			}
			continue
		}
		if len(v.Rules) == maxFirewallEventRules || slices.ContainsFunc(v.Rules, func(x FirewallRule) bool { return x.ID == m.id }) {
			// A rule can match several arguments: once is enough.
			continue
		}
		msg := firewallClean(m.msg, maxFirewallMessage)
		if msg == "" {
			msg = "Rule " + strconv.Itoa(m.id)
		}
		v.Rules = append(v.Rules, FirewallRule{ID: m.id, Message: msg, Data: firewallClean(m.data, maxFirewallData)})
	}
	v.Summary = len(v.Rules) == 0
	if !validFirewallEvent(v) {
		return FirewallEvent{}, false
	}
	return v, true
}

// firewallRequestRule is sifruno-waf.conf's rule that logs the method, the
// status and the address asked for.
const firewallRequestRule = 200030

type auditLine struct {
	id        int
	msg, data string
	refused   int
}

// auditMessage reads one message line of the record of host and request
// id: the rule's ID, its message, and its data with a hidden value
// replaced. refused: the status the line says the request was refused
// with, 0 when it only warns.
func auditMessage(line, host, id string) (auditLine, bool) {
	start := auditMessageStart.FindStringSubmatch(line)
	tail := `"] [unique_id "` + id + `"] [ref "`
	end := strings.LastIndex(line, tail)
	if start == nil || end < 0 || end+len(tail) > len(line)-2 || !strings.HasSuffix(line, `"]`) || strings.Contains(line[end+len(tail):len(line)-2], `"`) {
		return auditLine{}, false
	}
	found := auditFields.FindAllStringSubmatchIndex(line[:end], 2)
	if len(found) != 1 {
		return auditLine{}, false
	}
	f := found[0]
	field := func(i int) string { return line[f[2*i]:f[2*i+1]] }
	if field(4) != host {
		return auditLine{}, false
	}
	n, err := strconv.Atoi(field(1))
	if err != nil || n <= 0 || n > 99999999 {
		return auditLine{}, false
	}
	out := auditLine{id: n, msg: field(2)}
	if start[1] != "" {
		out.refused, _ = strconv.Atoi(start[1])
	}
	// The variable the rule's operator matched, from the line's start
	// (before any value a request controls): "against variable `ARGS:pwd'".
	matched := ""
	head := line[len(start[0]):f[0]]
	if i := strings.Index(head, "against variable `"); i >= 0 {
		name := head[i+len("against variable `"):]
		if j := strings.Index(name, "' (Value: `"); j >= 0 {
			matched = name[:j]
		}
	}
	out.data = auditData(field(3), matched)
	return out, true
}

// auditData is a message's data as the panel shows it: \xHH read, a cut
// value marked with "…", and the value replaced by firewallHidden when the
// variable it was found in (the data's own "found within NAME: ", or the
// operator's) is a cookie, a cookie or authorization header, or an
// argument or header whose name says it holds a secret.
func auditData(raw, matched string) string {
	cut := auditOmitted.MatchString(raw)
	raw = auditOmitted.ReplaceAllString(raw, "")
	data := auditHex.ReplaceAllStringFunc(raw, func(h string) string {
		b, _ := strconv.ParseUint(h[2:], 16, 8)
		return string([]byte{byte(b)})
	})
	if i := strings.Index(data, " found within "); i >= 0 {
		name, _, _ := strings.Cut(data[i+len(" found within "):], ": ")
		if firewallSecretVariable(name) {
			return firewallClean(name, 128) + ": " + firewallHidden
		}
	}
	if matched != "" && firewallSecretVariable(matched) {
		return firewallClean(matched, 128) + ": " + firewallHidden
	}
	if cut {
		data += "…"
	}
	return data
}

// firewallSecretWords are parts of a name that says it holds a secret.
var firewallSecretWords = []string{"pass", "pwd", "secret", "token", "key", "auth", "sess", "cookie", "csrf", "xsrf", "nonce", "otp", "credential", "signature", "jwt", "bearer", "private", "card", "cvv", "cvc", "iban"}

func firewallSecretName(name string) bool {
	name = strings.ToLower(name)
	return slices.ContainsFunc(firewallSecretWords, func(w string) bool { return strings.Contains(name, w) })
}

// firewallSecretVariable: a ModSecurity variable whose value the panel
// does not show. Every cookie, the Cookie, Authorization and
// Proxy-Authorization headers, and any argument, header or file field
// whose name says it holds a secret.
func firewallSecretVariable(v string) bool {
	collection, name, _ := strings.Cut(v, ":")
	collection = strings.ToUpper(collection)
	switch {
	case strings.HasPrefix(collection, "REQUEST_COOKIES"):
		return true
	case strings.HasPrefix(collection, "REQUEST_HEADERS"), strings.HasPrefix(collection, "ARGS"), strings.HasPrefix(collection, "FILES"), collection == "MULTIPART_PART_HEADERS":
		return firewallSecretName(name)
	}
	return false
}

// firewallHideQuery replaces the value of each query argument whose name
// says it holds a secret.
func firewallHideQuery(uri string) string {
	path, query, ok := strings.Cut(uri, "?")
	if !ok {
		return uri
	}
	parts := strings.Split(query, "&")
	for i, p := range parts {
		name, _, has := strings.Cut(p, "=")
		if decoded, err := url.QueryUnescape(name); err == nil {
			name = decoded
		}
		if has && firewallSecretName(name) {
			parts[i] = p[:strings.IndexByte(p, '=')+1] + firewallHidden
		}
	}
	return path + "?" + strings.Join(parts, "&")
}

// firewallFeed is what the broker keeps of the audit log: the recent events
// of every website (by the website the host name was for when the event was
// read) and of the whole server, fed by reads of what the log gained since
// the last one. Its lock is its own, taken without the store's.
type firewallFeed struct {
	mu      sync.Mutex
	pos     firewallLogPos
	pending []byte
	readAt  time.Time
	// gap: the first read began mid-log, or a read skipped part of it.
	gap        bool
	server     []FirewallEvent
	serverMore bool
	sites      map[string]*siteFirewallEvents
	size       int
}

type siteFirewallEvents struct {
	items []FirewallEvent
	size  int
	more  bool
}

// firewallEventSize is about what an event takes in memory.
func firewallEventSize(v FirewallEvent) int {
	n := 160 + len(v.Host) + len(v.Address) + len(v.Method) + len(v.URI) + len(v.ID)
	for _, r := range v.Rules {
		n += 48 + len(r.Message) + len(r.Data)
	}
	return n
}

// refresh reads what the log gained since the last read, unless the last
// was within firewallFresh and force is false. hostSites names each
// website's host names, by account ID; an event for another host goes only
// to the server's list. A website not in it loses its list.
func (f *firewallFeed) refresh(system firewallSystem, hostSites map[string]string, force bool, now time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !force && !f.readAt.IsZero() && now.Sub(f.readAt) < firewallFresh && now.After(f.readAt) {
		return nil
	}
	data, next, skipped, err := system.FirewallLogSince(f.pos, firewallReadLimit)
	if err != nil {
		return err
	}
	if skipped {
		f.pending, f.gap = nil, true
	}
	f.pos, f.readAt = next, now
	live := map[string]bool{}
	for _, id := range hostSites {
		live[id] = true
	}
	for id, list := range f.sites {
		if !live[id] {
			f.size -= list.size
			delete(f.sites, id)
		}
	}
	buf := append(f.pending, data...)
	events, rest := parseAuditRecords(buf)
	if len(rest) > firewallRecordLimit {
		rest = nil
	}
	f.pending = slices.Clone(rest)
	for _, v := range events {
		f.add(v, hostSites[v.Host])
	}
	return nil
}

func (f *firewallFeed) add(v FirewallEvent, site string) {
	f.server = append(f.server, v)
	if len(f.server) > maxFirewallEvents {
		f.server, f.serverMore = slices.Delete(f.server, 0, len(f.server)-maxFirewallEvents), true
	}
	if site == "" {
		return
	}
	if f.sites == nil {
		f.sites = map[string]*siteFirewallEvents{}
	}
	list := f.sites[site]
	if list == nil {
		list = &siteFirewallEvents{}
		f.sites[site] = list
	}
	n := firewallEventSize(v)
	list.items, list.size, f.size = append(list.items, v), list.size+n, f.size+n
	if len(list.items) > maxSiteFirewallEvents {
		f.dropOldest(list)
	}
	for f.size > firewallEventBudget {
		var longest *siteFirewallEvents
		for _, l := range f.sites {
			if longest == nil || l.size > longest.size {
				longest = l
			}
		}
		f.dropOldest(longest)
	}
}

func (f *firewallFeed) dropOldest(list *siteFirewallEvents) {
	n := firewallEventSize(list.items[0])
	list.items, list.size, f.size, list.more = slices.Delete(list.items, 0, 1), list.size-n, f.size-n, true
}

// events answers the server's recent events (site ""), or one website's,
// newest first.
func (f *firewallFeed) events(site string) FirewallEvents {
	f.mu.Lock()
	defer f.mu.Unlock()
	items, more := f.server, f.serverMore
	if site != "" {
		items, more = nil, false
		if list := f.sites[site]; list != nil {
			items, more = list.items, list.more
		}
	}
	out := FirewallEvents{Items: make([]FirewallEvent, 0, len(items)), More: more || f.gap}
	for i := len(items) - 1; i >= 0; i-- {
		v := items[i]
		v.Rules = slices.Clone(v.Rules)
		out.Items = append(out.Items, v)
	}
	return out
}

// rotate asks the server to copy the log aside and empty it once the last
// read reached firewallLogCap. The next read finds the rest of the file it
// read in audit.log.1.
func (f *firewallFeed) rotate(system firewallSystem) error {
	f.mu.Lock()
	pos := f.pos
	f.mu.Unlock()
	if pos.Offset < firewallLogCap {
		return nil
	}
	return system.FirewallLogRotate(pos)
}
