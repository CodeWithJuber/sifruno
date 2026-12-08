package htaccess

import "strings"

// PHP settings a PHP-FPM pool sets for the websites it serves: its
// php_value, php_flag, php_admin_value and php_admin_flag lines. PHP-FPM
// applies them as php-src sapi/fpm/fpm (PHP-8.3) reads them:
//
//   - fpm_conf_set_array puts each line ahead of the lines read before it,
//     and fpm_php_apply_defines applies the php_value and php_flag lines in
//     that order and then the php_admin ones. So for one setting the first
//     line of its kind wins, and a php_admin line wins over a php_value or
//     php_flag line wherever it stands. The list is the pool's across every
//     file PHP-FPM reads (fpm_conf_ini_parser_section brings a pool named
//     again back), so "first" is the first PHP-FPM reads, in the order its
//     include lines lead it through the files.
//   - a php_admin line also makes the setting the administrator's
//     (ZEND_INI_SYSTEM): a .user.ini or ini_set no longer changes it
//     (Zend/zend_ini.c zend_alter_ini_entry_ex refuses a mode the entry's
//     modifiable lacks). nginx's PHP_VALUE still changes its value:
//     fpm_main.c applies it with ZEND_INI_USER through the same
//     fpm_php_zend_ini_alter_master (fpm_php.c), which checks no lock. It
//     does not undo the lock, as that function sets modifiable only for
//     ZEND_INI_SYSTEM ("when mode == ZEND_INI_USER keep unchanged"), so the
//     setting stays the administrator's with PHP_VALUE's value. The setting
//     a php_admin line won carries with Admin set, and the copy locks it
//     too.
//   - the value is read by the same INI scanner as a .user.ini
//     (ZEND_INI_SCANNER_NORMAL), which makes unquoted on, yes and true "1"
//     and off, no, false and none "". A php_flag value must then be one of
//     1, yes, true, on, "", 0, no, none, false or off, or PHP-FPM does not
//     start (fpm_conf_set_boolean). Before PHP 8.2.19 and 8.3.7 it took
//     only "1" and "", so 0 or a quoted "on" kept such a PHP-FPM from
//     starting; a pool that runs has only lines its PHP-FPM took, so this
//     reads the later, wider set.
//   - the name between the brackets is taken as written, spaces included.
//
// PHP-FPM 8.3.6 showed all of this on running pools, except the wider
// php_flag values, which come from php-src at those tags
// (docs/proofs/server-fpm-pool-settings). A setting carries by the root
// .htaccess's rule (phpsettings.go), as a .user.ini line does.

// PoolLine is one php_value, php_flag, php_admin_value or php_admin_flag
// line of a PHP-FPM pool: its line number, the directive, the name
// between the brackets as written, and the text after "=". File is the
// file the line stands in when that is not the pool's own: PHP-FPM reads a
// pool's lines from every file its include lines name (sitesource's
// FPMPoolsCommand). A line with a Reason sets nothing: it is a line the
// move did not follow, such as an include line whose files were not read,
// and FPMPoolSettings names it as not carried, for that reason.
type PoolLine struct {
	Line      int
	Directive string
	Name      string
	Value     string
	File      string
	Reason    string
}

// PoolPHP is what a PHP-FPM pool set for its websites. Locked are the
// settings it set with a php_admin line, which a .user.ini cannot change.
// Own are the settings that told PHP where the old server keeps its error
// log, sessions, caches and temporary files: this server's PHP keeps a
// website's in folders of its own.
type PoolPHP struct {
	PHPINI
	Locked []string
	Own    []string
}

// MaxPoolLocked bounds the names PoolPHP records as locked or own.
const MaxPoolLocked = 64

// ownPHPSettings name a folder or file of the old server PHP keeps its own
// things in, when their value is a path.
var ownPHPSettings = map[string]bool{
	"error_log": true, "session.save_path": true, "soap.wsdl_cache_dir": true,
	"upload_tmp_dir": true, "sys_temp_dir": true, "opcache.file_cache": true,
}

// FPMPoolSettings reads the PHP lines of one pool of file, in the order
// PHP-FPM read them. A line that names its own File stands there; its
// setting carries, or is named as not carried, by that file and line.
func FPMPoolSettings(file string, lines []PoolLine) PoolPHP {
	const how = "the old server's PHP-FPM pool for the website set it"
	var out PoolPHP
	admin := map[string]bool{}
	for _, l := range lines {
		if l.Reason == "" && strings.HasPrefix(l.Directive, "php_admin_") {
			admin[l.Name] = true
		}
	}
	seen := map[string]bool{}
	for _, l := range lines {
		file := file
		if l.File != "" {
			file = l.File
		}
		if l.Reason != "" {
			out.skip(file, l.Line, l.Directive, l.Reason)
			continue
		}
		isAdmin := strings.HasPrefix(l.Directive, "php_admin_")
		kind := "value "
		if isAdmin {
			kind = "admin "
		}
		// A later line of the same kind, or a php_value line under a
		// php_admin one, did nothing on the old server.
		if !isAdmin && admin[l.Name] || seen[kind+l.Name] {
			continue
		}
		seen[kind+l.Name] = true
		name := l.Name
		if isAdmin && len(out.Locked) < MaxPoolLocked {
			out.Locked = append(out.Locked, name)
		}
		if name == "" || strings.Trim(name, " \t") != name {
			out.skip(file, l.Line, strings.Trim(name, " \t"), "PHP-FPM takes the name between the brackets as written, spaces included, so the line named no setting and did nothing on the old server either")
			continue
		}
		rest := l.Value
		flag := strings.HasSuffix(l.Directive, "_flag")
		if flag {
			if value, ok := iniValue(name, rest); ok {
				switch value {
				case "1", "yes", "true", "on":
					rest = "on"
				case "", "0", "no", "none", "false", "off":
					rest = "off"
				default:
					out.skip(file, l.Line, name, "PHP-FPM takes only on or off in a "+l.Directive+" line and does not start with another value, so this line is not one the old server ran with")
					continue
				}
			}
		}
		if ownSetting(name, rest) {
			if len(out.Own) < MaxPoolLocked {
				out.Own = append(out.Own, name)
			}
			continue
		}
		if strings.Contains(rest, "$pool") && name != "auto_prepend_file" && name != "auto_append_file" {
			out.skip(file, l.Line, name, "its value names the pool ($pool), which PHP-FPM replaces with the pool's own name, and no setting this server carries takes that")
			continue
		}
		out.read(file, l.Line, name, rest, how, false, flag)
	}
	// A setting that carries came from the one line read for its name: a
	// php_admin line when the pool has one for that name, as every
	// php_value or php_flag line for it was skipped above.
	for i := range out.Settings {
		out.Settings[i].Admin = admin[out.Settings[i].Name]
	}
	return out
}

// ownSetting reports a setting that names where PHP keeps its own things
// on the old server: a folder or file, or session.save_handler files,
// PHP's own default.
func ownSetting(name, rest string) bool {
	value := strings.Trim(rest, " \t\"'")
	if name == "session.save_handler" {
		v, ok := iniValue(name, rest)
		return ok && v == "files"
	}
	return ownPHPSettings[name] && strings.HasPrefix(value, "/")
}
