package hostaccounts

import "sifruno/internal/olsweb"

// sitePHPFolders is a site's recorded PHP folders (the settings a move
// carried for single folders, folders.go) as its vhost writes them: each
// folder's settings by sitePHP's rule, so a folder's memory_limit is no
// larger than the account's memory, -1 becomes that memory, and a lock
// stays a lock at the lower value. Paths and order are as recorded. Which
// of them the config holds is decided later: the broker leaves out a
// folder that is not there when it writes the config
// (phpfolders_web_linux.go). Nil when the record has none, so a site
// without PHP folders is the same olsweb.Site as before.
func sitePHPFolders(folders []olsweb.PHPFolder, memoryMiB int) []olsweb.PHPFolder {
	if len(folders) == 0 {
		return nil
	}
	out := make([]olsweb.PHPFolder, len(folders))
	for i, f := range folders {
		out[i] = olsweb.PHPFolder{Path: f.Path, Settings: sitePHP(f.Settings, memoryMiB)}
	}
	return out
}
