package mailcopy

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testHost = "mail.host.test"
	testUser = `info@one.test`
	testKey  = `lab "key" \ 1`
)

// certificate makes a self-signed one, as the mail server's first is.
func certificate(t *testing.T, name string, until time.Time) (tls.Certificate, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		NotBefore: until.Add(-48 * time.Hour), NotAfter: until}
	der, err := x509.CreateCertificate(rand.Reader, &c, &c, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key},
		string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

type mail struct {
	uid   uint32
	flags string
	date  string
	body  string
}

type folder struct {
	name       string
	attributes string
	validity   uint32
	next       uint32
	mail       []mail
}

func (f *folder) store(m ...mail) {
	for _, m := range m {
		m.uid = f.next
		f.next++
		f.mail = append(f.mail, m)
	}
}

// imapServer is a mail server that keeps to the parts of Stalwart's
// behaviour the program relies on, and breaks where a test says so. Its
// hooks run with mu held.
type imapServer struct {
	*testing.T
	server   Server
	mu       sync.Mutex
	folders  map[string]*folder // folded name
	commands []string           // the first word of each
	appends  int
	batches  []int

	greeting string
	login    func() string // "" for OK
	create   func(name string) string
	status   func(f *folder) string
	// append is asked with the whole batch: how many of it to store, and
	// what to answer; "" is OK, "cut" hangs up without an answer.
	append func(n int, f *folder, batch []mail) (store int, answer string)
	// cutAfter hangs up after so many bytes of the nth APPEND, 0 for never.
	cutAfter func(n int) int
	// quiet, if there is one, is what every answer waits for.
	quiet <-chan struct{}
}

func newServer(t *testing.T) *imapServer {
	t.Helper()
	cert, pem := certificate(t, testHost, time.Now().Add(24*time.Hour))
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := &imapServer{T: t, folders: map[string]*folder{},
		server: Server{Address: l.Addr().String(), Host: testHost, User: testUser, Key: testKey, Certificate: pem}}
	for name, attributes := range map[string]string{"INBOX": "", "Sent Items": `\Sent`, "Drafts": `\Drafts`, "Deleted Items": `\Trash`, "Junk Mail": `\Junk`} {
		s.make(name).attributes = attributes
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go s.serve(c)
		}
	}()
	return s
}

func (s *imapServer) make(name string) *folder {
	f := &folder{name: name, validity: uint32(len(s.folders) + 1000), next: 1}
	s.folders[fold(name)] = f
	return f
}

func (s *imapServer) folder(name string) *folder {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.folders[fold(name)]
}

// all is every message by folder, for a test to compare.
func (s *imapServer) all() map[string][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := map[string][]string{}
	for _, f := range s.folders {
		for _, m := range f.mail {
			all[f.name] = append(all[f.name], m.body)
		}
		slices.Sort(all[f.name])
	}
	return all
}

func (s *imapServer) count() (n int) {
	for _, m := range s.all() {
		n += len(m)
	}
	return n
}

var literal = regexp.MustCompile(`^(.*?) ?\(([^)]*)\)(?: "([^"]*)")? \{([0-9]+)\+\}$`)

func (s *imapServer) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	greeting := "* OK ready"
	if s.greeting != "" {
		greeting = s.greeting
	}
	fmt.Fprint(c, greeting+"\r\n")
	in := false
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		tag, rest, _ := strings.Cut(strings.TrimRight(line, "\r\n"), " ")
		word, args, _ := strings.Cut(rest, " ")
		s.mu.Lock()
		quiet := s.quiet
		s.mu.Unlock()
		if quiet != nil {
			<-quiet
		}
		s.mu.Lock()
		s.commands = append(s.commands, word)
		reply, cut := s.reply(r, word, args, &in)
		s.mu.Unlock()
		if cut {
			return
		}
		if reply == "" {
			reply = "OK done"
		}
		lines := strings.Split(reply, "\n")
		for _, l := range lines[:len(lines)-1] {
			if raw, ok := strings.CutPrefix(l, "!"); ok {
				fmt.Fprint(c, raw+"\r\n") // with a tag of its own
				continue
			}
			fmt.Fprint(c, "* "+l+"\r\n")
		}
		last := lines[len(lines)-1]
		if strings.HasPrefix(last, "BYE") {
			fmt.Fprint(c, "* "+last+"\r\n")
			return
		}
		fmt.Fprint(c, tag+" "+last+"\r\n")
		if strings.Contains(last, "retry in") {
			return // as Stalwart does
		}
	}
}

func (s *imapServer) reply(r *bufio.Reader, word, args string, in *bool) (reply string, cut bool) {
	if word != "LOGIN" && !*in {
		return "BAD not signed in", false
	}
	name, rest, _ := parseString(args)
	if decoded, ok := decodeUTF7(name); ok {
		name = decoded
	}
	// As Stalwart does: a folder is found by its very name, and no other
	// can be made whose name differs in case only.
	f := s.folders[fold(name)]
	if f != nil && f.name != name {
		if word == "CREATE" {
			return "NO [CONTACTADMIN] Unique key is held by another document", false
		}
		f = nil
	}
	switch word {
	case "LOGIN":
		key, _, _ := parseString(strings.TrimPrefix(rest, " "))
		if name != testUser || key != testKey {
			return "NO [AUTHENTICATIONFAILED] no", false
		}
		if s.login != nil {
			if a := s.login(); a != "" {
				return a, false
			}
		}
		*in = true
		return "OK [CAPABILITY IMAP4rev2 IMAP4rev1 LITERAL+ MULTIAPPEND UIDPLUS STATUS=SIZE] signed in", false
	case "LIST":
		var b strings.Builder
		for _, f := range s.folders {
			q := quotedFolder(f.name)
			fmt.Fprintf(&b, "LIST (%s) \"/\" %s\n", f.attributes, q)
		}
		return b.String() + "OK done", false
	case "CREATE":
		if s.create != nil {
			if a := s.create(name); a != "" {
				return a, false
			}
		}
		if f != nil {
			return "NO [ALREADYEXISTS] there", false
		}
		s.make(name)
		return "", false
	case "SUBSCRIBE":
		return "", false
	case "STATUS":
		if f == nil {
			return "NO [NONEXISTENT] none", false
		}
		if s.status != nil {
			if a := s.status(f); a != "" {
				return a, false
			}
		}
		size := 0
		for _, m := range f.mail {
			size += len(m.body)
		}
		return fmt.Sprintf("STATUS %s (UIDVALIDITY %d UIDNEXT %d MESSAGES %d SIZE %d)\nOK done", quotedFolder(f.name), f.validity, f.next, len(f.mail), size), false
	case "APPEND":
		s.appends++
		left := -1
		if s.cutAfter != nil {
			if n := s.cutAfter(s.appends); n > 0 {
				left = n
			}
		}
		var batch []mail
		for rest != "" {
			m := literal.FindStringSubmatch(rest)
			if m == nil {
				return "BAD what is " + strconv.Quote(rest), false
			}
			n, _ := strconv.Atoi(m[4])
			if left >= 0 && n >= left {
				io.CopyN(io.Discard, r, int64(left))
				return "", true
			}
			body := make([]byte, n)
			if _, err := io.ReadFull(r, body); err != nil {
				return "", true
			}
			if left >= 0 {
				left -= n
			}
			batch = append(batch, mail{flags: m[2], date: m[3], body: string(body)})
			line, err := r.ReadString('\n')
			if err != nil {
				return "", true
			}
			rest = strings.TrimRight(line, "\r\n")
		}
		if f == nil {
			return "NO [TRYCREATE] none", false
		}
		s.batches = append(s.batches, len(batch))
		store, answer := len(batch), ""
		if s.append != nil {
			store, answer = s.append(s.appends, f, batch)
		}
		f.store(batch[:store]...)
		return answer, answer == "cut"
	}
	return "BAD unknown", false
}
