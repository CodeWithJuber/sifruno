package htaccess

import (
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// php_value and php_flag reach PHP only through Apache's PHP module
// (mod_php, CloudLinux's mod_lsapi) or LiteSpeed Enterprise. OpenLiteSpeed
// 1.9.4 takes PHP settings only from a virtual host's or context's
// phpIniOverride (doc.go), and Sifruno's LSPHP reads no .user.ini
// (docs/migration-design.md, "PHP settings", has the evidence from a
// running server). So the converter carries a root .htaccess's settings
// into the site's phpIniOverride, which the root broker writes (olsweb
// phpini.go), for a short list of settings with values of a checked shape:
//
//	shape     settings
//	size      memory_limit (or -1), upload_max_filesize, post_max_size
//	number    max_execution_time, max_input_time (or -1), max_input_vars,
//	          max_input_nesting_level, max_file_uploads,
//	          session.gc_maxlifetime, session.cookie_lifetime,
//	          default_socket_timeout, pcre.backtrack_limit,
//	          pcre.recursion_limit, error_reporting (or -1)
//	on/off    display_errors, display_startup_errors, log_errors,
//	          html_errors, short_open_tag, session.cookie_httponly,
//	          session.cookie_secure, session.use_strict_mode,
//	          session.use_only_cookies
//	on/off    output_buffering, zlib.output_compression
//	or number
//	time zone date.timezone (Area/Location)
//
// Every one is a setting PHP lets .htaccess change (PHP_INI_PERDIR or
// PHP_INI_ALL in php.net's list of ini settings), and none names a file,
// a folder or a program. Apache reads php_value and php_flag as two
// words (TAKE2), so a line with another count refuses. mod_php reads a
// php_flag value as on when it is "On" or "1" and off for anything else
// (sapi/apache2handler/apache_config.c, php_apache_flag_handler_ex), so
// only On, Off, 1 and 0 carry.
//
// A setting carries from the root .htaccess, at its top level or inside
// <IfModule> sections Apache reads (movable, as for redirects): in a
// <Files> section it applied to part of the site only, and the vhost's
// phpIniOverride applies to all of it. The later line for a setting wins,
// as in Apache. A folder's .htaccess line in the same places applied to
// that folder and the folders below it, where the old server's PHP read
// it: it is the folder's (FolderPHPLine, folderphp.go), the file is Native
// for it, and a move decides from the old server's PHP whether it carries
// into the folder's own settings or is a note in its plan.
//
// Everything else refuses, naming the line: settings that name a file,
// folder or program (auto_prepend_file, auto_append_file, include_path,
// open_basedir, sendmail_path, session.save_path, error_log ...), the
// settings only a server's administrator may set (disable_functions and
// every php_admin_value or php_admin_flag line), and any setting or value
// not in the list. Two lines do nothing here either way and so do not
// refuse:
//
//   - session.save_path set to cPanel's own session folder for a PHP
//     package (/var/cpanel/php/sessions/ea-php81), which cPanel's MultiPHP
//     INI Editor writes into the root .htaccess; this server's PHP keeps
//     sessions in its own folder (handled);
//   - an Off value for a setting PHP 5.4 or 7.0 removed (register_globals,
//     magic_quotes_gpc, safe_mode, asp_tags ...): it names no setting on
//     the PHP 7.4 to 8.4 this server runs, so PHP ignores the line here, as
//     on an old server with PHP that new (ignored).
//
// A line that refuses says why in words its reader can act on (phpRefusal):
// what the setting did, what changes on this server, and what to check on
// the copy before cutover. The reason is read after "The PHP setting X is
// not carried: " (sitemodel, sitesource, hostaccounts) and after a refused
// line's file, line and directive (hostaccounts tierRefusals, which keeps
// printable ASCII and the last 512 bytes), so it is ASCII, ends without a
// full stop and stays well under that.

// PHPSetting is one PHP setting the vhost carries: a php_value or php_flag
// line of the root .htaccess, or a line of a .user.ini, PHP_VALUE or an
// Apache virtual host for mod_php (phpini.go), a PHP-FPM pool (fpmpool.go)
// or an OpenLiteSpeed virtual host (olsphp.go). File and Line name where it
// came from. Name is lower case. A flag's Value is "on" or "off".
//
// Admin says the old server locked the setting: the line that won for its
// name in the site's PHP-FPM pool, OpenLiteSpeed virtual host or Apache
// virtual host (for mod_php) was a php_admin_value or php_admin_flag line,
// or nginx handed it to PHP-FPM in fastcgi_param PHP_ADMIN_VALUE
// (PHPAdminValueSettings), which PHP applied as the administrator's
// (ZEND_INI_SYSTEM), so the site's .user.ini or .htaccess and its own
// ini_set could not change it there. The copy writes such a setting as
// php_admin_value or php_admin_flag (olsweb phpini.go), which locks it the
// same way here. A .htaccess, .user.ini or PHP_VALUE line never sets it:
// the converter refuses a .htaccess's php_admin lines, and PHP applies the
// other two below the administrator's level (PHP_INI_PERDIR for a
// .user.ini, ZEND_INI_USER for PHP_VALUE). A setting without it, as in
// JSON written before it, is not locked.
type PHPSetting struct {
	File  string `json:"file,omitempty"`
	Line  int    `json:"line"`
	Name  string `json:"name"`
	Value string `json:"value"`
	Flag  bool   `json:"flag,omitempty"`
	Admin bool   `json:"admin,omitempty"`
}

// MaxSitePHPSettings bounds the settings one site carries; more refuse.
const MaxSitePHPSettings = 32

// FolderPHP is the PHP settings the old server gave one folder below the
// document root only, over what the folder above it (or the site) already
// had: Path as a protected folder's ("/blog/wp-admin/"), Settings each
// once, by name, with the file and line each came from. The copy writes
// them into an OpenLiteSpeed context for the folder (olsweb phpfolders.go).
type FolderPHP struct {
	Path     string       `json:"path"`
	Settings []PHPSetting `json:"settings"`
}

// MaxSitePHPFolders bounds the folders one site carries PHP settings for,
// and MaxSiteFolderPHPSettings their settings together; the plan names
// what is over them and does not carry it (olsweb's MaxPHPFolders and
// MaxPHPFolderSettings).
const (
	MaxSitePHPFolders        = 16
	MaxSiteFolderPHPSettings = 128
)

type phpShape int

const (
	phpSize phpShape = iota
	phpNumber
	phpOnOff
	phpOnOffOrNumber
	phpTimeZone
)

// phpSettings are the settings a root .htaccess carries, each with its
// value's shape and whether -1 (no limit) is a value it takes.
var phpSettings = map[string]struct {
	shape    phpShape
	minusOne bool
}{
	"memory_limit":             {phpSize, true},
	"upload_max_filesize":      {phpSize, false},
	"post_max_size":            {phpSize, false},
	"max_execution_time":       {phpNumber, false},
	"max_input_time":           {phpNumber, true},
	"max_input_vars":           {phpNumber, false},
	"max_input_nesting_level":  {phpNumber, false},
	"max_file_uploads":         {phpNumber, false},
	"session.gc_maxlifetime":   {phpNumber, false},
	"session.cookie_lifetime":  {phpNumber, false},
	"default_socket_timeout":   {phpNumber, true},
	"pcre.backtrack_limit":     {phpNumber, false},
	"pcre.recursion_limit":     {phpNumber, false},
	"error_reporting":          {phpNumber, true},
	"display_errors":           {phpOnOff, false},
	"display_startup_errors":   {phpOnOff, false},
	"log_errors":               {phpOnOff, false},
	"html_errors":              {phpOnOff, false},
	"short_open_tag":           {phpOnOff, false},
	"session.cookie_httponly":  {phpOnOff, false},
	"session.cookie_secure":    {phpOnOff, false},
	"session.use_strict_mode":  {phpOnOff, false},
	"session.use_only_cookies": {phpOnOff, false},
	"output_buffering":         {phpOnOffOrNumber, false},
	"zlib.output_compression":  {phpOnOffOrNumber, false},
	"date.timezone":            {phpTimeZone, false},
}

// removedPHPSettings are the removed settings (removedPHP) the PHP this
// server runs, 7.4 to 8.4 (olsweb PHPVersions), has none of: those PHP 5.4
// and 7.0 removed. An Off line for one does nothing here, so it is neither
// carried nor refused. always_populate_raw_post_data is not one: its Off
// was 0, which on PHP 5.6 still filled $HTTP_RAW_POST_DATA for some
// requests.
var removedPHPSettings = map[string]bool{
	"register_globals": true, "register_long_arrays": true, "magic_quotes_gpc": true,
	"magic_quotes_runtime": true, "magic_quotes_sybase": true, "safe_mode": true,
	"allow_call_time_pass_reference": true, "asp_tags": true,
}

// removedPHP are settings PHP removed that old sites still set, each with
// the version that removed it and what it did. The versions are php-src's
// UPGRADING notes of 5.4.0, 7.0.0 and 8.0.0. PHP 8.3's main/main.c still
// names each but always_populate_raw_post_data and mbstring.func_overload,
// and stops at startup when a php.ini sets one to a value that is not 0
// ("Directive '%s' is no longer available in PHP"); PHP 8.3.6's ini_get
// finds none of them. The PHP 7.4 this server runs still has the two PHP
// 8.0 removed.
var removedPHP = map[string]struct{ in, did string }{
	"register_globals":               {"5.4", "made each request's variables, from its address, forms and cookies, global variables"},
	"register_long_arrays":           {"5.4", "made the long request arrays such as $HTTP_POST_VARS"},
	"magic_quotes_gpc":               {"5.4", "added a backslash before each quote in a request's address, form and cookie data"},
	"magic_quotes_runtime":           {"5.4", "added a backslash before each quote in data read from files and databases"},
	"magic_quotes_sybase":            {"5.4", "made magic quotes double a single quote instead of adding a backslash"},
	"safe_mode":                      {"5.4", "kept each script to files with its own owner"},
	"allow_call_time_pass_reference": {"5.4", "let code pass an argument by reference where it calls a function (&$x)"},
	"asp_tags":                       {"7.0", "let PHP run code written between <% and %>, which PHP without it shows as text"},
	"always_populate_raw_post_data":  {"7.0", "put each request's raw body in $HTTP_RAW_POST_DATA (php://input replaces it)"},
	"mbstring.func_overload":         {"8.0", "made PHP's string functions, such as strlen and substr, work as their multibyte mb_ functions (older Bitrix sites need it)"},
	"track_errors":                   {"8.0", "kept the last error message in $php_errormsg (error_get_last() replaces it)"},
}

var (
	// phpSizeValue is a number of bytes, or of K, M or G (PHP's own
	// shorthand); phpNumberValue a whole number.
	phpSizeValue   = regexp.MustCompile(`^(?:[0-9]{1,12}|[0-9]{1,6}[KkMmGg])$`)
	phpNumberValue = regexp.MustCompile(`^[0-9]{1,10}$`)
	// phpTimeZoneValue is an IANA time zone name: UTC, or Area/Location
	// with an optional third part.
	phpTimeZoneValue = regexp.MustCompile(`^(?:UTC|[A-Z][A-Za-z_]{1,30}(?:/[A-Z][A-Za-z0-9_+-]{0,30}){1,2})$`)
	// cpanelSessions is the folder cPanel's MultiPHP INI Editor names for
	// a PHP package's sessions.
	cpanelSessions = regexp.MustCompile(`^/var/cpanel/php/sessions/(?:ea|alt)-php[0-9]{2}/?$`)
	// phpExtensionFile is the file name of an extension a reason may
	// repeat, such as redis.so or ioncube_loader_lin_8.1.so.
	phpExtensionFile = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)
)

// CarriedPHPSetting reports whether this server carries a setting with
// this value into a site's phpIniOverride: the check the converter makes,
// for the broker to make again on what it records. A lock (Admin) carries
// for the same names and values as any other setting.
func CarriedPHPSetting(s PHPSetting) bool {
	rule, ok := phpSettings[s.Name]
	if !ok {
		return false
	}
	value, flag, ok := phpValue(rule.shape, rule.minusOne, s.Value, s.Flag)
	return ok && value == s.Value && flag == s.Flag
}

// phpValue checks a value against its shape and returns it as the vhost
// writes it: flags as on or off. fromFlag is a php_flag line.
func phpValue(shape phpShape, minusOne bool, v string, fromFlag bool) (string, bool, bool) {
	onOff := func() (string, bool, bool) {
		switch strings.ToLower(v) {
		case "on", "1":
			return "on", true, true
		case "off", "0":
			return "off", true, true
		}
		return "", false, false
	}
	if fromFlag || shape == phpOnOff {
		if shape != phpOnOff && shape != phpOnOffOrNumber {
			return "", false, false
		}
		return onOff()
	}
	if minusOne && v == "-1" {
		return v, false, true
	}
	switch shape {
	case phpSize:
		return v, false, phpSizeValue.MatchString(v)
	case phpNumber:
		return v, false, phpNumberValue.MatchString(v)
	case phpOnOffOrNumber:
		if value, flag, ok := onOff(); ok {
			return value, flag, ok
		}
		return v, false, phpNumberValue.MatchString(v)
	case phpTimeZone:
		return v, false, phpTimeZoneValue.MatchString(v)
	}
	return "", false, false
}

// convertPHP reads a php_value, php_flag, php_admin_value or
// php_admin_flag line OpenLiteSpeed ignores ("engine off" is access
// control and never gets here). It returns the setting the vhost carries
// with the line itself (Path "/", its <IfModule> sections kept), so that
// a move from another server can judge it as the old server's Apache read
// it (SiteConversion.RootLines); the line a folder's .htaccess gives its
// folder; a handling class for the two lines that do nothing either way;
// or no handling and why not.
func (c *classifier) convertPHP(name string, args []string, sc scope) (Handling, string, *PHPSetting, *FolderPHPLine) {
	if name == "php_admin_value" || name == "php_admin_flag" {
		return "", "a PHP setting only the old server's administrator could set (" + name + "): this server does not take one from a website", nil, nil
	}
	if len(args) != 2 {
		return "", "a " + name + " line without a setting name and one value, which Apache refuses", nil, nil
	}
	setting, value := strings.ToLower(args[0]), args[1]
	if removedPHPSettings[setting] && isOff(value) {
		return HandlingIgnored, "a PHP setting PHP " + removedPHP[setting].in + " removed: the PHP this server runs has no such setting, so the line does nothing", nil, nil
	}
	if !movable(sc) {
		why := "a PHP setting inside a <Files>, <If>, or negated or LiteSpeed <IfModule> section: on the old server it applied there only, or only when its condition held, and this server sets PHP options for a whole site or folder"
		if setting == "short_open_tag" && !isOff(value) {
			why += ". " + shortTagRisk
		}
		return "", why, nil, nil
	}
	if !c.root {
		l := &FolderPHPLine{Path: c.urlPath, File: c.file, Directive: name, Name: args[0], Value: value, Modules: slices.Clone(sc.modules)}
		return HandlingConverted, "PHP setting for this folder: OpenLiteSpeed does not read it from .htaccess. A move from a server whose PHP applied it to the folder (Apache's mod_php) writes it into the folder's own PHP settings in the site's web server configuration, and its plan names it otherwise", nil, l
	}
	if setting == "session.save_path" && name == "php_value" && cpanelSessions.MatchString(value) {
		return HandlingSifruno, "cPanel's own session folder for its PHP package: this server's PHP keeps the site's sessions in its own session folder", nil, nil
	}
	carried, ok, why := CarryPHP(setting, value, name == "php_flag")
	if !ok {
		return "", why, nil, nil
	}
	l := &FolderPHPLine{Path: c.urlPath, File: c.file, Directive: name, Name: args[0], Value: value, Modules: slices.Clone(sc.modules)}
	return HandlingConverted, "PHP setting: OpenLiteSpeed does not read it from .htaccess, so this server writes it into the site's web server configuration, where the site's PHP reads it. A move from another server leaves it out where the old server's PHP did not apply it, and its plan says why", &carried, l
}

// CarryPHP checks one setting against what this server carries into a
// site's phpIniOverride: name (any case, as Apache passes it on), and value
// as a php_value line gives it, or a php_flag line when flag. It returns
// the setting as the vhost writes it; or, when it does not carry, why not.
// A setting that does nothing on either server (Off for one PHP 5.4
// removed, cPanel's own session folder) carries nothing, with no reason.
func CarryPHP(name, value string, flag bool) (PHPSetting, bool, string) {
	name = strings.ToLower(name)
	if removedPHPSettings[name] && isOff(value) || name == "session.save_path" && !flag && cpanelSessions.MatchString(value) {
		return PHPSetting{}, false, ""
	}
	rule, ok := phpSettings[name]
	if !ok {
		return PHPSetting{}, false, phpRefusal(name, value)
	}
	v, isFlag, ok := phpValue(rule.shape, rule.minusOne, value, flag)
	if !ok {
		return PHPSetting{}, false, phpValueRefusal(name, rule.shape, rule.minusOne)
	}
	return PHPSetting{Name: name, Value: v, Flag: isFlag}, true, ""
}

// shortTagRisk is what leaving a short_open_tag line behind risks. This
// server's LSPHP has short_open_tag Off when nothing sets it (a running
// server's site, docs/proofs/real-server-2026-11-25/migrate-php-settings.txt
// part B; php.ini-production and php.ini-development have Off), and with it
// Off PHP prints a file's code that opens with <? as text.
const shortTagRisk = "This server's PHP has short_open_tag Off by default, so a PHP file that opens with <? rather than <?php may show its code as text: change those tags to <?php before cutover"

// phpValueRefusal says why a value of a listed setting does not move: the
// shape it must have, and for short_open_tag what is at stake.
func phpValueRefusal(name string, shape phpShape, minusOne bool) string {
	why := "a value for " + name + " this server does not carry: " + phpShapeText(shape, minusOne)
	if name == "short_open_tag" {
		why += ". " + shortTagRisk
	}
	return why
}

// phpRefusal says why a setting outside the list does not move: what it
// did, what changes here and what to do, for the settings old sites set
// most (WordPress's and its hosts' guides, cPanel's MultiPHP INI Editor,
// Bitrix's requirements); and in general words for any other.
func phpRefusal(setting, value string) string {
	switch setting {
	case "auto_prepend_file", "auto_append_file":
		when := "before"
		if setting == "auto_append_file" {
			when = "after"
		}
		return setting + " names a file PHP runs " + when + " every script, often a security plugin's firewall (such as Wordfence's extended protection). This server does not carry PHP settings that name files, so moving the site would turn that file off"
	case "open_basedir", "disable_functions", "disable_classes", "allow_url_fopen", "allow_url_include":
		return setting + " is a security setting this server keeps for itself; a website does not set it here"
	case "include_path", "sendmail_path", "session.save_path", "error_log", "upload_tmp_dir", "sys_temp_dir":
		return setting + " names a file, folder or program of the old server, and this server does not carry PHP settings that name them"
	case "extension":
		// PHP-FPM loads it from a pool's line (php-src sapi/fpm/fpm/fpm_php.c);
		// a .htaccess, .user.ini or LSPHP line loads nothing.
		return "extension names a PHP extension for PHP to load" + phpExtensionName(value) + ". This server does not load extensions a website names: the website gets the extensions installed with its PHP version here. Check on the copy before cutover that the parts of the website that use it work"
	case "zend_extension":
		// main/php_ini.c loads one from a php.ini as PHP starts, and
		// PHP-FPM's pool lines, a .user.ini and every other line set none.
		return "zend_extension names a Zend extension for PHP to load" + phpExtensionName(value) + ", such as ionCube Loader, which runs encoded PHP files, or Xdebug. PHP loads one only from its php.ini files as it starts, and this server's PHP has the extensions installed with each version. Check on the copy before cutover that the website works: without ionCube Loader, its encoded files stop with an error"
	case "default_charset", "mbstring.internal_encoding":
		// With mbstring.internal_encoding empty, as here, PHP 5.6 and later
		// read text in default_charset, which is UTF-8 here.
		why := "default_charset names the character set PHP gives in each page's Content-Type header"
		if setting == "mbstring.internal_encoding" {
			why = "mbstring.internal_encoding names the character set PHP's mb_ functions read text in"
		}
		why += ". This server does not carry it, and its PHP uses UTF-8"
		if strings.EqualFold(value, "UTF-8") || strings.EqualFold(value, "utf8") {
			return why + ", as this line does, so nothing changes"
		}
		return why + ", so pages written in another character set may show some letters wrongly: check the website's pages on the copy before cutover"
	case "file_uploads":
		return "file_uploads is a setting this server keeps for itself, and its PHP takes uploaded files for every website"
	}
	if r, ok := removedPHP[setting]; ok {
		why := setting + " " + r.did + ". PHP " + r.in + " removed it, so the line does nothing on PHP " + r.in + " or later"
		if r.in == "8.0" {
			why += ", and this server does not carry it for PHP 7.4 either"
		} else {
			why += ", which is all this server runs"
		}
		return why + ". If the old server's PHP was older than " + r.in + " and the website relies on it, update the website's code before cutover and check it on the copy"
	}
	if strings.ContainsAny(value, "/\\") {
		return "a PHP setting whose value names a file or folder of the old server, which this server does not carry"
	}
	switch {
	case strings.HasPrefix(setting, "opcache."):
		return setting + " tunes PHP's cache of compiled scripts (OPcache), a performance setting this server keeps for itself: the website runs with this server's values, and nothing needs doing"
	case setting == "realpath_cache_size" || setting == "realpath_cache_ttl":
		return setting + " tunes PHP's cache of file paths, a performance setting this server keeps for itself: the website runs with this server's values, and nothing needs doing"
	case strings.HasPrefix(setting, "suhosin."):
		return setting + " belongs to Suhosin, a security extension for PHP 5 that this server does not install, so the line does nothing here. If it raised a limit for large forms (such as WordPress menus), max_input_vars, which does carry, sets PHP's own limit"
	}
	return "a PHP setting this server does not carry, as it carries only memory and upload sizes, time and input limits, error display and reporting, output buffering and compression, short PHP tags, session lifetimes and cookies, and the time zone. Here the website runs with this server's PHP defaults for it instead: check on the copy before cutover that the website works"
}

// phpExtensionName is " (file)" for the file name an extension or
// zend_extension line names, such as redis.so from
// /usr/lib64/php/modules/redis.so, or "" when it is not one a reason may
// repeat.
func phpExtensionName(value string) string {
	name := path.Base(strings.ReplaceAll(value, `\`, "/"))
	if !phpExtensionFile.MatchString(name) {
		return ""
	}
	return " (" + name + ")"
}

func phpShapeText(shape phpShape, minusOne bool) string {
	var s string
	switch shape {
	case phpSize:
		s = "it must be a size such as 256M"
	case phpNumber:
		s = "it must be a whole number"
	case phpOnOff:
		s = "it must be On, Off, 1 or 0"
	case phpOnOffOrNumber:
		s = "it must be On, Off or a whole number"
	case phpTimeZone:
		s = "it must be a time zone name such as Europe/Berlin"
	}
	if minusOne {
		s += ", or -1"
	}
	return s
}

// sitePHPSettings collects a site's carried PHP settings from its root
// .htaccess, the later line for a setting winning, in the order the
// settings first appear.
func sitePHPSettings(files []FileResult) ([]PHPSetting, *FileRefusal) {
	var out []PHPSetting
	for _, f := range files {
		for _, g := range f.Findings {
			if g.PHPSetting == nil {
				continue
			}
			s := *g.PHPSetting
			s.File, s.Line = f.Path, g.Line
			replaced := false
			for i := range out {
				if out[i].Name == s.Name {
					out[i], replaced = s, true
				}
			}
			if replaced {
				continue
			}
			if len(out) == MaxSitePHPSettings {
				return nil, &FileRefusal{File: f.Path, Line: g.Line, Directive: g.Label, Cause: CauseNotConverted, Reason: "more PHP settings than this server carries for one site (" + strconv.Itoa(MaxSitePHPSettings) + ")"}
			}
			out = append(out, s)
		}
	}
	return out, nil
}

// RootPHPSettings are the PHP settings a move from another server carries
// from the root .htaccess lines its old server applied (SiteConversion.
// RootLines, as sitesource's HtaccessRootPHP keeps them): each setting
// once, its later line winning, in the order the settings first appear, as
// sitePHPSettings collects them from every carried line. So where Apache
// skipped a later line (an <IfModule> for another PHP version's module),
// the earlier line it applied is the one that carries.
func RootPHPSettings(lines []FolderPHPLine) []PHPSetting {
	var out []PHPSetting
	for _, l := range lines {
		s, ok, _ := CarryPHP(l.Name, l.Value, l.Directive == "php_flag")
		if !ok {
			continue
		}
		s.File, s.Line = l.File, l.Line
		if i := slices.IndexFunc(out, func(p PHPSetting) bool { return p.Name == s.Name }); i >= 0 {
			out[i] = s
			continue
		}
		out = append(out, s)
	}
	return out
}

// The document root's .user.ini. CGI and FastCGI PHP (PHP-FPM, as on
// cPanel) reads it per directory, and Wordfence's extended protection and
// other firewalls load through its auto_prepend_file there. This server's
// LSPHP reads no .user.ini (LSPHP_ENABLE_USER_INI is not in its
// environment; docs/migration-design.md), and the converter does not
// carry a file setting, so the copy runs without that file: a warning a
// person accepts before cutover. The scan reads the document root's file
// only (scan.go), which applies to every script of the site.

// userINIEmpty are the INI words PHP's parser reads as an empty value.
var userINIEmpty = map[string]bool{"": true, "none": true, "null": true, "off": true, "false": true, "no": true}

// UserINIWarnings reads a document root's .user.ini, named file, and
// warns about each auto_prepend_file or auto_append_file line with a
// value: the file PHP ran before or after every script on the old server.
func UserINIWarnings(file string, data []byte) []FileWarning {
	var out []FileWarning
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || line[0] == ';' || line[0] == '[' {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		if key != "auto_prepend_file" && key != "auto_append_file" {
			continue
		}
		value = strings.TrimSpace(value)
		quoted := len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0]
		if quoted {
			value = value[1 : len(value)-1]
		} else {
			value, _, _ = strings.Cut(value, ";")
			value = strings.TrimSpace(value)
		}
		if value == "" || (!quoted && userINIEmpty[strings.ToLower(value)]) {
			continue
		}
		when := "before"
		if key == "auto_append_file" {
			when = "after"
		}
		out = append(out, FileWarning{File: file, Line: i + 1, Directive: key, Reason: "the old server's PHP ran a file " + when + " every script (" + key + "), often a security plugin's firewall such as Wordfence's extended protection. This server's PHP does not read .user.ini files, so after the move that file does not run and the firewall's extended protection is off, while the plugin itself still runs. Check the plugin's firewall settings on the copy before cutover."})
	}
	return out
}

// userINIUnread is the warning for a document root .user.ini the scan
// could not read.
func userINIUnread(file, why string) FileWarning {
	return FileWarning{File: file, Reason: "the document root's .user.ini was not read (" + why + "), so whether it makes PHP run a file before every script (such as a firewall) is not known. This server's PHP does not read .user.ini files. Check it on the old server before cutover."}
}
