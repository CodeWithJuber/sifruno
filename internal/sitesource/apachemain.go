package sitesource

// The TLS lines Apache's main server sets outside a virtual host, and
// those of files a virtual host includes (ApacheMain), so the virtual
// host's own lines (apache.go) and the main server's can change apart.

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"sifruno/internal/htaccess"
	"sifruno/internal/sitemodel"
)

// untrustedNote ends a note on a chain line or file Sifruno could not
// take for a site.
const untrustedNote = " If the certificate step then refuses the certificate as untrusted, put the chain after the certificate in its file on the old server."

// certNote ends a note on a certificate, key or SSLEngine line Sifruno
// could not take for a site.
const certNote = " If Apache served the virtual host a certificate this way, turn TLS on (SSLEngine on) and name the certificate and its key in the virtual host itself on the old server, then try again."

// ApacheMain is what holds for the virtual hosts' TLS beyond the lines
// apacheSite reads in a virtual host itself: the lines of Apache's main
// server, which a virtual host inherits, and those in files a virtual
// host includes. ParseApacheMain reads them; Inherit gives them to the
// sites. They are SSLCertificateChainFile, SSLCACertificateFile and
// SSLCACertificatePath (the chain), SSLEngine, SSLCertificateFile and
// SSLCertificateKeyFile (the certificate a virtual host that turns TLS on
// and names none serves), ServerRoot (which relative paths are read
// below) and Listen (which ports are https).
//
// How Apache comes to the chain lines (github.com/apache/httpd, 2.4.58):
//
//   - mod_ssl keeps each of these lines in the configuration of the
//     server it stands in, the last one read replacing any before it
//     (ssl_cmd_SSLCertificateChainFile, ssl_cmd_SSLCACertificateFile and
//     ssl_cmd_SSLCACertificatePath in modules/ssl/ssl_engine_config.c).
//     A line outside every <VirtualHost> is the main server's.
//   - Once the whole configuration is read, each virtual host's
//     configuration is merged over the main server's
//     (ap_fixup_virtual_hosts in server/config.c), and mod_ssl's merge
//     takes each of the three the virtual host does not set from the main
//     server (cfgMergeString of cert_chain, auth.ca_cert_file and
//     auth.ca_cert_path in modssl_ctx_cfg_merge). So the main server's
//     last line counts wherever it stands, before or after the virtual
//     host, and each line is merged on its own: a virtual host with its
//     own CA file still inherits the main server's chain file.
//   - An Include line reads its files where it stands (include_config in
//     server/core.c), so their lines are the main server's, or a virtual
//     host's when the Include is in one. ApacheIncludesCommand lists those
//     files in that order.
//   - Apache refuses the configuration with one of these lines in a
//     <Directory>, <Location>, <Files>, <If> or <Proxy> ("not allowed in
//     <Directory> context"), so none can stand there.
//   - <IfModule mod_ssl.c> and <IfModule ssl_module> hold on a server
//     with mod_ssl loaded, which a virtual host with a certificate shows,
//     and the same with ! does not; Apache matches the name exactly, so an
//     <IfModule MOD_SSL.C> is not read. Any other <IfModule>, an
//     <IfDefine>, <IfVersion>, <IfFile>, <IfDirective> or <IfSection>, and
//     a section Sifruno does not know (mod_macro's <Macro>), hold or not
//     by what Sifruno does not ask the old server, so a main server's line
//     in one is not taken, and a site it may apply to gets a note naming
//     it. So does a file of the list Sifruno could not read.
//
// Apache 2.4.58 with OpenSSL 3.0.13, run in a container from a
// configuration of its own on a loopback port, with a certificate file
// holding the leaf alone and a virtual host without chain lines, sent:
// the leaf and the intermediate for a main server's
// SSLCertificateChainFile; the leaf, the intermediate and the root for a
// main server's SSLCACertificateFile holding both; the leaf and the
// intermediate for a main server's SSLCACertificatePath. A virtual host's
// own chain file won over the main server's, and the main server's chain
// file won over the virtual host's own CA file and over a chain in its
// certificate file. Of two main server's chain files the one read last was
// sent, also when it stood after the virtual host or in a file included
// later. One in <IfModule ssl_module> was sent, one in
// <IfModule !mod_ssl.c> not, and one in <IfDefine FOO> only when Apache
// was started with -D FOO.
//
// How Apache comes to a virtual host's certificate and key (the same
// source, modules/ssl):
//
//   - SSLEngine takes On, Off or Optional, in any case
//     (ssl_cmd_SSLEngine, strcasecmp); anything else is a configuration
//     error. A virtual host that does not set it takes the main server's
//     (cfgMerge(enabled, SSL_ENABLED_UNSET) in ssl_config_server_merge).
//     mod_ssl configures certificates for a server whose SSLEngine is On
//     or Optional (ssl_init_ConfigureServer in ssl_engine_init.c). Where
//     neither sets it, ssl_init_Module turns TLS on when the server's
//     protocol is https and a certificate holds for it; ap_setup_listeners
//     (server/listen.c) gives a virtual host the protocol of the Listen
//     line whose address and port equal its own (apr_sockaddr_equal), and
//     a Listen line names https, or is for port 443 and names no protocol
//     (ap_set_listener). Sifruno does not match the addresses, so such a
//     virtual host on an https port is a note, and its certificate is not
//     taken.
//   - Each SSLCertificateFile and SSLCertificateKeyFile line adds to a
//     list (ssl_cmd_SSLCertificateFile pushes onto pks->cert_files): one
//     line per kind of key, for a server with an RSA and an ECDSA
//     certificate. The merge is neither the main server's lines appended
//     to the virtual host's nor the virtual host's alone
//     (modssl_ctx_cfg_merge_certkeys_array, from modssl_ctx_cfg_merge_server,
//     since 2.4.8, PR 56306 and 56353): the virtual host's lines take the
//     places of the main server's, up to CERTKEYS_IDX_MAX+1 (3 with ECC,
//     ssl_private.h), then the main server's lines past the virtual host's
//     count follow, then the virtual host's past 3. So a virtual host with
//     one certificate line of its own does not get the main server's first
//     one, but does get the main server's second and third, and one with
//     none gets them all. The two lists merge apart.
//   - ssl_init_server_certs loads each certificate of the merged list in
//     turn with the key line in the same place, or, with none there, the
//     key from the certificate file itself; OpenSSL keeps one certificate
//     per kind of key (SSL_CTX_use_certificate replaces the one of its
//     kind), so of two of one kind the later is served, and of two kinds a
//     visitor gets the one its browser takes. A virtual host that turns
//     TLS on and names no certificate thus serves the main server's last
//     certificate line with the key line in the same place. Sifruno takes
//     the last certificate of the merged list that is the virtual host's
//     own (apacheSite's, or one of a file it includes read after it), else
//     the main server's last, and a note names the main server's other
//     certificates Apache loads for the virtual host.
//   - mod_ssl reads the path of SSLCertificateFile, SSLCertificateKeyFile,
//     SSLCertificateChainFile, SSLCACertificateFile and
//     SSLCACertificatePath below ServerRoot when it is relative
//     (ssl_cmd_check_file and ssl_cmd_check_dir, ap_server_root_relative
//     in server/config.c; apr_filepath_merge, which drops "." and takes
//     ".." away from the path as written, as path.Join does). A
//     certificate or key named "pkcs11:" is not a path
//     (modssl_is_engine_id). ServerRoot runs as it is read (EXEC_ON_READ
//     in server/core.c), while Apache reads the whole configuration
//     (ap_read_config, server/main.c), and mod_ssl's lines run after it
//     (ap_process_config_tree), so the last ServerRoot read counts for
//     every one of them, also one read after them; Include patterns are
//     read below the ServerRoot read so far. ServerRoot is refused in a
//     virtual host (GLOBAL_ONLY). Without a ServerRoot line Apache uses
//     the one -d gives it, or the one built in (HTTPD_ROOT, apache2 -V:
//     /etc/apache2 on Debian and Ubuntu, whose apache2.conf leaves its
//     ServerRoot line commented out), which Sifruno does not know, so a
//     relative path is then a note and left as written, and the
//     certificate step refuses it. A -c "ServerRoot ..." on the command
//     line, read after the configuration, is not known either.
//
// Apache 2.4.58 with OpenSSL 3.0.13, run in a container from a
// configuration of its own on a loopback port, sent: for a virtual host
// with SSLEngine on and no certificate line, the main server's
// certificate (in <IfModule ssl_module>) with the main server's chain, and
// with no SSLCertificateKeyFile its key from the certificate file; for
// relative certificate, key, chain and CA paths, the files below the
// ServerRoot read after them, not below the one read before (apache2 -t
// without a ServerRoot line looked for /etc/apache2/ssl/own.crt); for a
// virtual host with its own RSA certificate and a main server with two,
// the main server's second for an RSA one, and, that second an ECDSA one,
// the virtual host's own to a client taking RSA and the main server's
// second to one taking ECDSA; for a virtual host without SSLEngine and
// without certificate lines on "Listen 127.0.0.1:PORT https", TLS with
// the main server's certificate at <VirtualHost 127.0.0.1:PORT> and
// plain http at <VirtualHost *:PORT>. With SSLEngine Optional it answered
// a TLS client in plain http (it waits for an RFC 2817 upgrade); mod_ssl
// configures that virtual host's certificate all the same, and Sifruno
// takes it.
type ApacheMain struct {
	// listed says Apache listed the files it reads.
	listed bool
	main   apacheTLSLines
	// vhosts are each <VirtualHost>'s lines, by its file and line
	// (vhostKey), the files it includes among them.
	vhosts map[string]*apacheTLSLines
	// https are the ports of Listen lines whose protocol is https, at
	// most maxHTTPSPorts.
	https []string
}

const maxHTTPSPorts = 16

// apacheTLSLines are one server's TLS lines: chain, CA file and CA
// folder, SSLEngine, ServerRoot (the main server's alone), and its
// certificate and key lists.
type apacheTLSLines struct {
	chain, ca, caPath, engine, root apacheTLSLine
	certs, keys                     apacheCertList
}

// of is the line of a directive that one line sets (name in lower case),
// or, for SSLCertificateFile and SSLCertificateKeyFile, the record of
// what may have added to the list.
func (t *apacheTLSLines) of(directive string) *apacheTLSLine {
	switch directive {
	case "sslcertificatechainfile":
		return &t.chain
	case "sslcacertificatefile":
		return &t.ca
	case "sslengine":
		return &t.engine
	case "serverroot":
		return &t.root
	case "sslcertificatefile":
		return &t.certs.maybe
	case "sslcertificatekeyfile":
		return &t.keys.maybe
	}
	return &t.caPath
}

// take records a line Apache applied to this server.
func (t *apacheTLSLines) take(directive, value, where string, included, main bool) {
	l := &t.certs
	switch directive {
	case "sslcertificatekeyfile":
		l = &t.keys
	case "sslcertificatefile":
	default:
		t.of(directive).take(value, where, included)
		return
	}
	if len(l.lines) == maxCertLines {
		l.maybe.doubtful(sitemodel.Item{Part: "rule", Text: directive + ": Apache's configuration has more than " + fmt.Sprint(maxCertLines) + " of these lines for one server, more than Sifruno follows, so which certificate or key Apache used is not known." + certNote, Where: where})
		return
	}
	l.lines = append(l.lines, apacheCertLine{value: value, where: where, included: included, main: main})
}

func (t *apacheTLSLines) doubtful(item sitemodel.Item) {
	for _, l := range []*apacheTLSLine{&t.chain, &t.ca, &t.caPath, &t.engine, &t.root, &t.certs.maybe, &t.keys.maybe} {
		l.doubtful(item)
	}
}

// apacheCertLine is one SSLCertificateFile or SSLCertificateKeyFile line:
// its value as written and where it stands; included says it is in a file
// a virtual host includes, main that it is the main server's. A key that
// is the certificate file itself, as no key line stands in its place, has
// self set.
type apacheCertLine struct {
	value, where         string
	included, main, self bool
}

// apacheCertList are a server's SSLCertificateFile or
// SSLCertificateKeyFile lines in the order Apache read them, at most
// maxCertLines, and maybe what may have added to them all the same.
type apacheCertList struct {
	lines []apacheCertLine
	maybe apacheTLSLine
}

const maxCertLines = 16

// certKeysMax is CERTKEYS_IDX_MAX+1 of a mod_ssl built with ECC, as every
// OpenSSL Apache 2.4 builds against has it.
const certKeysMax = 3

// mergeCertKeys is a virtual host's certificate or key list as mod_ssl
// merges it over the main server's (modssl_ctx_cfg_merge_certkeys_array).
func mergeCertKeys(main, vhost []apacheCertLine) []apacheCertLine {
	n := min(len(vhost), certKeysMax)
	out := slices.Clone(vhost[:n])
	if n < len(main) {
		out = append(out, main[n:]...)
	}
	return append(out, vhost[n:]...)
}

// apacheTLSLine is the line of one directive that holds for a server: the
// last one Apache read, its value as written and where it stands ("FILE
// line N"); included says it is in a file a virtual host includes. doubt
// are the lines and files Apache read after it, or with none read, that
// may have set it all the same, as notes for the site: at most
// maxTLSDoubts, and more counts the rest.
type apacheTLSLine struct {
	set, included bool
	value, where  string
	doubt         []sitemodel.Item
	more          int
}

const maxTLSDoubts = 4

func (l *apacheTLSLine) take(value, where string, included bool) {
	*l = apacheTLSLine{set: true, included: included, value: value, where: where}
}

func (l *apacheTLSLine) doubtful(item sitemodel.Item) {
	switch {
	case slices.Contains(l.doubt, item):
	case len(l.doubt) == maxTLSDoubts:
		l.more++
	default:
		l.doubt = append(l.doubt, item)
	}
}

func vhostKey(file string, line int) string { return fmt.Sprintf("%s\x00%d", file, line) }

// maxApacheWalk bounds the lines read across the list's files: a file
// named many times is read each time.
const maxApacheWalk = 1 << 21

// ParseApacheMain reads the chain and CA lines of Apache's configuration
// in the order Apache read them: the list ApacheIncludesCommand printed
// (inc, from ParseApacheIncludes) and inc.FilesCommand's answer (out). A
// nil inc, or a list that names no file, is a server whose Apache did not
// list its files; a nil out, when FilesCommand was not run or its answer
// could not be had, leaves every file not read. Either way Inherit notes
// what is not known on each site it matters for. An answer not in the
// command's form is ErrServer.
//
// The root wires it into serverSites once the virtual hosts are parsed
// and before ServerSites: run ApacheIncludesCommand (an exit status other
// than 0 is Apache's configuration error, as for ApacheVhostsCommand),
// ParseApacheIncludes, then FilesCommand when it is ok with at most
// MaxApacheMainAnswer bytes and one more, then ParseApacheMain and Inherit
// on the sites.
func ParseApacheMain(inc *ApacheIncludes, out []byte) (*ApacheMain, error) {
	m := &ApacheMain{vhosts: map[string]*apacheTLSLines{}}
	if inc == nil || len(inc.roots) == 0 {
		return m, nil
	}
	m.listed = true
	asked := inc.readable()
	files, err := apacheMainAnswer(out, asked)
	if err != nil {
		return nil, err
	}
	w := &apacheWalk{m: m, asked: asked, answer: files, confs: map[string]*apacheConf{}, budget: maxApacheWalk}
	for _, r := range inc.roots {
		w.file(r, apacheAt{}, r.file)
	}
	if inc.clipped || w.budget == 0 {
		m.main.doubtful(sitemodel.Item{Part: "rule", Text: "Apache reads more configuration than Sifruno follows (more than " + fmt.Sprint(maxApacheIncludes) + " files, or " + fmt.Sprint(maxApacheWalk) + " lines in all), so a certificate, key, chain or CA file set outside the virtual host, which it would inherit, is not known." + untrustedNote, Where: inc.roots[0].file})
	}
	return m, nil
}

// apacheWalk reads the list's files in the order Apache read them.
type apacheWalk struct {
	m      *ApacheMain
	asked  []string
	answer map[string][]byte
	confs  map[string]*apacheConf
	budget int
}

// apacheConf is one file of the list as read: its sections and lines
// (htaccess.Parse, which reads Apache's syntax), its lines as written, and
// its Include lines in order; or why it was not read.
type apacheConf struct {
	nodes    []*htaccess.Node
	raw      []string
	includes []apacheIncludeLine
	why      string
}

// apacheIncludeLine is an Include or IncludeOptional line: the line Apache
// gives it (its last, when continued) and its pattern.
type apacheIncludeLine struct {
	end     int
	pattern string
}

// apacheAt is where the walk stands: in a virtual host (vhost; included
// when in a file it includes), in a section whose lines Apache refuses for
// a server or does not read (skip), or below the main server's outermost
// section whose condition is not known (cond, in condFile).
type apacheAt struct {
	vhost    *apacheTLSLines
	included bool
	skip     bool
	cond     *htaccess.Node
	condFile string
}

// dirSections apply their lines to some requests only. Apache refuses a
// chain or CA line in one, and an Include in one reads its files into it.
var dirSections = map[string]bool{
	"directory": true, "directorymatch": true, "files": true, "filesmatch": true, "location": true, "locationmatch": true,
	"if": true, "elseif": true, "else": true, "proxy": true, "proxymatch": true, "limit": true, "limitexcept": true,
	"requireall": true, "requireany": true, "requirenone": true, "authnprovideralias": true, "authzprovideralias": true,
}

func (w *apacheWalk) conf(file string) *apacheConf {
	if c, ok := w.confs[file]; ok {
		return c
	}
	c := &apacheConf{}
	w.confs[file] = c
	data, read := w.answer[file]
	switch {
	case !cleanPath(file):
		c.why = "its name holds characters Sifruno does not pass to the old server's shell"
	case !under(file, apacheConfigDirs):
		c.why = "it is outside the folders Sifruno reads Apache's configuration from (/etc/httpd, /etc/apache2, /usr/local/apache/conf and DirectAdmin's users' folders)"
	case !slices.Contains(w.asked, file):
		c.why = "Apache reads more than " + fmt.Sprint(MaxApacheMainFiles) + " files, more than Sifruno reads"
	case !read:
		c.why = "the old server's answer does not hold it"
	case len(data) > MaxConfigBytes:
		c.why = "it is larger than 1 MiB"
	}
	if c.why != "" {
		return c
	}
	f, err := htaccess.Parse(data)
	switch {
	case err != nil:
		c.why = "it is larger than 1 MiB"
		return c
	case len(f.Problems) > 0:
		c.why = fmt.Sprintf("its line %d could not be read (%s)", f.Problems[0].Line, f.Problems[0].Reason)
		return c
	}
	c.nodes = f.Nodes
	c.raw = strings.Split(strings.TrimPrefix(string(data), "\xef\xbb\xbf"), "\n")
	var collect func([]*htaccess.Node)
	collect = func(nodes []*htaccess.Node) {
		for _, n := range nodes {
			if n.Kind == htaccess.KindSection {
				collect(n.Children)
			} else if l, ok := c.include(n); ok {
				c.includes = append(c.includes, l)
			}
		}
	}
	collect(c.nodes)
	return c
}

// include reads an Include or IncludeOptional line.
func (c *apacheConf) include(n *htaccess.Node) (apacheIncludeLine, bool) {
	name := strings.ToLower(n.Name)
	if n.Kind != htaccess.KindDirective || name != "include" && name != "includeoptional" {
		return apacheIncludeLine{}, false
	}
	l := apacheIncludeLine{end: n.Line}
	if n.Continued {
		l.end = lastLine(c.raw, n.Line)
	}
	if len(n.Args) > 0 {
		l.pattern = n.Args[0]
	}
	return l, true
}

// lastLine is the last line of a line continued with a backslash from line
// first, as htaccess.Parse joins it; Apache gives an Include that line.
// Apache 2.4.58 listed the file of an Include continued from line 14 to 15
// after (15).
func lastLine(raw []string, first int) int {
	j := first
	for j < len(raw) && strings.HasSuffix(strings.TrimRight(raw[j-1], "\r"), "\\") {
		j++
	}
	return j
}

// apachePlace is one file of the list being read: where its files are
// placed at the Include lines that name them.
type apachePlace struct {
	f    *apacheInclude
	conf *apacheConf
	// next is the first of f's files not yet placed, seen the Include
	// lines read so far.
	next, seen int
}

// file reads one file of the list (from says where it is included), and
// notes the files it includes that no Include line of it took.
func (w *apacheWalk) file(f *apacheInclude, at apacheAt, from string) {
	c := w.conf(f.file)
	if c.why != "" {
		w.unread(f.file, from, c.why, at)
		return
	}
	p := &apachePlace{f: f, conf: c}
	w.nodes(p, c.nodes, at)
	for _, lost := range f.children[p.next:] {
		w.unread(lost.file, f.file, "Sifruno could not tell which line of "+clip(f.file)+" includes it", at)
	}
}

func (w *apacheWalk) nodes(p *apachePlace, nodes []*htaccess.Node, at apacheAt) {
	for _, n := range nodes {
		if w.budget == 0 {
			return
		}
		w.budget--
		name := strings.ToLower(n.Name)
		if n.Kind == htaccess.KindSection {
			w.nodes(p, n.Children, w.enter(p.f.file, n, name, at))
			continue
		}
		if l, ok := p.conf.include(n); ok {
			kids := p.place(l)
			if at.skip {
				continue
			}
			inner := at
			inner.included = at.vhost != nil
			for _, k := range kids {
				w.file(k, inner, fmt.Sprintf("%s line %d", p.f.file, l.end))
			}
			continue
		}
		if n.Kind == htaccess.KindDirective && apacheMainLines[name] {
			w.line(p.f.file, n, name, at)
		}
	}
}

// apacheMainLines are the directives the walk takes, in lower case.
var apacheMainLines = map[string]bool{
	"sslcertificatechainfile": true, "sslcacertificatefile": true, "sslcacertificatepath": true,
	"sslcertificatefile": true, "sslcertificatekeyfile": true, "sslengine": true, "serverroot": true, "listen": true,
}

// place takes the files Apache read for the Include line l: none unless
// the next file not yet placed carries l's line, as the first file of each
// Include does; then the files after it that carry the same line, or that
// l's pattern names and no later Include line of the file starts with.
// The list gives a second file of one pattern the line of the last
// Include Apache read before it (ApacheIncludesCommand), which may be any.
func (p *apachePlace) place(l apacheIncludeLine) []*apacheInclude {
	p.seen++
	ch := p.f.children
	if p.next == len(ch) || ch[p.next].line != l.end {
		return nil
	}
	j := p.next + 1
	for j < len(ch) && (ch[j].line == l.end || includeNames(l.pattern, ch[j].file) && !p.laterFirst(ch[j])) {
		j++
	}
	kids := ch[p.next:j]
	p.next = j
	return kids
}

// laterFirst reports a file that may be the first file of a later Include
// line of the file: it carries that line and the line's pattern names it.
func (p *apachePlace) laterFirst(f *apacheInclude) bool {
	return slices.ContainsFunc(p.conf.includes[min(p.seen, len(p.conf.includes)):], func(l apacheIncludeLine) bool {
		return l.end == f.line && includeNames(l.pattern, f.file)
	})
}

// includeNames reports whether an Include line's pattern names file, as
// Apache reads it (ap_process_fnmatch_configs in server/config.c): a path,
// absolute or below ServerRoot, with shell wildcards in any part, or a
// folder, which names every file below it (Apache 2.4.58 read a folder's
// files and its folder's files in name order). The list does not say
// ServerRoot, so a relative pattern is matched against the end of the
// name. path.Match lets "*" match a leading "." that apr_fnmatch's
// APR_FNM_PERIOD does not; a name that wrongly matches still has to come
// in the list's order.
func includeNames(pattern, file string) bool {
	if pattern == "" {
		return false
	}
	pat := path.Clean(pattern)
	want := strings.Split(strings.TrimPrefix(pat, "/"), "/")
	parts := strings.Split(strings.TrimPrefix(file, "/"), "/")
	for n := len(want); n <= len(parts); n++ {
		names := parts[n-len(want) : n]
		if path.IsAbs(pat) {
			if n != len(want) {
				break
			}
			names = parts[:n]
		}
		if ok, _ := path.Match(strings.Join(want, "/"), strings.Join(names, "/")); ok {
			return true
		}
	}
	return false
}

// enter is where the lines of section n stand.
func (w *apacheWalk) enter(file string, n *htaccess.Node, name string, at apacheAt) apacheAt {
	switch {
	case at.skip || at.vhost != nil:
		// A virtual host's lines count in any section, as apacheSite
		// reads them.
		return at
	case name == "virtualhost":
		lines := &apacheTLSLines{}
		w.m.vhosts[vhostKey(file, n.Line)] = lines
		return apacheAt{vhost: lines}
	case dirSections[name]:
		at.skip = true
		return at
	case name == "ifmodule" && len(n.Args) == 1:
		module, not := strings.CutPrefix(n.Args[0], "!")
		if module == "mod_ssl.c" || module == "ssl_module" {
			at.skip = not
			return at
		}
	}
	if at.cond == nil {
		at.cond, at.condFile = n, file
	}
	return at
}

// line takes one of apacheMainLines (name is the directive in lower case)
// for the server it stands in. A line Apache refuses (an SSLEngine other
// than On, Off or Optional, or a ServerRoot or Listen in a virtual host,
// which are GLOBAL_ONLY) is not taken: Apache would not have started.
func (w *apacheWalk) line(file string, n *htaccess.Node, name string, at apacheAt) {
	if at.skip {
		return
	}
	if name == "listen" {
		// A Listen line in a section whose condition is not known counts
		// too: it only ever makes a note.
		if at.vhost == nil {
			w.m.listen(n.Args)
		}
		return
	}
	if len(n.Args) != 1 || name == "sslengine" && !slices.Contains([]string{"on", "off", "optional"}, strings.ToLower(n.Args[0])) {
		return
	}
	where := fmt.Sprintf("%s line %d", file, n.Line)
	switch {
	case at.vhost != nil:
		if name != "serverroot" {
			at.vhost.take(name, n.Args[0], where, at.included, false)
		}
	case at.cond != nil:
		section := "<" + strings.TrimSpace(at.cond.Name+" "+clip(strings.Join(at.cond.Args, " "))) + "> (" + fmt.Sprintf("%s line %d", at.condFile, at.cond.Line) + ")"
		why := "a section Sifruno does not follow, so whether Apache applied the line is not known"
		switch strings.ToLower(at.cond.Name) {
		case "ifmodule":
			why = "which Apache reads only when that module is loaded (or, with !, is not), and Sifruno does not ask the old server's Apache which modules it loaded, so whether the line applied is not known"
		case "ifdefine", "ifversion", "iffile", "ifdirective", "ifsection":
			why = "which Apache reads only when its condition holds, and whether it held on the old server is not known"
		}
		w.m.main.of(name).doubtful(sitemodel.Item{Part: "rule", Text: n.Name + " " + clip(n.Args[0]) + ": Apache's main server sets this inside " + section + ", " + why + ". It is not taken for the virtual host." + lineAdvice(name), Where: where})
	default:
		w.m.main.take(name, n.Args[0], where, false, true)
	}
}

// lineAdvice ends a note on a main server's line that was not taken.
func lineAdvice(name string) string {
	switch name {
	case "sslcertificatefile", "sslcertificatekeyfile", "sslengine":
		return certNote
	case "serverroot":
		return " A relative certificate, key, chain or CA path is then read below another ServerRoot than the one Sifruno takes: name each such file by its full path on the old server, then try again."
	}
	return untrustedNote
}

// listen notes the port of a Listen line whose protocol is https: one
// that names https, or one for port 443 that names no protocol
// (ap_set_listener in server/listen.c).
func (m *ApacheMain) listen(args []string) {
	if len(args) == 0 || len(args) > 2 {
		return
	}
	port := addressPort(args[0])
	switch {
	case port == "", len(args) == 2 && !strings.EqualFold(args[1], "https"), len(args) == 1 && port != "443":
	case !slices.Contains(m.https, port) && len(m.https) < maxHTTPSPorts:
		m.https = append(m.https, port)
	}
}

// addressPort is the port of a Listen line's address or of a
// <VirtualHost> address ("443", "*:443", "[::]:443", "203.0.113.5:443"),
// "" when it names none.
func addressPort(a string) string {
	port := a
	if i := strings.LastIndexByte(a, ':'); i >= 0 {
		port = a[i+1:]
	}
	if port == "" || len(port) > 5 || strings.Trim(port, "0123456789") != "" {
		return ""
	}
	return port
}

// unread notes a file of the list that was not read (from says where it
// is included, why why) on the lines it may have set.
func (w *apacheWalk) unread(file, from, why string, at apacheAt) {
	if at.skip {
		return
	}
	if at.vhost != nil {
		at.vhost.doubtful(sitemodel.Item{Part: "rule", Text: "The virtual host includes " + clip(file) + ", and Sifruno did not read it: " + why + ". A certificate, key, chain or CA file it may name for the virtual host is not known." + untrustedNote, Where: from})
		return
	}
	w.m.main.doubtful(sitemodel.Item{Part: "rule", Text: "Apache reads " + clip(file) + " outside its virtual hosts, and Sifruno did not read it: " + why + ". A certificate, key, chain or CA file it may set for every virtual host is not known." + untrustedNote, Where: from})
}

// Inherit gives each site the TLS lines that hold for it from outside its
// own lines, as mod_ssl merges them (ApacheMain), in three steps.
//
// First the certificate and key (certificate). A virtual host that turns
// TLS on (SSLEngine On or Optional, its own or the main server's) and
// names no certificate gets a TLS with the main server's last
// SSLCertificateFile and the SSLCertificateKeyFile in the same place of
// the list, or that certificate file for its key; one whose certificate
// line is in a file it includes gets that line. A note of Part "info"
// then names the lines the certificate and key came from: TLSFiles has no
// field for it, and the plan shows the note beside the site. A virtual
// host with its own certificate keeps it, and gets the key mod_ssl pairs
// with it, a note naming it when that is not the virtual host's own line;
// the main server's certificates Apache also loads for it are a note. A
// site that turns TLS off, or sets no SSLEngine, gets no certificate; one
// that sets no SSLEngine on an https port while a certificate holds for
// it is a note. A main server's certificate, key or SSLEngine line in a
// section whose condition is not known, or a file not read, is a note
// where it may count.
//
// Then, for each site with a certificate, the chain, CA file and CA
// folder lines (inherit): the line of a file its virtual host includes,
// when Apache read it after the virtual host's own, and else, for a line
// the virtual host does not set, the main server's. TLS.ChainFrom and
// TLS.CAFrom then name that line. A CA folder that holds for the site
// while no chain file does is a note, as the virtual host's own is
// (apacheSite), and a chain file the site takes takes away the note on its
// own CA folder. What may have set a line all the same (a main server's
// line in a section whose condition is not known, a file not read, or a
// list Apache did not print) is a note naming it, for the chain whenever
// it may count and for the CA file and folder only while no chain file
// holds.
//
// Last, a relative certificate, key, chain or CA path, the virtual host's
// own or one it took, is read below the last ServerRoot (resolve). Without
// one it stays as written, with a note.
//
// A nil ApacheMain changes nothing. The root calls it on the []ApacheSite
// that ParseApache gave, before ServerSites merges them, as
// ParseApacheMain says.
func (m *ApacheMain) Inherit(sites []ApacheSite) {
	if m == nil {
		return
	}
	for i := range sites {
		s := &sites[i]
		var at apacheCertWhere
		if m.listed {
			at = m.certificate(s)
		}
		if s.TLS != nil {
			m.inherit(s)
			m.resolve(s, at)
		}
	}
}

// apacheCertWhere is where the certificate and key lines that hold for a
// site stand ("FILE line N"), "" when not known.
type apacheCertWhere struct{ cert, key string }

// certificate gives the site the certificate and key mod_ssl serves it
// (Inherit's first step), and says where their lines stand.
func (m *ApacheMain) certificate(s *ApacheSite) apacheCertWhere {
	loc := fmt.Sprintf("%s line %d", s.File, s.Line)
	vh := m.vhosts[vhostKey(s.File, s.Line)]
	if vh == nil {
		// The walk did not read this virtual host: whether it turns TLS on
		// is not known.
		if n := len(m.main.certs.lines); s.TLS == nil && n > 0 {
			c := m.main.certs.lines[n-1]
			s.note(sitemodel.Item{Part: "rule", Text: "Sifruno did not read this virtual host where Apache reads it (httpd -t -D DUMP_INCLUDES), so whether it turns TLS on (SSLEngine) with the main server's certificate, SSLCertificateFile " + clip(c.value) + " (" + c.where + "), is not known. It is not taken." + certNote, Where: loc})
		}
		return apacheCertWhere{}
	}
	certs := mergeCertKeys(m.main.certs.lines, vh.certs.lines)
	keys := mergeCertKeys(m.main.keys.lines, vh.keys.lines)
	engine, mainEngine := vh.engine, false
	if !engine.set {
		engine, mainEngine = m.main.engine, true
	}
	// What may have set a certificate, key or SSLEngine all the same.
	maybeCert := apacheHeld{apacheTLSLine: vh.certs.maybe}
	maybeCert.doubt = append(slices.Clone(maybeCert.doubt), m.main.certs.maybe.doubt...)
	maybeCert.more += m.main.certs.maybe.more
	tls := s.TLS
	// The certificate is the main server's or a file's the virtual host
	// includes, not apacheSite's: SSLEngine decides.
	if tls == nil || len(vh.certs.lines) == 0 {
		switch {
		case tls != nil && tls.Certificate != "":
			// apacheSite read a certificate line the walk did not.
			return apacheCertWhere{}
		case !engine.set:
			if len(certs) > 0 {
				m.httpsDefault(s, certs[len(certs)-1])
				s.doubts(apacheHeld{apacheTLSLine: vh.engine})
				s.doubts(apacheHeld{apacheTLSLine: m.main.engine})
			}
			return apacheCertWhere{}
		case strings.EqualFold(engine.value, "off"):
			return apacheCertWhere{}
		case len(certs) == 0:
			s.doubts(maybeCert)
			if len(maybeCert.doubt) == 0 {
				s.note(sitemodel.Item{Part: "rule", Text: "The virtual host turns TLS on (SSLEngine " + clip(engine.value) + ", " + engine.where + ") and no SSLCertificateFile holds for it, so Apache served it a certificate a module gave it (mod_md's, for one), or none. That certificate is not copied.", Where: loc})
			}
			return apacheCertWhere{}
		}
	}
	// The certificate Sifruno takes: the virtual host's last line, own or
	// included, else the main server's last; i is its place in the list.
	i := len(certs) - 1
	if n := len(vh.certs.lines); n > 0 && n <= certKeysMax {
		i = n - 1
	}
	cert := certs[i]
	key := apacheCertLine{value: cert.value, where: cert.where, included: cert.included, main: cert.main, self: true}
	if i < len(keys) {
		key = keys[i]
	}
	if tls == nil {
		tls = &TLSFiles{}
		s.TLS = tls
	}
	keyFrom := "from that same file, as no SSLCertificateKeyFile stands in its place"
	if !key.self {
		keyFrom = "from " + lineName("SSLCertificateKeyFile", key)
	}
	switch {
	case cert.main || cert.included:
		intro := ""
		if tls.Certificate == "" {
			intro = "The virtual host turns TLS on (SSLEngine " + clip(engine.value) + ", " + engine.where + ")"
			none := " and names no certificate of its own"
			if mainEngine {
				intro = "Apache's main server turns TLS on for the virtual host, which does not set SSLEngine itself (SSLEngine " + clip(engine.value) + ", " + engine.where + ")"
				none = ", and the virtual host names no certificate of its own"
			}
			if cert.main {
				intro += none
			}
			intro += ". "
		}
		s.note(sitemodel.Item{Part: "info", Text: intro + "Apache served it the certificate in " + lineName("SSLCertificateFile", cert) + ", with the key " + keyFrom + ". The move copies that certificate.", Where: cert.where})
		if cert.main {
			s.doubts(maybeCert)
		}
		if mainEngine {
			s.doubts(apacheHeld{apacheTLSLine: m.main.engine})
		}
	case tls.Key != key.value:
		s.note(sitemodel.Item{Part: "info", Text: "Apache read the key of the virtual host's certificate " + clip(cert.value) + " " + keyFrom + ": mod_ssl pairs each SSLCertificateFile line with the SSLCertificateKeyFile line in the same place of the list it merges from the virtual host's lines and the main server's. The move reads the key from there.", Where: key.where})
	}
	if len(vh.keys.lines) == 0 {
		s.doubts(apacheHeld{apacheTLSLine: m.main.keys.maybe})
	}
	tls.Certificate, tls.Key = cert.value, key.value
	for j, c := range certs {
		if j != i && c.main {
			s.note(sitemodel.Item{Part: "rule", Text: "Apache also loads the main server's SSLCertificateFile " + clip(c.value) + " for this virtual host, as mod_ssl keeps the main server's certificate lines past the virtual host's own. A visitor gets the last certificate Apache loaded of the kind of key the visitor's browser takes (RSA or ECDSA), which may be that one; the move copies " + clip(cert.value) + " only.", Where: c.where})
		}
	}
	return apacheCertWhere{cert: cert.where, key: key.where}
}

// lineName names a certificate or key line in a note: "the main server's
// SSLCertificateFile /x (FILE line N)", or one in a file the virtual host
// includes.
func lineName(directive string, l apacheCertLine) string {
	switch {
	case l.main:
		return "the main server's " + directive + " " + clip(l.value) + " (" + l.where + ")"
	case l.included:
		return directive + " " + clip(l.value) + ", in a file the virtual host includes (" + l.where + ")"
	}
	return directive + " " + clip(l.value) + " (" + l.where + ")"
}

// httpsDefault notes a site that sets no SSLEngine, on a port a Listen
// line makes https, while a certificate (cert) holds for it: mod_ssl then
// turns TLS on if Apache gave its address that Listen line's protocol,
// which Sifruno does not match (ApacheMain).
func (m *ApacheMain) httpsDefault(s *ApacheSite, cert apacheCertLine) {
	if !slices.ContainsFunc(s.Addresses, func(a string) bool { return slices.Contains(m.https, addressPort(a)) }) {
		return
	}
	s.note(sitemodel.Item{Part: "rule", Text: "The virtual host sets no SSLEngine, and mod_ssl turns TLS on for such a virtual host when its address takes the https protocol of a Listen line (one for port 443, or one ending in https, with the same address and port) and a certificate holds for it, here " + lineName("SSLCertificateFile", cert) + ". Whether its address took that protocol is not known, so the certificate is not taken." + certNote, Where: fmt.Sprintf("%s line %d", s.File, s.Line)})
}

// resolve reads the site's relative certificate, key, chain and CA paths
// below ServerRoot, as mod_ssl does (ApacheMain; Inherit's last step). at
// says where the certificate and key lines stand; the chain and CA lines
// stand at ChainFrom and CAFrom, or are the virtual host's own.
func (m *ApacheMain) resolve(s *ApacheSite, at apacheCertWhere) {
	tls := s.TLS
	loc := fmt.Sprintf("%s line %d", s.File, s.Line)
	var own apacheTLSLines
	if vh := m.vhosts[vhostKey(s.File, s.Line)]; vh != nil {
		own = *vh
	}
	where := func(ws ...string) string {
		for _, w := range ws {
			if w != "" {
				return w
			}
		}
		return loc
	}
	done := map[string]string{}
	for _, f := range []struct {
		directive, where string
		path             *string
		engine           bool
	}{
		{"SSLCertificateFile", where(at.cert), &tls.Certificate, true},
		{"SSLCertificateKeyFile", where(at.key), &tls.Key, true},
		{"SSLCertificateChainFile", where(tls.ChainFrom, own.chain.where), &tls.Chain, false},
		{"SSLCACertificateFile", where(tls.CAFrom, own.ca.where), &tls.CA, false},
	} {
		v := *f.path
		switch r, ok := done[v]; {
		case v == "" || path.IsAbs(v) || f.engine && strings.HasPrefix(v, "pkcs11:"):
		case ok:
			*f.path = r
		default:
			*f.path = m.relative(s, f.directive, v, f.where)
			done[v] = *f.path
		}
	}
}

// relative is a relative path (value, of directive at where) below the
// last ServerRoot, or value with a note on the site when that is not
// known.
func (m *ApacheMain) relative(s *ApacheSite, directive, value, where string) string {
	root := m.main.root
	s.doubts(apacheHeld{apacheTLSLine: root})
	if root.set && path.IsAbs(root.value) {
		return path.Join(root.value, value)
	}
	const fix = " Name the file by its full path in that line on the old server, then try again."
	why := "the configuration sets no ServerRoot, so Apache read it below the one it was started with or built with (Debian and Ubuntu build in /etc/apache2), which Sifruno does not know"
	switch {
	case !m.listed:
		why = "Apache did not list the files it reads, so Sifruno does not know its ServerRoot"
	case root.set:
		why = "ServerRoot " + clip(root.value) + " (" + root.where + ") is itself relative, below the folder Apache was started in, which Sifruno does not know"
	}
	s.note(sitemodel.Item{Part: "rule", Text: directive + " " + clip(value) + ": a relative path, which Apache reads below its ServerRoot, and " + why + ", so Sifruno cannot read the file." + fix, Where: where})
	return value
}

func (m *ApacheMain) inherit(s *ApacheSite) {
	tls := s.TLS
	if !m.listed {
		if tls.Chain == "" {
			s.note(sitemodel.Item{Part: "rule", Text: "Apache did not list the files it reads (httpd -t -D DUMP_INCLUDES, from Apache 2.4.23), so a certificate chain or CA file set outside the virtual host, which it would inherit, is not known." + untrustedNote, Where: fmt.Sprintf("%s line %d", s.File, s.Line)})
		}
		return
	}
	vh := m.vhosts[vhostKey(s.File, s.Line)]
	if vh == nil {
		vh = &apacheTLSLines{}
	}
	chain := held(vh.chain, m.main.chain, tls.Chain != "")
	if chain.from {
		tls.Chain, tls.ChainFrom = chain.value, chain.where
	}
	ca := held(vh.ca, m.main.ca, tls.CA != "")
	if ca.from {
		tls.CA, tls.CAFrom = ca.value, ca.where
	}
	caPath := held(vh.caPath, m.main.caPath, s.caPath != nil)
	s.doubts(chain)
	// mod_ssl builds no chain from a CA folder beside a chain file, and the
	// virtual host's own folder does not hold once a file it includes sets
	// another after it.
	if s.caPath != nil && (tls.Chain != "" || caPath.from) {
		s.Notes = slices.DeleteFunc(s.Notes, func(i sitemodel.Item) bool { return i == *s.caPath })
	}
	if tls.Chain != "" {
		return
	}
	s.doubts(ca)
	if caPath.from {
		how := "which the virtual host inherits from Apache's main server"
		if caPath.included {
			how = "in a file the virtual host includes"
		}
		s.note(sitemodel.Item{Part: "rule", Text: "SSLCACertificatePath " + clip(caPath.value) + ", " + how + ": " + caPathNote, Where: caPath.where})
	}
	s.doubts(caPath)
}

// apacheHeld is the line that holds for a virtual host for one directive,
// with what may have set it all the same; from says the site takes it, as
// it is not one of the virtual host's own lines, which apacheSite read.
type apacheHeld struct {
	apacheTLSLine
	from bool
}

// held is the line that holds: the virtual host's last (vh), its own or
// in a file it includes, which the site takes unless apacheSite read it
// (own); else, when apacheSite found none either, the main server's, with
// what the virtual host's included files may set before the main server's
// doubts.
func held(vh, main apacheTLSLine, own bool) apacheHeld {
	switch {
	case vh.set:
		return apacheHeld{vh, vh.included || !own}
	case own:
		return apacheHeld{}
	}
	h := apacheHeld{main, main.set}
	h.doubt = append(slices.Clone(vh.doubt), main.doubt...)
	h.more += vh.more
	return h
}

// doubts notes what may have set a line all the same.
func (s *ApacheSite) doubts(h apacheHeld) {
	for _, d := range h.doubt {
		s.note(d)
	}
	if h.more > 0 {
		s.note(sitemodel.Item{Part: "rule", Text: fmt.Sprintf("%d more lines or files of Apache's configuration may set the certificate's chain or CA file for this virtual host, as the notes above say.", h.more), Where: fmt.Sprintf("%s line %d", s.File, s.Line)})
	}
}

func (s *ApacheSite) note(item sitemodel.Item) {
	if !slices.Contains(s.Notes, item) {
		s.Notes = append(s.Notes, item)
	}
}
