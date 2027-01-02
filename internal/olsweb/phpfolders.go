package olsweb

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
)

// A move may carry PHP settings the old server gave one folder of a site
// only: a mod_php <Directory> section for a folder below the document root
// or a php_value line in that folder's .htaccess, a .user.ini below the
// document root under PHP-FPM, or an OpenLiteSpeed context whose only
// setting is its phpIniOverride. Each such folder is a PHPFolder, rendered
// as a plain static context for the folder with its own phpIniOverride:
//
//	context /blog/wp-admin/ {
//	  allowBrowse             1
//	  phpIniOverride  {
//	php_value memory_limit 256M
//	  }
//	}
//
// OpenLiteSpeed 1.9.5 with LSPHP 8.3.37 applied such a context's settings
// to every PHP script below the folder, its subfolders and their
// .htaccess files included (HttpVHost::bestMatch adds a context for each
// subfolder that inherits it), over the vhost's phpIniOverride for a name
// both set unless the vhost locked it with php_admin_*, and a context's
// php_admin_* locked the setting below it; nested plain contexts cascade
// the same way, the deeper winning (HttpContext::inherit and
// PHPConfig::merge in src/http, v1.9.5). So a folder's Settings are only
// the lines the old server gave that folder over what its parent folder
// (or the vhost) already had.
//
// Safeguards, which the render and the broker keep:
//
//   - A plain context whose folder does not exist makes the configuration
//     test fail ("path is not accessible", openlitespeed -t exits 2), so
//     the broker renders a folder's context only when the folder exists
//     below the document root as a folder, reached without following a
//     link; otherwise it is left out until the folder is back.
//   - A protected folder's regex context (access.go) wins over a plain
//     context for the same paths and inherits only the vhost, so a PHP
//     folder that is a protected folder, or holds one, has its settings
//     written into that regex context too; a PHP folder strictly inside a
//     protected folder cannot vary inside one regex context and is not
//     rendered.
//   - LSPHP_ENABLE_USER_INI stays off: a .user.ini the site writes later
//     would apply outside the broker's checks, and LSPHP keeps a removed
//     line in a process that cached it.
//   - Names, values, locks and memory_limit follow the vhost's rules
//     (phpini.go); at most MaxPHPFolders folders and MaxPHPFolderSettings
//     settings in all.

// PHPFolder is the PHP settings a move carried for one folder below the
// document root: Path as a protected folder's ("/blog/wp-admin/",
// ValidFolderPath), Settings sorted by name, each once, by the vhost's
// rules (CheckPHPSettings).
type PHPFolder struct {
	Path     string       `json:"path"`
	Settings []PHPSetting `json:"settings"`
}

const (
	// MaxPHPFolders bounds a site's PHP folders.
	MaxPHPFolders = 16
	// MaxPHPFolderSettings bounds the settings of all of a site's PHP
	// folders together.
	MaxPHPFolderSettings = 128
)

// CheckPHPFolders validates a site's PHP folders exactly as Validate does
// for a site whose memory limit is memoryMiB (0: the default), so a caller
// can refuse them before it stores them. A FieldError names the field as
// site.php_folders[i]...
func CheckPHPFolders(folders []PHPFolder, memoryMiB int) error {
	if memoryMiB == 0 {
		memoryMiB = DefaultMemoryMiB
	}
	return checkPHPFolders("site", folders, memoryMiB)
}

// checkPHPFolders validates a site's PHP folders: sorted by path, each
// once, each a valid folder path with at least one setting, the settings
// of each by the vhost's rules, and the bounds. It does not look at the
// site's protected folders: the panel may protect a folder after a move,
// and the render decides what such a folder does.
func checkPHPFolders(field string, folders []PHPFolder, memoryMiB int) error {
	if len(folders) > MaxPHPFolders {
		return fieldErr(field+".php_folders", "at most %d folders with PHP settings", MaxPHPFolders)
	}
	total := 0
	for i, f := range folders {
		fi := fmt.Sprintf("%s.php_folders[%d]", field, i)
		if !ValidFolderPath(f.Path) {
			return fieldErr(fi+".path", "must be a folder below the site root, such as /blog/wp-admin/")
		}
		if i > 0 && folders[i-1].Path >= f.Path {
			return fieldErr(fi+".path", "folders must be sorted by path, each once")
		}
		if len(f.Settings) == 0 {
			return fieldErr(fi+".settings", "a folder needs at least one PHP setting")
		}
		total += len(f.Settings)
		if total > MaxPHPFolderSettings {
			return fieldErr(field+".php_folders", "at most %d PHP settings in all folders together", MaxPHPFolderSettings)
		}
		if err := checkPHPSettings(fi, f.Settings, memoryMiB); err != nil {
			return err
		}
	}
	return nil
}

// coveringFolder returns the protected folder whose regex context takes
// path: one that covers the folder itself (Folder.whole) at or above path.
// Folder paths are prefix-free in the sense that matters here: each ends
// with '/', so a prefix is an ancestor or the folder itself. CheckFolders
// keeps whole folders from nesting, so there is at most one.
func coveringFolder(folders []Folder, path string) (Folder, bool) {
	for _, f := range folders {
		if f.whole() && strings.HasPrefix(path, f.Path) {
			return f, true
		}
	}
	return Folder{}, false
}

// ruledBy returns the folder whose regex context takes path, a converted
// (coveringFolder) or a protected one (protect.go), or "". Where one of them
// lies in the other, the inner one's context comes first (leadingGroups).
// closed says that the context lets nobody in.
func ruledBy(s Site, path string) (at string, closed bool) {
	f, converted := coveringFolder(s.Folders, path)
	if converted {
		at, closed = f.Path, f.Hosts == HostsNone
	}
	// A whole website's context is a plain one, which a folder's lies in.
	if i, ok := protectedAt(s.Protected, path); ok && s.Protected[i].Path != WholeSite && len(s.Protected[i].Path) > len(at) {
		at = s.Protected[i].Path // in a closed folder it stays closed
	}
	return at, closed
}

// ShadowedPHPFolders lists the paths of an active site's PHP folders whose
// settings the render does not write anywhere: a folder strictly inside a
// protected folder (converted or the panel's), whose single regex context
// cannot vary below itself,
// and a folder that is a protected folder closed to every client, where no
// PHP runs. The broker tells the person about them.
func ShadowedPHPFolders(s Site) []string {
	var out []string
	if s.Suspended {
		return out
	}
	for _, p := range s.PHPFolders {
		if at, closed := ruledBy(s, p.Path); at != "" && (at != p.Path || closed) {
			out = append(out, p.Path)
		}
	}
	return out
}

// mergedPHPSettings is what the PHP folders at and above path give a
// script there: their settings from the shallowest folder down, the deeper
// folder's line winning for a name unless a shallower folder locked it
// with php_admin_*, as nested plain contexts cascade. Sorted by name. A
// protected folder's regex context inherits only the vhost, so it gets
// this whole set.
func mergedPHPSettings(folders []PHPFolder, path string) []PHPSetting {
	byName := map[string]PHPSetting{}
	for _, p := range folders {
		if !strings.HasPrefix(path, p.Path) {
			continue
		}
		for _, s := range p.Settings {
			if old, ok := byName[s.Name]; ok && old.Admin && !s.Admin {
				continue
			}
			byName[s.Name] = s
		}
	}
	out := make([]PHPSetting, 0, len(byName))
	for _, s := range byName {
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b PHPSetting) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// renderPHPFolders writes an active site's PHP folders that no protected
// folder covers, one plain static context each, sorted by path. No
// location: the default, $DOC_ROOT plus the path, is the folder. No
// rewrite block: the folder's .htaccess and the vhost's rules work as
// without the context. The folders a protected folder covers get their
// settings in its regex context (renderFolders) or are shadowed
// (ShadowedPHPFolders).
func renderPHPFolders(b *bytes.Buffer, v site) {
	for _, p := range v.PHPFolders {
		if at, _ := ruledBy(v.Site, p.Path); at != "" {
			continue
		}
		b.WriteString("\ncontext " + p.Path + " {\n")
		kv(b, "allowBrowse", "1")
		writeContextPHPIni(b, p.Settings)
		b.WriteString("}\n")
	}
}

// writeContextPHPIni writes a context's phpIniOverride block, with the
// lines at the start of the line as in the vhost's (the form OpenLiteSpeed
// 1.9.5 was run with).
func writeContextPHPIni(b *bytes.Buffer, settings []PHPSetting) {
	if len(settings) == 0 {
		return
	}
	b.WriteString("  phpIniOverride  {\n")
	writePHPIniLines(b, settings)
	b.WriteString("  }\n")
}
