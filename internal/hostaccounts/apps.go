package hostaccounts

import (
	"context"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// App is one application New website can install beside WordPress. The list
// is code, not a catalogue: a request names an entry by ID and nothing else
// from it reaches an address, a path or a command.
type App struct {
	ID, Name string
	// Maker is who publishes the app, as the panel says it.
	Maker, About, Version string
	// URL is the release archive on the project's own host, and SHA512 what
	// that archive must hash to before it is unpacked.
	URL, SHA512 string
	// Compression is tar's flag for the archive, and Top its single top
	// folder, or "" when the files are at its root.
	Compression, Top string
	// MaxArchive, MaxUnpacked and MaxEntries bound the download and what it
	// may unpack to.
	MaxArchive, MaxUnpacked int64
	MaxEntries              int
	// PHP are the versions the app runs on and this server offers.
	PHP []string
	// Settings are the PHP limits the app needs, set on the website.
	Settings []PHPSettingInput
	// MinDiskMiB and MinMemoryMiB are what a website needs to hold and run
	// it, MinCPUPercent and MinIOMiB what lets its install end well inside
	// appTimeout.
	MinDiskMiB, MinMemoryMiB, MinCPUPercent, MinIOMiB int
	// AdminUserMin and AdminUserMax are the lengths the app's own installer
	// takes for its admin's name.
	AdminUserMin, AdminUserMax int
	// SiteName says the app asks for the website's name.
	SiteName bool
	// AdminPath is where the app's admin signs in.
	AdminPath string
	// Secrets is the order the installer asks for the two passwords on its
	// input.
	secrets []appSecret
	// entry is the file that would let a visitor run the app's own setup in a
	// browser. It is not in its place until the installer has finished, and
	// restore says the finished app needs it.
	entry   string
	restore bool
	// config is the file the installer writes that only the site's user may
	// read, or "".
	config string
}

type appSecret int

const (
	adminSecret appSecret = iota
	databaseSecret
)

const (
	AppJoomla    = "joomla"
	AppNextcloud = "nextcloud"
)

// apps is the whole list. Every entry needs a MariaDB database.
var apps = []App{
	{
		ID: AppJoomla, Name: "Joomla", Maker: "the Joomla project (Open Source Matters)",
		About: "A website with pages, menus and users.", Version: "6.2.2",
		URL:         "https://update.joomla.org/releases/6.2.2/Joomla_6.2.2-Stable-Full_Package.tar.gz",
		SHA512:      "716972df08d69a6e51bc2bc2d8d3425ebc2a613c0a02bfe87ca3caed41cf89d757bc2f71917dba750137cd97421dbb0faa26533d5c49c7da4c0fb641b69ad63b",
		Compression: "--gzip", MaxArchive: 48 << 20, MaxUnpacked: 160 << 20, MaxEntries: 20000,
		PHP:        []string{"8.3", "8.4"},
		Settings:   []PHPSettingInput{{"memory_limit", "256M"}, {"upload_max_filesize", "32M"}, {"post_max_size", "40M"}, {"max_execution_time", "120"}},
		MinDiskMiB: 1024, MinMemoryMiB: 256, MinCPUPercent: minLimitCPUPercent, MinIOMiB: minLimitIOMiB,
		AdminUserMin: 2, AdminUserMax: 30, SiteName: true, AdminPath: "administrator/",
		secrets: []appSecret{adminSecret, databaseSecret},
		entry:   "installation/index.php", config: "configuration.php",
	},
	{
		ID: AppNextcloud, Name: "Nextcloud", Maker: "Nextcloud GmbH and the Nextcloud community",
		About: "Files, calendars and contacts of your own.", Version: "35.0.4",
		URL:         "https://download.nextcloud.com/server/releases/nextcloud-35.0.4.tar.bz2",
		SHA512:      "a9ea8b6b967594dd941c9d1a6f441e1b47d6d8490f3dc9ca00973377235926003042aa41b7e9afbac569aeaa52e423928f878390a1d97617344529724d829860",
		Compression: "--bzip2", Top: "nextcloud", MaxArchive: 320 << 20, MaxUnpacked: 1100 << 20, MaxEntries: 45000,
		PHP:      []string{"8.3", "8.4"},
		Settings: []PHPSettingInput{{"memory_limit", "512M"}, {"upload_max_filesize", "512M"}, {"post_max_size", "512M"}, {"max_execution_time", "3600"}, {"max_input_time", "3600"}},
		// The archive and the unpacked files are both on disk for a while,
		// about 1.1 GiB before a single file of the person's.
		// Its bzip2 archive is read twice, 23 seconds of one CPU each time
		// when measured, and about 1 GB is written.
		MinDiskMiB: 2048, MinMemoryMiB: 512, MinCPUPercent: 25, MinIOMiB: 5,
		AdminUserMin: 1, AdminUserMax: 60, AdminPath: "index.php/settings/admin",
		secrets: []appSecret{databaseSecret, adminSecret},
		entry:   "index.php", restore: true,
	},
}

// Apps returns the list, in the order the panel shows it.
func Apps() []App { return slices.Clone(apps) }

// AppByID returns the app with that ID.
func AppByID(id string) (App, bool) {
	i := slices.IndexFunc(apps, func(a App) bool { return a.ID == id })
	if i < 0 {
		return App{}, false
	}
	return apps[i], true
}

// ValidAdminUser reports whether the app takes name for its admin. It is
// WordPress's rule here without a leading dot: Nextcloud names a folder after
// its admin and refuses "." and "..", and the names of its own hidden files.
func (a App) ValidAdminUser(name string) bool {
	return wpAdminPattern.MatchString(name) && name[0] != '.' && len(name) >= a.AdminUserMin && len(name) <= a.AdminUserMax
}

// AppDataDir is where an app keeps what people put into it: in the account's
// home, outside public_html, so no address reaches it and backups take it.
// "" for an app that keeps its files with its code.
func AppDataDir(id, home string) string {
	if id != AppNextcloud {
		return ""
	}
	return path.Join(home, "nextcloud-data")
}

// AppCron is the app's scheduled job, if it needs one.
func AppCron(id, username, phpVersion string) (CronJob, bool) {
	if id != AppNextcloud || !validUsername(username) || !validAppPHP(apps[1], phpVersion) {
		return CronJob{}, false
	}
	return CronJob{Schedule: "*/5 * * * *", Command: "/usr/local/lsws/lsphp" + strings.ReplaceAll(phpVersion, ".", "") + "/bin/php -d memory_limit=512M -f /home/" + username + "/public_html/cron.php"}, true
}

func validAppPHP(a App, version string) bool { return slices.Contains(a.PHP, version) }

// AppInput installs an app into a live, empty website. The passwords reach
// the app's installer on its input, never in a process argument.
type AppInput struct {
	ExpectedRevision uint64 `json:"expected_revision"`
	App              string `json:"app"`
	HTTPS            bool   `json:"https"`
	Title            string `json:"title"`
	AdminUser        string `json:"admin_user"`
	AdminEmail       string `json:"admin_email"`
	AdminPassword    string `json:"admin_password"`
	DBName           string `json:"db_name"`
	DBUser           string `json:"db_user"`
	DBPassword       string `json:"db_password"`
}

// AppResult reports the installed version.
type AppResult struct {
	Version string `json:"version"`
}

// AppService is implemented by the store and the client. A failed step comes
// back as an *InstallError.
type AppService interface {
	InstallApp(ctx context.Context, id string, in AppInput, actor string) (AppResult, error)
}

// appTimeout bounds a whole install: Nextcloud downloads 240 MB and unpacks
// 800 MB. It does not follow the caller.
const appTimeout = 30 * time.Minute

// AppTimeout is how long the panel waits for an install before it gives up.
const AppTimeout = appTimeout + 2*time.Minute

// validApp checks what the caller sent, as validWordPress does.
func validApp(in AppInput, username string) bool {
	a, ok := AppByID(in.App)
	title := !a.SiteName && in.Title == "" || a.SiteName && validText(in.Title, 200) && strings.TrimSpace(in.Title) != ""
	prefix := username + "_"
	return ok && title && in.ExpectedRevision != 0 &&
		a.ValidAdminUser(in.AdminUser) && validAdminEmail(in.AdminEmail) &&
		validSecret(in.AdminPassword) && validSecret(in.DBPassword) &&
		wpDBNamePattern.MatchString(in.DBName) && strings.HasPrefix(in.DBName, prefix) && len(in.DBName) > len(prefix) &&
		wpDBNamePattern.MatchString(in.DBUser) && len(in.DBUser) <= 47 && strings.HasPrefix(in.DBUser, prefix) && len(in.DBUser) > len(prefix)
}

// appListLine is one line of GNU tar's --extract --verbose --verbose
// --numeric-owner:
// type and mode, uid/gid, size, date, time, name.
var appListLine = regexp.MustCompile(`^([-dl])[rwxsStT-]{9} [0-9]+/[0-9]+ +([0-9]{1,15}) [0-9]{4}-[0-9]{2}-[0-9]{2} [0-9]{2}:[0-9]{2} (.+)$`)

// appListing reads that listing as tar writes it and refuses an archive
// that holds anything but plain files, folders and links to a neighbour,
// names a path outside where it is unpacked, or is larger than the app's
// entry allows. The checksum pins the archive; this holds even if a wrong
// one were ever listed.
type appListing struct {
	app     App
	partial []byte
	entries int
	size    int64
	refused string
}

const maxAppListLine = 4096

func (l *appListing) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 && l.refused == "" {
		end := slices.Index(p, '\n')
		if end < 0 {
			if len(l.partial)+len(p) > maxAppListLine {
				l.refused = "a name is too long"
			} else {
				l.partial = append(l.partial, p...)
			}
			break
		}
		line := string(append(l.partial, p[:end]...))
		l.partial, p = l.partial[:0], p[end+1:]
		l.line(line)
	}
	// The rest of a refused listing is read and dropped, so tar ends.
	return n, nil
}

func (l *appListing) line(line string) {
	m := appListLine.FindStringSubmatch(line)
	if m == nil {
		l.refused = "it holds something that is not a plain file, a folder or a link"
		return
	}
	kind, name := m[1], m[3]
	if kind == "l" {
		parts := strings.Split(name, " -> ")
		if len(parts) != 2 || parts[1] == "." || parts[1] == ".." || strings.Contains(parts[1], "/") {
			l.refused = "it holds a link that leads out of its folder"
			return
		}
		name = parts[0]
	}
	if kind == "d" {
		name = strings.TrimSuffix(name, "/")
	}
	if name == "" || path.IsAbs(name) || path.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") ||
		l.app.Top != "" && !(name == l.app.Top && kind == "d") && !strings.HasPrefix(name, l.app.Top+"/") {
		l.refused = "it names a path outside its folder"
		return
	}
	size, err := strconv.ParseInt(m[2], 10, 64)
	l.entries++
	l.size += size
	if err != nil || l.entries > l.app.MaxEntries || l.size > l.app.MaxUnpacked {
		l.refused = "it unpacks to more than " + l.app.Name + " may"
	}
}

// problem is why the listed archive is refused, or "".
func (l *appListing) problem() string {
	if l.refused == "" && (len(l.partial) > 0 || l.entries == 0) {
		return "its list of files could not be read to the end"
	}
	return l.refused
}
