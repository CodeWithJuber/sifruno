//go:build linux

package hostaccounts

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
)

// The app install runs like the WordPress one (wordpress_linux.go): every
// step is a program run as the account's user in its own slice, so a step
// can touch only what the tenant could touch anyway.
const (
	curlPath      = "/usr/bin/curl"
	sha512sumPath = "/usr/bin/sha512sum"
	tarPath       = "/usr/bin/tar"
	mkdirPath     = "/usr/bin/mkdir"
	lsPath        = "/usr/bin/ls"
	rmPath        = "/usr/bin/rm"
	// appWork is the folder in the account's home that holds the download
	// until it is unpacked. It is in the home, so the website's disk limit
	// counts it.
	appWork = ".sifruno-app"
)

func (n *linuxSystem) InstallApp(ctx context.Context, r record, in AppInput) (AppResult, error) {
	app, ok := AppByID(in.App)
	if !ok || n.webUID <= 0 || !r.Web.enabled() || !validAppPHP(app, r.Web.PHPVersion) {
		return AppResult{}, ErrUnavailable
	}
	php := wpPHP(r.Web.PHPVersion)
	for _, p := range []string{php, curlPath, sha512sumPath, tarPath, mkdirPath, lsPath, rmPath, chmodPath} {
		if info, e := trustedFile(p, false); e != nil || info.Mode().Perm()&0001 == 0 {
			return AppResult{}, ErrUnavailable
		}
	}
	// The unpacking would write over the tenant's own files.
	out, code, e := n.runAsSite(ctx, r, lsPath, "", "-A")
	if e != nil || code != 0 {
		return AppResult{}, &InstallError{Step: "folder", Detail: installDetail(out)}
	}
	if len(strings.TrimSpace(string(out))) != 0 {
		return AppResult{}, &InstallError{Step: "folder", Detail: "public_html is not empty"}
	}
	secrets := []string{in.AdminPassword, in.DBPassword}
	work := filepath.Join(r.Account.Home, appWork)
	for _, st := range appSteps(r, app, in, php) {
		var code int
		var e error
		var out []byte
		if st.listing != nil {
			said := &tailBuffer{}
			code, e = n.runSiteProgram(ctx, r, r.Account.PublicHTML, st.path, strings.NewReader(""), st.listing, said, st.args...)
			out = said.b
			if e == nil && code == 0 {
				if why := st.listing.problem(); why != "" {
					code, out = 1, []byte("the archive was not unpacked: "+why)
				}
			}
		} else {
			out, code, e = n.runAsSite(ctx, r, st.path, st.stdin, st.args...)
		}
		if e != nil || code != 0 {
			// The download may fill most of the website's disk; a failed
			// install does not leave it there.
			if ctx.Err() == nil {
				n.runAsSite(ctx, r, rmPath, "", "-rf", "--", work)
			}
			return AppResult{}, &InstallError{Step: st.name, Detail: installDetail(out, secrets...)}
		}
	}
	return AppResult{Version: app.Version}, nil
}

// appStep is one program of an app install. A step with a listing streams its
// output into it.
type appStep struct {
	name, path, stdin string
	args              []string
	listing           *appListing
}

// appSteps is the whole install, in order.
func appSteps(r record, app App, in AppInput, php string) []appStep {
	public, work := r.Account.PublicHTML, filepath.Join(r.Account.Home, appWork)
	archive := filepath.Join(work, "archive")
	run := func(args ...string) []string { return append([]string{"-d", "memory_limit=512M"}, args...) }
	unpack := func(more ...string) []string {
		args := []string{"--extract", app.Compression, "--file=" + archive, "--directory=" + public, "--no-same-owner", "--no-same-permissions", "--no-overwrite-dir"}
		if app.Top != "" {
			args = append(args, "--strip-components=1")
		}
		return append(args, more...)
	}
	entry := app.entry
	if app.Top != "" {
		entry = app.Top + "/" + app.entry
	}
	steps := []appStep{
		{name: "download", path: mkdirPath, args: []string{"-m", "0700", "--", work}},
		// No redirect is followed: the file comes from the listed address.
		// --disable first: no curlrc is read.
		{name: "download", path: curlPath, args: []string{"--disable", "--silent", "--show-error", "--fail", "--proto", "=https", "--tlsv1.2", "--connect-timeout", "30", "--max-filesize", strconv.FormatInt(app.MaxArchive, 10), "--output", archive, app.URL}},
		{name: "checksum", path: sha512sumPath, stdin: app.SHA512 + "  " + archive + "\n", args: []string{"--check", "--strict", "-"}},
		{name: "contents check", path: tarPath, args: []string{"--list", "--verbose", "--numeric-owner", "--quoting-style=escape", app.Compression, "--file=" + archive}, listing: &appListing{app: app}},
		{name: "unpack", path: tarPath, args: unpack("--anchored", "--no-wildcards", "--exclude="+entry)},
	}
	stdin := ""
	for _, s := range app.secrets {
		if s == adminSecret {
			stdin += in.AdminPassword + "\n"
		} else {
			stdin += in.DBPassword + "\n"
		}
	}
	scheme := "http://"
	if in.HTTPS {
		scheme = "https://"
	}
	switch app.ID {
	case AppJoomla:
		steps = append(steps, appStep{name: "install", path: php, stdin: stdin, args: run("installation/joomla.php", "install",
			"--site-name="+in.Title, "--admin-user="+in.AdminUser, "--admin-username="+in.AdminUser, "--admin-email="+in.AdminEmail,
			"--db-type=mysqli", "--db-host="+wpDBHost, "--db-user="+in.DBUser, "--db-name="+in.DBName, "--db-prefix=j_", "--db-encryption=0", "--public-folder=")})
	case AppNextcloud:
		data := AppDataDir(app.ID, r.Account.Home)
		occ := func(name string, args ...string) appStep {
			return appStep{name: name, path: php, args: run(append([]string{"occ"}, args...)...)}
		}
		install := occ("install", "maintenance:install", "--database=mysql", "--database-host="+wpDBHost, "--database-name="+in.DBName,
			"--database-user="+in.DBUser, "--admin-user="+in.AdminUser, "--admin-email="+in.AdminEmail, "--data-dir="+data)
		install.stdin = stdin
		// The web server answers the domain with and without "www.".
		other := "www." + r.Account.Domain
		if bare, ok := strings.CutPrefix(r.Account.Domain, "www."); ok {
			other = bare
		}
		steps = append(steps,
			appStep{name: "data folder", path: mkdirPath, args: []string{"-m", "0700", "--", data}},
			install)
		if app.restore {
			steps = append(steps, appStep{name: "unpack", path: tarPath, args: unpack(entry)})
		}
		steps = append(steps,
			occ("settings", "config:system:set", "trusted_domains", "0", "--value="+r.Account.Domain),
			occ("settings", "config:system:set", "trusted_domains", "1", "--value="+other),
			occ("settings", "config:system:set", "overwrite.cli.url", "--value="+scheme+r.Account.Domain),
			occ("settings", "background:cron"))
	}
	if app.config != "" {
		steps = append(steps, appStep{name: "settings", path: chmodPath, args: []string{"0600", filepath.Join(public, app.config)}})
	}
	return append(steps, appStep{name: "clean up", path: rmPath, args: []string{"-rf", "--", work}})
}
