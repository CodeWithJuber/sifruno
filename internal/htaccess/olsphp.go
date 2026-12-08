package htaccess

import "strings"

// PHP settings an OpenLiteSpeed virtual host sets for its website: the
// php_value, php_flag, php_admin_value and php_admin_flag lines of its
// phpIniOverride block. OpenLiteSpeed and LSPHP apply them as their source
// does (openlitespeed v1.9.4 src/http/httpcontext.cpp configPhpConfig,
// src/http/phpconfig.cpp PHPConfig::parse and phpconfig.h; php-src PHP-8.3
// sapi/litespeed/lsapi_main.c alter_ini and Zend/zend_ini.c
// zend_alter_ini_entry_ex):
//
//   - every php_value line is read first, then every php_flag, then every
//     php_admin_value and then every php_admin_flag line, each kind in
//     file order. The name is put in lower case, and a line for a name
//     read before takes the place of that line's value and kind (setType
//     rewrites the kind in the key LSPHP gets). So the last line of the
//     last kind wins, where PHP-FPM keeps the first (FPMPoolSettings).
//   - a double quote at the start of the value is dropped, and then one
//     at its end. A flag is "1" for On (any case) or 1, and "0" for
//     anything else.
//   - LSPHP sets the value as it is (zend_alter_ini_entry_chars), with no
//     INI scanner, so no constants, quotes or on and off words are read,
//     as Apache's mod_php sets a .htaccess php_value line. The value
//     carries by the same rule (CarryPHP).
//   - a php_admin line is set when PHP activates, as the administrator's
//     (ZEND_INI_SYSTEM at ZEND_INI_STAGE_ACTIVATE), which makes the setting
//     one a .user.ini or ini_set cannot change.
//   - engine with a value that starts with 0 makes LSPHP answer
//     "Forbidden: PHP engine is disable." to every script.
//
// LSPHP reads a website's .user.ini only when its environment sets
// LSPHP_ENABLE_USER_INI to on (lsapi_main.c PHP_MINIT_FUNCTION(litespeed)).

// OLSPHPSettings reads the phpIniOverride lines of the virtual host file
// file, in the order they stand. off is the line that turned the
// website's PHP off, when one did.
func OLSPHPSettings(file string, lines []PoolLine) (out PoolPHP, off *PoolLine) {
	const how = "the old server's OpenLiteSpeed virtual host set it"
	last := map[string]int{}
	for _, kind := range []string{"php_value", "php_flag", "php_admin_value", "php_admin_flag"} {
		for i, l := range lines {
			if l.Directive == kind {
				last[strings.ToLower(l.Name)] = i
			}
		}
	}
	for i, l := range lines {
		name := strings.ToLower(l.Name)
		if j, ok := last[name]; !ok || j != i {
			continue
		}
		value := olsValue(l.Value)
		flag := strings.HasSuffix(l.Directive, "_flag")
		if flag {
			if strings.EqualFold(value, "on") || value == "1" {
				value = "1"
			} else {
				value = "0"
			}
		}
		if name == "engine" {
			if strings.HasPrefix(value, "0") {
				line := l
				off = &line
			}
			continue
		}
		if strings.HasPrefix(l.Directive, "php_admin_") && len(out.Locked) < MaxPoolLocked {
			out.Locked = append(out.Locked, name)
		}
		switch {
		case ownSetting(name, value):
			if len(out.Own) < MaxPoolLocked {
				out.Own = append(out.Own, name)
			}
			continue
		case name == "auto_prepend_file" || name == "auto_append_file":
			out.read(file, l.Line, name, value, how, false, false)
			continue
		}
		carried, ok, why := CarryPHP(name, value, flag)
		switch {
		case ok:
			carried.File, carried.Line = file, l.Line
			out.Settings = mergeSetting(out.Settings, carried)
		case why != "":
			out.skip(file, l.Line, name, why)
		}
	}
	return out, off
}

// olsValue is a value as PHPConfig::parse leaves it: white space trimmed,
// a double quote at its start dropped and then one at its end, and white
// space trimmed again.
func olsValue(v string) string {
	v = strings.TrimSpace(v)
	if rest, ok := strings.CutPrefix(v, `"`); ok {
		v = strings.TrimSuffix(rest, `"`)
	}
	return strings.TrimSpace(v)
}
