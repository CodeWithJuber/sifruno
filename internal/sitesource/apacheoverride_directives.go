package sitesource

// Which lines of a .htaccess, beside its PHP lines (apachefolderphp.go),
// the old server's Apache let the file hold: RefusedHtaccess
// (apacheoverride.go) judges each line of a file Apache read by the
// AllowOverride groups and the AllowOverrideList that held for its folder
// (htaccessRead), from the directive's declaration in httpd 2.4.58
// (htaccessDirectives).
//
// How Apache reads a .htaccess (github.com/apache/httpd, 2.4.58,
// ap_parse_htaccess in server/config.c): it builds the file's lines into a
// tree (ap_build_config), running each EXEC_ON_READ line as it meets it,
// such as <IfModule>; then it runs the other lines in order
// (ap_walk_config). The first error ends both and answers the request with
// 500, so an error while it builds comes before any line it runs after.
// For each line:
//
//   - A name no loaded module declares is "Invalid command '...'"
//     (ap_walk_config_sub), or, under Nonfatal=Unknown or =All, a line
//     Apache skips with a warning (AH02296).
//   - A directive whose req_override shares no group with AllowOverride,
//     and that AllowOverrideList does not name, is "... not allowed here",
//     or "not allowed in <Files> context" within a section (invoke_cmd),
//     or, under Nonfatal=Override or =All, a line Apache skips with a
//     warning (AH02295): a section with every line in it.
//   - <Files>, <FilesMatch>, <Limit>, <LimitExcept>, <If>, <ElseIf> and
//     <Else> run the lines they hold as Apache reads the file, under the
//     file's AllowOverride (filesection, ap_limit_section and ifsection in
//     server/core.c keep it in a .htaccess), so each line in them is judged
//     as one outside them, whatever file, method or condition they name.
//   - <RequireAll>, <RequireAny> and <RequireNone> run theirs too, but
//     under AuthConfig alone, without Nonfatal (add_authz_section in
//     modules/aaa/mod_authz_core.c).
//   - <IfModule>, <IfDefine>, <IfFile>, <IfDirective> and <IfSection>
//     (start_cond_section) build the lines they hold only when their
//     condition holds, and skip them otherwise.
//
// The scan gives a file's lines one after the other (htaccess.Finding),
// without the section each stands in or what an <IfModule> names, so
// Sifruno cannot tell which lines after such a section, or after one Apache
// skipped or ran under AuthConfig alone, it holds, nor whether Apache read
// them: it judges a file's lines up to the first such section, and none
// after it. It does not judge a line htaccessDirectives does not name, nor
// one of a module where Apache's list of loaded modules was not read, nor
// the flags of an Options line AllowOverride allowed (Options=LIST, and the
// flags Options allows without one, set_options), nor a line only
// AllowOverrideList allowed that Apache allows only in its own
// configuration files; after such a line it names no line Nonfatal made
// Apache skip, since Apache may have stopped there.

import (
	"strconv"
	"strings"

	"sifruno/internal/htaccess"
)

// htaccessSection is how Apache reads the lines a section of a .htaccess
// holds: sectionWalked, with the file, under its AllowOverride;
// sectionAuthz, with the file, under AuthConfig alone; sectionCond, only
// when its condition holds. sectionNone is a directive that is not a
// section.
type htaccessSection int

const (
	sectionNone htaccessSection = iota
	sectionWalked
	sectionAuthz
	sectionCond
)

// htaccessDirective is a directive as httpd 2.4.58 declares it (AP_INIT_*):
// req, the AllowOverride groups of its req_override (0 for one declared
// RSRC_CONF or ACCESS_CONF only, which Apache allows only in its own
// configuration files); module, the modules that declare it, by the name
// Apache's list of loaded modules shows, separated by spaces ("" for the
// core, which is always loaded); readTime, an EXEC_ON_READ line, which
// Apache runs as it reads the file; and section, how Apache reads the
// lines a section holds.
type htaccessDirective struct {
	req      int
	module   string
	readTime bool
	section  htaccessSection
}

// htaccessDirectives are the directives Sifruno judges in a .htaccess, by
// name in lower case, a section's with its "<" ("<files"): each is one
// AP_INIT_* declaration of httpd 2.4.58 (github.com/apache/httpd, tag
// 2.4.58), in the file named above it. A directive not here is not
// judged. php_value, php_flag, php_admin_value and php_admin_flag are
// HtaccessFolderPHP's (phpDirective).
var htaccessDirectives = map[string]htaccessDirective{
	// server/core.c, core_cmds: the lines a .htaccess may hold under a
	// group.
	"acceptpathinfo":      {req: orFileInfo},
	"adddefaultcharset":   {req: orFileInfo},
	"cgipassauth":         {req: orAuthCfg},
	"cgivar":              {req: orFileInfo},
	"contentdigest":       {req: orOptions},
	"defaulttype":         {req: orFileInfo},
	"enablemmap":          {req: orFileInfo},
	"enablesendfile":      {req: orFileInfo},
	"error":               {req: orAll},
	"errordocument":       {req: orFileInfo},
	"fileetag":            {req: orFileInfo},
	"forcetype":           {req: orFileInfo},
	"limitrequestbody":    {req: orAll},
	"limitxmlrequestbody": {req: orAll},
	"options":             {req: orOptions},
	"qualifyredirecturl":  {req: orFileInfo},
	"rlimitcpu":           {req: orAll},
	"rlimitmem":           {req: orAll},
	"rlimitnproc":         {req: orAll},
	"serversignature":     {req: orAll},
	"sethandler":          {req: orFileInfo},
	"setinputfilter":      {req: orFileInfo},
	"setoutputfilter":     {req: orFileInfo},
	// server/core.c, core_cmds: lines declared RSRC_CONF or ACCESS_CONF
	// only, which no AllowOverride group allows.
	"accessfilename":         {},
	"allowencodedslashes":    {},
	"allowoverride":          {},
	"allowoverridelist":      {},
	"documentroot":           {},
	"hostnamelookups":        {},
	"limitinternalrecursion": {},
	"loglevel":               {},
	"serveradmin":            {},
	"serveralias":            {},
	"servername":             {},
	"timeout":                {},
	"traceenable":            {},
	"usecanonicalname":       {},
	// server/core.c, core_cmds: EXEC_ON_READ lines declared RSRC_CONF or
	// ACCESS_CONF only.
	"define":          {readTime: true},
	"undefine":        {readTime: true},
	"include":         {readTime: true},
	"includeoptional": {readTime: true},
	// server/core.c, core_cmds: the sections a .htaccess may hold.
	// <Directory>, <DirectoryMatch>, <Location>, <LocationMatch> and
	// <VirtualHost> are RSRC_CONF, and the scan finds a file that holds
	// one malformed (htaccess.FileResult.Problems), which RefusedHtaccess
	// does not judge.
	"<files":       {req: orAll, section: sectionWalked},
	"<filesmatch":  {req: orAll, section: sectionWalked},
	"<limit":       {req: orLimit | orAuthCfg, section: sectionWalked},
	"<limitexcept": {req: orLimit | orAuthCfg, section: sectionWalked},
	"<if":          {req: orAll, section: sectionWalked},
	"<elseif":      {req: orAll, section: sectionWalked},
	"<else":        {req: orAll, section: sectionWalked},
	"<ifmodule":    {req: orAll, readTime: true, section: sectionCond},
	"<ifdefine":    {req: orAll, readTime: true, section: sectionCond},
	"<iffile":      {req: orAll, readTime: true, section: sectionCond},
	"<ifdirective": {req: orAll, readTime: true, section: sectionCond},
	"<ifsection":   {req: orAll, readTime: true, section: sectionCond},
	// modules/mappers/mod_rewrite.c, command_table.
	"rewriteengine":  {req: orFileInfo, module: "rewrite_module"},
	"rewriteoptions": {req: orFileInfo, module: "rewrite_module"},
	"rewritebase":    {req: orFileInfo, module: "rewrite_module"},
	"rewritecond":    {req: orFileInfo, module: "rewrite_module"},
	"rewriterule":    {req: orFileInfo, module: "rewrite_module"},
	"rewritemap":     {module: "rewrite_module"},
	// modules/metadata/mod_headers.c, headers_cmds.
	"header":        {req: orFileInfo, module: "headers_module"},
	"requestheader": {req: orFileInfo, module: "headers_module"},
	// modules/mappers/mod_alias.c, alias_cmds.
	"redirect":          {req: orFileInfo, module: "alias_module"},
	"redirectmatch":     {req: orFileInfo, module: "alias_module"},
	"redirecttemp":      {req: orFileInfo, module: "alias_module"},
	"redirectpermanent": {req: orFileInfo, module: "alias_module"},
	"redirectrelative":  {req: orFileInfo, module: "alias_module"},
	"aliaspreservepath": {req: orFileInfo, module: "alias_module"},
	"alias":             {module: "alias_module"},
	"scriptalias":       {module: "alias_module"},
	"aliasmatch":        {module: "alias_module"},
	"scriptaliasmatch":  {module: "alias_module"},
	// modules/http/mod_mime.c, mime_cmds.
	"addcharset":         {req: orFileInfo, module: "mime_module"},
	"addencoding":        {req: orFileInfo, module: "mime_module"},
	"addhandler":         {req: orFileInfo, module: "mime_module"},
	"addinputfilter":     {req: orFileInfo, module: "mime_module"},
	"addlanguage":        {req: orFileInfo, module: "mime_module"},
	"addoutputfilter":    {req: orFileInfo, module: "mime_module"},
	"addtype":            {req: orFileInfo, module: "mime_module"},
	"defaultlanguage":    {req: orFileInfo, module: "mime_module"},
	"multiviewsmatch":    {req: orFileInfo, module: "mime_module"},
	"removecharset":      {req: orFileInfo, module: "mime_module"},
	"removeencoding":     {req: orFileInfo, module: "mime_module"},
	"removehandler":      {req: orFileInfo, module: "mime_module"},
	"removeinputfilter":  {req: orFileInfo, module: "mime_module"},
	"removelanguage":     {req: orFileInfo, module: "mime_module"},
	"removeoutputfilter": {req: orFileInfo, module: "mime_module"},
	"removetype":         {req: orFileInfo, module: "mime_module"},
	"typesconfig":        {module: "mime_module"},
	"modmimeusepathinfo": {module: "mime_module"},
	// modules/mappers/mod_dir.c, dir_cmds (DIR_CMD_PERMS is OR_INDEXES).
	"fallbackresource":       {req: orIndexes, module: "dir_module"},
	"directoryindex":         {req: orIndexes, module: "dir_module"},
	"directoryslash":         {req: orIndexes, module: "dir_module"},
	"directorycheckhandler":  {req: orIndexes, module: "dir_module"},
	"directoryindexredirect": {req: orIndexes, module: "dir_module"},
	// modules/metadata/mod_expires.c, expires_cmds (DIR_CMD_PERMS is
	// OR_INDEXES).
	"expiresactive":  {req: orIndexes, module: "expires_module"},
	"expiresbytype":  {req: orIndexes, module: "expires_module"},
	"expiresdefault": {req: orIndexes, module: "expires_module"},
	// modules/generators/mod_autoindex.c, autoindex_cmds (DIR_CMD_PERMS
	// is OR_INDEXES).
	"addicon":           {req: orIndexes, module: "autoindex_module"},
	"addiconbytype":     {req: orIndexes, module: "autoindex_module"},
	"addiconbyencoding": {req: orIndexes, module: "autoindex_module"},
	"addalt":            {req: orIndexes, module: "autoindex_module"},
	"addaltbytype":      {req: orIndexes, module: "autoindex_module"},
	"addaltbyencoding":  {req: orIndexes, module: "autoindex_module"},
	"indexoptions":      {req: orIndexes, module: "autoindex_module"},
	"indexorderdefault": {req: orIndexes, module: "autoindex_module"},
	"indexignore":       {req: orIndexes, module: "autoindex_module"},
	"indexignorereset":  {req: orIndexes, module: "autoindex_module"},
	"adddescription":    {req: orIndexes, module: "autoindex_module"},
	"headername":        {req: orIndexes, module: "autoindex_module"},
	"readmename":        {req: orIndexes, module: "autoindex_module"},
	"fancyindexing":     {req: orAll, module: "autoindex_module"},
	"defaulticon":       {req: orIndexes, module: "autoindex_module"},
	"indexstylesheet":   {req: orIndexes, module: "autoindex_module"},
	"indexheadinsert":   {req: orIndexes, module: "autoindex_module"},
	// modules/metadata/mod_setenvif.c, setenvif_module_cmds.
	"setenvif":           {req: orFileInfo, module: "setenvif_module"},
	"setenvifnocase":     {req: orFileInfo, module: "setenvif_module"},
	"setenvifexpr":       {req: orFileInfo, module: "setenvif_module"},
	"browsermatch":       {req: orFileInfo, module: "setenvif_module"},
	"browsermatchnocase": {req: orFileInfo, module: "setenvif_module"},
	// modules/aaa/mod_authn_core.c, authn_cmds; AuthName also
	// modules/aaa/mod_auth_digest.c, digest_cmds, OR_AUTHCFG as well.
	"authtype": {req: orAuthCfg, module: "authn_core_module"},
	"authname": {req: orAuthCfg, module: "authn_core_module auth_digest_module"},
	// modules/aaa/mod_authn_file.c, authn_file_cmds.
	"authuserfile": {req: orAuthCfg, module: "authn_file_module"},
	// modules/aaa/mod_authz_core.c, authz_cmds. <RequireNotAll> is
	// declared only with AUTHZ_EXTRA_CONFIGS, which a stock build does not
	// set. modules/aaa/mod_authz_host.c declares no directive: it gives
	// Require its ip, host, local and forward-dns providers.
	"require":                     {req: orAuthCfg, module: "authz_core_module"},
	"authmerging":                 {req: orAuthCfg, module: "authz_core_module"},
	"authzsendforbiddenonfailure": {req: orAuthCfg, module: "authz_core_module"},
	"<requireall":                 {req: orAuthCfg, module: "authz_core_module", section: sectionAuthz},
	"<requireany":                 {req: orAuthCfg, module: "authz_core_module", section: sectionAuthz},
	"<requirenone":                {req: orAuthCfg, module: "authz_core_module", section: sectionAuthz},
	// modules/aaa/mod_access_compat.c, authz_host_cmds.
	"order":   {req: orLimit, module: "access_compat_module"},
	"allow":   {req: orLimit, module: "access_compat_module"},
	"deny":    {req: orLimit, module: "access_compat_module"},
	"satisfy": {req: orAuthCfg, module: "access_compat_module"},
	// modules/filters/mod_deflate.c, deflate_filter_cmds.
	"deflateinflatelimitrequestbody": {req: orAll, module: "deflate_module"},
	"deflateinflateratiolimit":       {req: orAll, module: "deflate_module"},
	"deflateinflateratioburst":       {req: orAll, module: "deflate_module"},
	"deflatefilternote":              {module: "deflate_module"},
	"deflatewindowsize":              {module: "deflate_module"},
	"deflatebuffersize":              {module: "deflate_module"},
	"deflatememlevel":                {module: "deflate_module"},
	"deflatecompressionlevel":        {module: "deflate_module"},
	"deflatealteretag":               {module: "deflate_module"},
	// modules/aaa/mod_auth_basic.c, auth_basic_cmds.
	"authbasicprovider":           {req: orAuthCfg, module: "auth_basic_module"},
	"authbasicauthoritative":      {req: orAuthCfg, module: "auth_basic_module"},
	"authbasicfake":               {req: orAuthCfg, module: "auth_basic_module"},
	"authbasicusedigestalgorithm": {req: orAuthCfg, module: "auth_basic_module"},
	// modules/metadata/mod_env.c, env_module_cmds.
	"passenv":  {req: orFileInfo, module: "env_module"},
	"setenv":   {req: orFileInfo, module: "env_module"},
	"unsetenv": {req: orFileInfo, module: "env_module"},
	// modules/filters/mod_filter.c, filter_cmds; FilterProtocol is left
	// out, as it is declared only without NO_PROTOCOL.
	"filterdeclare":         {req: orOptions, module: "filter_module"},
	"filterprovider":        {req: orOptions, module: "filter_module"},
	"filterchain":           {req: orOptions, module: "filter_module"},
	"addoutputfilterbytype": {req: orFileInfo, module: "filter_module"},
	"filtertrace":           {module: "filter_module"},
}

// phpDirective reports a PHP line (name in lower case), which
// HtaccessFolderPHP and HtaccessRootPHP judge.
func phpDirective(name string) bool {
	switch name {
	case "php_value", "php_flag", "php_admin_value", "php_admin_flag":
		return true
	}
	return false
}

// loaded says whether the old server's Apache knew the directive, by its
// list of loaded modules m: known when one of its modules is loaded, or it
// is the core's; judged is false when the list was not read.
func (d htaccessDirective) loaded(m ApacheModules) (known, judged bool) {
	if d.module == "" {
		return true, true
	}
	if m.modules == nil {
		return false, false
	}
	for _, id := range strings.Fields(d.module) {
		if m.listed(id) {
			return true, true
		}
	}
	return false, true
}

// needs says, for a note, which AllowOverride groups allow the directive.
func (d htaccessDirective) needs() string {
	switch d.req {
	case 0:
		return "Apache allows it only in its own configuration files"
	case orAll:
		return "any AllowOverride group would allow it"
	}
	var groups []string
	for _, g := range []struct {
		bit  int
		name string
	}{{orLimit, "Limit"}, {orOptions, "Options"}, {orFileInfo, "FileInfo"}, {orAuthCfg, "AuthConfig"}, {orIndexes, "Indexes"}} {
		if d.req&g.bit != 0 {
			groups = append(groups, g.name)
		}
	}
	return "it needs " + strings.Join(groups, " or ")
}

// judgedLine is a line of a .htaccess Apache refused or skipped: the
// scan's finding, its declaration, and whether Apache did not know it
// (unknown) rather than AllowOverride did not allow it.
type judgedLine struct {
	g       htaccess.Finding
	d       htaccessDirective
	unknown bool
}

// command is the line's directive as Apache names it in its errors:
// "RewriteRule", "<IfModule" for a section.
func (l judgedLine) command() string {
	return clip(strings.TrimSuffix(l.g.Directive, ">"))
}

// belongs says, for a note, which modules declare a line Apache did not
// know, and that its list of loaded modules names none of them.
func (l judgedLine) belongs() string {
	var mods []string
	for _, id := range strings.Fields(l.d.module) {
		mods = append(mods, "mod_"+strings.TrimSuffix(id, "_module")+" ("+id+")")
	}
	if len(mods) == 1 {
		return l.command() + " belongs to " + mods[0] + ", which its list of loaded modules (httpd -M) does not name"
	}
	return l.command() + " belongs to " + strings.Join(mods, " or ") + ", neither of which its list of loaded modules (httpd -M) names"
}

// judgeHtaccess is what the old server's Apache did with the lines of a
// .htaccess it read (f), by what it let the file hold (r) and the modules
// it loaded (mods), as far as Sifruno can tell. refused is the line whose
// error made it answer every request for the folder with 500: the first
// EXEC_ON_READ line it refused, or else the first other line; nil for
// none. skipped are the lines Nonfatal made it skip before that, up to the
// first line Sifruno cannot judge. It judges no line after the first
// section whose lines Apache may not have read, or read under AuthConfig
// alone, nor any after a section it skipped, as the scan does not say
// which lines such a section holds.
func judgeHtaccess(f htaccess.FileResult, r htaccessRead, mods ApacheModules) (refused *judgedLine, skipped []judgedLine) {
	var walked *judgedLine
	// unsure says an earlier line may have made Apache answer with an
	// error Sifruno cannot judge, so it names no line skipped after it.
	unsure := false
	for _, g := range f.Findings {
		name := strings.ToLower(g.Directive)
		if s, ok := strings.CutPrefix(name, "<"); ok {
			name = "<" + strings.TrimSuffix(s, ">")
		}
		if phpDirective(name) {
			continue
		}
		d, ok := htaccessDirectives[name]
		known, judged := d.loaded(mods)
		switch {
		case (!ok || !judged) && strings.HasPrefix(name, "<"):
			return walked, skipped
		case !ok || !judged:
			unsure = true
			continue
		}
		l := judgedLine{g: g, d: d, unknown: !known}
		var skip bool
		switch {
		case !known:
			skip = r.groups&nonfatalUnknown != 0
		case r.groups&d.req != 0 || r.list[name]:
			switch {
			case d.section == sectionCond, d.section == sectionAuthz, d.section != sectionNone && d.req == 0:
				return walked, skipped
			case d.req == 0, name == "options":
				// A line only the list allowed that Apache allows in its
				// own files only, or an Options line's flags.
				unsure = true
			}
			continue
		case r.groups&nonfatalOverride != 0 && d.readTime && d.section != sectionNone:
			// Apache skipped the section's line as it read it, then met
			// the lines in it and its closing line without it.
			return walked, skipped
		default:
			skip = r.groups&nonfatalOverride != 0
		}
		switch {
		case skip:
			if walked == nil && !unsure {
				skipped = append(skipped, l)
			}
			if d.section != sectionNone {
				return walked, skipped
			}
		case d.readTime:
			return &l, skipped
		case walked == nil:
			walked = &l
		}
	}
	return walked, skipped
}

// refusedWarning is the warning on a .htaccess the old server's Apache
// read (f), by what it let the file hold (r) and the modules it loaded
// (mods) (judgeHtaccess): that Apache answered every request for its
// folder, or for the website, with 500, or that it skipped lines of it;
// ok is false when neither.
func (r htaccessRead) refusedWarning(f htaccess.FileResult, mods ApacheModules) (w htaccess.FileWarning, ok bool) {
	refused, skipped := judgeHtaccess(f, r, mods)
	root := f.URLPath == "/"
	head, place, there := "the old server's Apache answered the folder "+clip(f.URLPath)+" and those below it with 500", "the folder "+clip(f.URLPath), "that folder"
	if root {
		head, place, there = "the old server's Apache answered every request for the website with 500", "the website", "the website"
	}
	switch {
	case refused != nil:
		w = htaccess.FileWarning{File: f.Path, Line: refused.g.Line, Directive: clip(refused.g.Directive)}
		if refused.unknown {
			w.Reason = head + " (Invalid command '" + refused.command() + "'): " + refused.belongs() + ", and " + r.unknownLine() + "."
		} else {
			w.Reason = head + " (" + refused.command() + " not allowed there): " + r.refusedFor(refused.command(), placeOf(root), refused.d.needs()) + "."
		}
		w.Reason += " The copy applies the rules Sifruno carries from this file, so " + there + " will answer here: check it before cutover."
		return w, true
	case len(skipped) == 0:
		return htaccess.FileWarning{}, false
	}
	l := skipped[0]
	more := ""
	if len(skipped) > 1 {
		more = moreLines(len(skipped)-1) + ","
	}
	w = htaccess.FileWarning{File: f.Path, Line: l.g.Line, Directive: clip(l.g.Directive)}
	w.Reason = "the old server's Apache skipped " + clip(l.g.Directive) + " at line " + strconv.Itoa(l.g.Line) + " of this file" + more + " for " + place + ": "
	if l.unknown {
		w.Reason += l.belongs() + ", and " + r.by.line() + " holds there, whose Nonfatal option made Apache skip a line it does not know"
	} else {
		w.Reason += r.refusedFor(l.command(), placeOf(root), l.d.needs()) + ", and its Nonfatal option made Apache skip such a line"
	}
	w.Reason += ", so it did nothing there. The copy applies the rules Sifruno carries from this file to " + there + ": check it before cutover."
	return w, true
}

// unknownLine says, for a note on a line Apache did not know, which lines
// held for the folder, and that none set Nonfatal=Unknown.
func (r htaccessRead) unknownLine() string {
	switch {
	case r.by == nil:
		return "no AllowOverride line holds there to set Nonfatal=Unknown"
	case r.byList != nil:
		return r.lines() + " hold there, without Nonfatal=Unknown"
	}
	return r.lines() + " holds there, without Nonfatal=Unknown"
}
