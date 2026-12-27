package cyberbackup

import (
	"slices"

	"sifruno/internal/cpsource"
	"sifruno/internal/sitesource"
)

// maxWPConfig is the largest wp-config.php read, as sitesource reads it.
const maxWPConfig = 256 << 10

// renamed is the one database that takes a new name here: the one the
// website's wp-config.php names, when its name does not start with the
// account's. CyberPanel's one-click installers make such names. password
// is the hash of the password the website signs in with.
type renamed struct{ source, name, sourceUser, user, hash string }

// wordPress decides whether wp-config.php names a database that moves under
// a new name. why is set, for the plan to say, when the website has a
// wp-config.php and it does not. A database listed in the website's own
// meta.xml is that website's; no other is ever taken on the word of
// wp-config.php.
func (rd *reader) wordPress(account string, listed []database) (r *renamed, why string) {
	if rd.wpConfig == nil {
		return nil, ""
	}
	defer clear(rd.wpConfig)
	c, err := sitesource.ParseWPConfig(rd.wpConfig)
	if err != nil {
		return nil, "Its wp-config.php does not name the database in plain text, so no database is renamed for it."
	}
	i := slices.IndexFunc(listed, func(d database) bool { return d.name == c.Name })
	switch {
	case i < 0 || owned(account, c.Name):
		return nil, ""
	case !c.LocalDatabase():
		return nil, "Its wp-config.php uses a database on another server, so that one is not renamed for it."
	case !cpsource.DatabasePattern.MatchString(c.Name) || !cpsource.DatabasePattern.MatchString(c.User):
		return nil, "The database or user its wp-config.php names has characters this server does not take."
	}
	if empty, dumped := rd.dumps[c.Name]; !dumped || empty {
		return nil, ""
	}
	// The panel asks whether the new name is free as a user's name too, and
	// a user's has at most 47 characters.
	name, ok := sitesource.HereName(account, c.Name, 47)
	user, userOK := sitesource.HereName(account, c.User, 47)
	if !ok || !userOK {
		return nil, "The database or user its wp-config.php names is too long to take the account's prefix here."
	}
	// The new names must not be another database's or user's of this backup.
	// A user that keeps its name is the same user.
	for _, d := range listed {
		if d.name == name || user != c.User && d.name != c.Name && slices.ContainsFunc(d.users, func(u databaseUser) bool { return u.name == user }) {
			return nil, "The new name the database its wp-config.php names would take, or its user's, is in the backup already."
		}
	}
	return &renamed{c.Name, name, c.User, user, c.NativeHash()}, ""
}
