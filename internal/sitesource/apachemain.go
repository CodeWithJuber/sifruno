package sitesource

// The chain and CA lines Apache's main server sets outside a virtual
// host, and those of files a virtual host includes (ApacheMain): moved
// here from apache.go unchanged, so the virtual host's own lines and the
// main server's can change apart.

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

// ApacheMain is what holds for the virtual hosts' certificate chains
// beyond the lines apacheSite reads in a virtual host itself: the
// SSLCertificateChainFile, SSLCACertificateFile and SSLCACertificatePath
// lines of Apache's main server, which a virtual host that sets none of
// its own inherits, and those in files a virtual host includes.
// ParseApacheMain reads them; Inherit gives them to the sites.
//
// How Apache comes to them (github.com/apache/httpd, 2.4.58):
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
type ApacheMain struct {
	// listed says Apache listed the files it reads.
	listed bool
	main   apacheTLSLines
	// vhosts are each <VirtualHost>'s lines, by its file and line
	// (vhostKey), the files it includes among them.
	vhosts map[string]*apacheTLSLines
}

// apacheTLSLines are one server's chain, CA file and CA folder lines.
type apacheTLSLines struct{ chain, ca, caPath apacheTLSLine }

func (t *apacheTLSLines) of(directive string) *apacheTLSLine {
	switch directive {
	case "sslcertificatechainfile":
		return &t.chain
	case "sslcacertificatefile":
		return &t.ca
	}
	return &t.caPath
}

func (t *apacheTLSLines) doubtful(item sitemodel.Item) {
	t.chain.doubtful(item)
	t.ca.doubtful(item)
	t.caPath.doubtful(item)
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
		m.main.doubtful(sitemodel.Item{Part: "rule", Text: "Apache reads more configuration than Sifruno follows (more than " + fmt.Sprint(maxApacheIncludes) + " files, or " + fmt.Sprint(maxApacheWalk) + " lines in all), so a certificate chain or CA file set outside the virtual host, which it would inherit, is not known." + untrustedNote, Where: inc.roots[0].file})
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
		if n.Kind == htaccess.KindDirective && (name == "sslcertificatechainfile" || name == "sslcacertificatefile" || name == "sslcacertificatepath") {
			w.line(p.f.file, n, name, at)
		}
	}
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

// line takes a chain, CA file or CA folder line (name is the directive in
// lower case) for the server it stands in.
func (w *apacheWalk) line(file string, n *htaccess.Node, name string, at apacheAt) {
	if at.skip || len(n.Args) != 1 {
		return
	}
	where := fmt.Sprintf("%s line %d", file, n.Line)
	switch {
	case at.vhost != nil:
		at.vhost.of(name).take(n.Args[0], where, at.included)
	case at.cond != nil:
		section := "<" + strings.TrimSpace(at.cond.Name+" "+clip(strings.Join(at.cond.Args, " "))) + "> (" + fmt.Sprintf("%s line %d", at.condFile, at.cond.Line) + ")"
		why := "a section Sifruno does not follow, so whether Apache applied the line is not known"
		switch strings.ToLower(at.cond.Name) {
		case "ifmodule":
			why = "which Apache reads only when that module is loaded (or, with !, is not), and Sifruno does not ask the old server's Apache which modules it loaded, so whether the line applied is not known"
		case "ifdefine", "ifversion", "iffile", "ifdirective", "ifsection":
			why = "which Apache reads only when its condition holds, and whether it held on the old server is not known"
		}
		w.m.main.of(name).doubtful(sitemodel.Item{Part: "rule", Text: n.Name + " " + clip(n.Args[0]) + ": Apache's main server sets this inside " + section + ", " + why + ". It is not taken for the virtual host." + untrustedNote, Where: where})
	default:
		w.m.main.of(name).take(n.Args[0], where, false)
	}
}

// unread notes a file of the list that was not read (from says where it
// is included, why why) on the lines it may have set.
func (w *apacheWalk) unread(file, from, why string, at apacheAt) {
	if at.skip {
		return
	}
	if at.vhost != nil {
		at.vhost.doubtful(sitemodel.Item{Part: "rule", Text: "The virtual host includes " + clip(file) + ", and Sifruno did not read it: " + why + ". A certificate chain or CA file it may name for the virtual host is not known." + untrustedNote, Where: from})
		return
	}
	w.m.main.doubtful(sitemodel.Item{Part: "rule", Text: "Apache reads " + clip(file) + " outside its virtual hosts, and Sifruno did not read it: " + why + ". A certificate chain or CA file it may set for every virtual host is not known." + untrustedNote, Where: from})
}

// Inherit gives each site with a certificate the chain, CA file and CA
// folder lines that hold for it from outside its own lines, as mod_ssl
// merges them (ApacheMain): the line of a file its virtual host includes,
// when Apache read it after the virtual host's own, and else, for a line
// the virtual host does not set, the main server's. TLS.ChainFrom and
// TLS.CAFrom then name that line. A CA folder that holds for the site
// while no chain file does is a note, as the virtual host's own is
// (apacheSite), and a chain file the site takes takes away the note on its
// own CA folder. What may have set a line all the same (a main server's
// line in a section whose condition is not known, a file not read, or a
// list Apache did not print) is a note naming it, for the chain whenever
// it may count and for the CA file and folder only while no chain file
// holds. A nil ApacheMain changes nothing.
//
// The root calls it on the []ApacheSite that ParseApache gave, before
// ServerSites merges them, as ParseApacheMain says.
func (m *ApacheMain) Inherit(sites []ApacheSite) {
	if m == nil {
		return
	}
	for i := range sites {
		if sites[i].TLS != nil {
			m.inherit(&sites[i])
		}
	}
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
