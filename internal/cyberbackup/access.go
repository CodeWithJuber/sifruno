package cyberbackup

import "strings"

// restricts says whether a vhost.conf or apache.conf of CyberPanel limits
// who may see the website: password protection (a realm, AuthType) or an
// access rule. CyberPanel's own settings only deny its sensitive files,
// inside FilesMatch and DirectoryMatch, and grant everything else
// (doc.go, [vhost]), so those do not count.
func restricts(conf []byte) bool {
	matches := 0
	for _, line := range strings.Split(string(conf), "\n") {
		f := strings.Fields(strings.ToLower(line))
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		switch word := strings.TrimRight(f[0], "{>"); word {
		case "<filesmatch", "<directorymatch":
			matches++
		case "</filesmatch", "</directorymatch":
			matches--
		case "realm", "accesscontrol", "accessdenydir", "authtype", "authuserfile", "allow", "deny", "order":
			return true
		case "allowbrowse":
			if len(f) > 1 && f[1] == "0" {
				return true
			}
		case "require":
			rest := strings.Join(f[1:], " ")
			if rest != "all granted" && (rest != "all denied" || matches <= 0) {
				return true
			}
		}
	}
	return false
}
