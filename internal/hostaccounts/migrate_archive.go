package hostaccounts

import (
	"context"
	"errors"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"sifruno/internal/cpmove"
	"sifruno/internal/cpsource"
	"sifruno/internal/cyberbackup"
	"sifruno/internal/dabackup"
	"sifruno/internal/pleskbackup"
	"sifruno/internal/sitemodel"
)

// A migration from a backup file (docs/migration-design.md): the admin
// uploads a cPanel account backup (cpmove-USER.tar.gz), a DirectAdmin user
// backup (user.ADMIN.NAME.tar.zst or .tar.gz, internal/dabackup), a CyberPanel
// website backup (backup-DOMAIN-DATE.tar.gz, internal/cyberbackup) or a Plesk
// subscription backup (backup_DOMAIN_DATE.tar, internal/pleskbackup) through
// the panel, which streams it to POST /v1/migrations/archive. The broker keeps it root's, 0600, in the
// migration's own folder below mailFileRoot, which no update and no rollback
// copies, for the 24 hours any migration lives, and reads
// it with pleskbackup.Open, which tells the four apart by their contents, bounds
// every size and refuses names outside the archive. Every later step reads the file again and takes only what
// it needs: the plan the metadata and the .htaccess files, the copy the
// home, each database step its own dump, the certificate step the
// installed certificate. From the staged copy on, a backup file's move is
// an SSH move's: the same tier check and conversion, cp as the site's user,
// the dump loaded as the site's user. Finishing the migration deletes the
// file. Nothing on any other server is touched.

const (
	// maxArchiveBytes bounds one uploaded backup file.
	maxArchiveBytes = 32 << 30
	// archiveUploadTimeout bounds the upload and its first read.
	archiveUploadTimeout = 2 * time.Hour
	// PanelDirectAdmin is MigrationArchive.Panel for a DirectAdmin backup.
	PanelDirectAdmin = "directadmin"
	// PanelCyberPanel is MigrationArchive.Panel for a CyberPanel backup.
	PanelCyberPanel = "cyberpanel"
	// PanelPlesk is MigrationArchive.Panel for a Plesk backup.
	PanelPlesk = "plesk"
)

// ArchivePanels names the backup file of each panel, by
// MigrationArchive.Panel: the one list of what Sifruno reads.
var ArchivePanels = map[string]string{
	"":               "a cPanel backup file",
	PanelDirectAdmin: "a DirectAdmin backup file",
	PanelCyberPanel:  "a CyberPanel backup file",
	PanelPlesk:       "a Plesk backup file",
}

// archiveSources is the panel of each backup reader's model.
var archiveSources = map[string]string{sitemodel.SourceDirectAdmin: PanelDirectAdmin, sitemodel.SourceCyberPanel: PanelCyberPanel, sitemodel.SourcePlesk: PanelPlesk}

// websiteWas is the folder of the old home that is public_html here, for a
// move from a backup of a panel that keeps the website in another place, or
// "" for any other move. The copy has a link of that name to public_html.
func websiteWas(rec migrationRecord) string {
	switch {
	case rec.Archive == nil:
	case rec.Archive.Panel == PanelDirectAdmin:
		return "domains/" + rec.Archive.Domain + "/public_html"
	case rec.Archive.Panel == PanelPlesk:
		return "httpdocs"
	}
	return ""
}

// aboveWebsite are the .htaccess files, by their place in the home, of the
// folders the old web server read before the website's own, which was in was
// (websiteWas). It applied them to the website, and this server does not.
func aboveWebsite(was string) []string {
	files := []string{".htaccess"}
	for i, c := range was {
		if c == '/' {
			files = append(files, was[:i]+"/.htaccess")
		}
	}
	return files
}

// validArchive checks what a record says a backup file holds.
func validArchive(a *MigrationArchive) bool {
	if a == nil || !cpsource.UserPattern.MatchString(a.User) || !cpsource.ValidDomain(a.Domain) || a.Bytes <= 0 || a.Bytes > maxArchiveBytes || a.HomeBytes < 0 ||
		len(a.Databases) > cpsource.MaxDatabases || len(a.NotCarried) > sitemodel.MaxNotCarried || !validArchiveHome(a.Panel, a.Home, a.User, a.Domain) ||
		(a.PHPSource != "" && !validText(a.PHPSource, 64)) || ArchivePanels[a.Panel] == "" || !validRename(a) {
		return false
	}
	for _, d := range a.Databases {
		if !validDatabaseName(d) || !strings.HasPrefix(d, a.User+"_") {
			return false
		}
	}
	for _, item := range a.NotCarried {
		if !utf8.ValidString(item.Part+item.Text+item.Where) || len(item.Part) > 32 || len(item.Text) > 1024 || len(item.Where) > 1024 {
			return false
		}
	}
	return true
}

// validArchiveHome is the home the backup's old server gave the website:
// an absolute clean path that ends in the account's name, as cPanel's and
// DirectAdmin's do, or for CyberPanel and Plesk in the domain, in the
// spelling the old server used.
func validArchiveHome(panel, home, user, domain string) bool {
	last := path.Base(home) == user
	if panel == PanelCyberPanel || panel == PanelPlesk {
		last = strings.ToLower(path.Base(home)) == domain
	}
	return last && strings.HasPrefix(home, "/") && path.Clean(home) == home && strings.Count(home, "/") >= 2 &&
		resticSafeArgumentSet.MatchString(home) && !strings.Contains(home, ":")
}

// validRename checks the one database a CyberPanel or Plesk backup's
// WordPress site takes under a new name: both new names are the account's own.
func validRename(a *MigrationArchive) bool {
	r := a.WordPress
	if r == nil {
		return true
	}
	return (a.Panel == PanelCyberPanel || a.Panel == PanelPlesk) && validDatabaseName(r.Source) && slices.Contains(a.Databases, r.Database) &&
		validDatabaseName(r.User) && len(r.User) <= 47 && strings.HasPrefix(r.User, a.User+"_")
}

// archiveRename is the rename the file's model asks for, nil for none. The
// database may keep its name while its user takes another.
func archiveRename(a *cpmove.Archive) *ArchiveWordPress {
	for _, d := range a.Site.Databases {
		if d.SourceName == "" {
			continue
		}
		out, changed := &ArchiveWordPress{Source: d.SourceName, Database: d.Name}, d.SourceName != d.Name
		for _, u := range a.Site.Users {
			if slices.ContainsFunc(u.Grants, func(g cpsource.Grant) bool { return g.Database == d.Name }) {
				out.User = u.Name
				changed = changed || u.SourceName != "" && u.SourceName != u.Name
			}
		}
		if changed {
			return out
		}
	}
	return nil
}

func validArchiveOpen(in MigrationArchiveInput, actor string) bool {
	return in.Size > 0 && in.Size <= maxArchiveBytes && validText(in.Reason, 500) && validText(actor, 120)
}

// openArchiveMigration takes an uploaded backup file as a migration's
// source. The upload runs outside migrateMu, so a finish or another
// migration does not wait for it; the id is reserved meanwhile, so the
// sweep does not take its folder for a stray one.
func (s *store) openArchiveMigration(ctx context.Context, in MigrationArchiveInput, body io.Reader, actor string) (Migration, error) {
	if ctx == nil || body == nil || !validArchiveOpen(in, actor) {
		return Migration{}, ErrInvalid
	}
	if s.migrate == nil {
		return Migration{}, ErrUnavailable
	}
	id, err := s.reserveArchive(ctx)
	if err != nil {
		return Migration{}, err
	}
	defer func() {
		s.migrateMu.Lock()
		delete(s.uploading, id)
		s.migrateMu.Unlock()
	}()
	work, cancel := backupContext(ctx, archiveUploadTimeout)
	defer cancel()
	a, err := s.migrate.SaveArchive(work, id, in.Size, body, s.accountTaken)
	if err != nil {
		_ = s.migrate.Forget(id)
		return Migration{}, err
	}
	if a.Site.DocRoot != "public_html" {
		_ = s.migrate.Forget(id)
		return Migration{}, &MigrationError{Step: "source", Detail: "The website's files are not in the account's public_html folder. This version moves only sites kept in public_html."}
	}
	// The old home's path is where its .htaccess files' AuthUserFile lines
	// point; one this does not take is the panel's usual.
	panel, home := archiveSources[a.Site.Source], a.Site.Home
	if !validArchiveHome(panel, home, a.Site.Account, a.Site.Domain) {
		switch panel {
		case PanelCyberPanel:
			home = "/home/" + a.Site.Domain
		case PanelPlesk:
			home = "/var/www/vhosts/" + a.Site.Domain
		default:
			home = "/home/" + a.Site.Account
		}
	}
	archive := &MigrationArchive{User: a.Site.Account, Domain: a.Site.Domain, Databases: []string{}, Bytes: in.Size, HomeBytes: a.HomeBytes, Home: home, NotCarried: slices.Clone(a.Site.NotCarried),
		WWW: a.Site.WWW, Panel: panel, WordPress: archiveRename(a)}
	// The site's PHP package as userdata names it (ea-php74), for the
	// summary; one that is not plain text is left out.
	if validText(a.Site.PHP.Source, 64) {
		archive.PHPSource = a.Site.PHP.Source
	}
	for _, d := range a.Site.Databases {
		archive.Databases = append(archive.Databases, d.Name)
	}
	// The summary names the links the move would leave out; one it would
	// refuse stops the plan, which says why.
	if moved, err := archiveLinks(a.Links, home, fromBackupFile.of(migrationRecord{Archive: archive})); err == nil {
		archive.NotCarried = moved.notCarried(archive.NotCarried)
	}
	if archive.NotCarried == nil {
		archive.NotCarried = []sitemodel.Item{}
	}
	m := migrationRecord{ID: id, Via: ViaArchive, Actor: actor, Reason: in.Reason, CreatedAt: time.Now().UTC(), Archive: archive}
	s.migrateMu.Lock()
	defer s.migrateMu.Unlock()
	if err := s.putMigration(m); err != nil {
		_ = s.migrate.Forget(id)
		return Migration{}, err
	}
	return m.view(), nil
}

// accountTaken says whether an account here has the name, so a backup whose
// account name the reader chooses takes another.
func (s *store) accountTaken(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := s.records()
	return err == nil && slices.ContainsFunc(items, func(r record) bool { return r.Account.Username == name })
}

// accountNames are the names a CyberPanel or Plesk backup may give its account: ones
// a new account takes here.
func accountNames(taken func(string) bool) cyberbackup.Names {
	return cyberbackup.Names{Valid: func(n string) bool { return validUsername(n) && !webServerNames[n] }, Taken: taken}
}

// sameAccount reads the file again for the account it gave at the upload.
func archiveAccountNames(rec migrationRecord) cyberbackup.Names {
	if rec.Archive == nil {
		return accountNames(nil)
	}
	user := rec.Archive.User
	return accountNames(func(n string) bool { return n != user })
}

// reserveArchive sweeps, checks the migration count with the uploads in
// progress, and reserves a new id for an upload.
func (s *store) reserveArchive(ctx context.Context) (string, error) {
	s.migrateMu.Lock()
	defer s.migrateMu.Unlock()
	if err := s.sweepMigrations(ctx, time.Now().UTC()); err != nil {
		return "", err
	}
	items, err := s.migrationRecords()
	if err != nil {
		return "", err
	}
	if len(items)+len(s.uploading) >= maxMigrations {
		return "", ErrConflict
	}
	id, err := randomID()
	if err != nil {
		return "", err
	}
	if s.uploading == nil {
		s.uploading = map[string]bool{}
	}
	s.uploading[id] = true
	return id, nil
}

// archiveAccounts is the one account a backup file holds.
func archiveAccounts(m migrationRecord) []cpsource.Account {
	a := m.Archive
	return []cpsource.Account{{User: a.User, Domain: a.Domain, DiskUsedMiB: mibOf(a.HomeBytes), PHPSource: a.PHPSource}}
}

func mibOf(n int64) int64 { return (n + 1<<20 - 1) >> 20 }

// planArchive reads the backup file again for the plan: its metadata, and
// its .htaccess files for the tier (planTier, as for a server).
func (s *store) planArchive(ctx context.Context, m migrationRecord, in MigrationPlanInput) (MigrationPlan, error) {
	if in.CPanel != nil {
		return MigrationPlan{}, ErrInvalid
	}
	if in.Username != m.Archive.User {
		return MigrationPlan{}, &MigrationError{Step: "account_missing", Detail: "The backup file holds the account " + m.Archive.User + ", not " + in.Username + "."}
	}
	a, err := s.migrate.ReadArchive(ctx, m)
	if err != nil {
		return MigrationPlan{}, err
	}
	rename := archiveRename(a)
	if archiveSources[a.Site.Source] != m.Archive.Panel || a.Site.Account != m.Archive.User || a.Site.Domain != m.Archive.Domain || (rename == nil) != (m.Archive.WordPress == nil) || rename != nil && *rename != *m.Archive.WordPress {
		return MigrationPlan{}, &MigrationError{Step: "archive", Detail: "The backup file no longer holds what it held when it was uploaded."}
	}
	// A link the move cannot carry stops it here, before anything is made;
	// the files step checks again.
	moved, err := archiveLinks(a.Links, m.Archive.Home, fromBackupFile.of(m))
	if err != nil {
		return MigrationPlan{}, err
	}
	site := a.Site
	plan := MigrationPlan{Username: site.Account, Domain: site.Domain, Aliases: slices.Clone(site.Aliases), WWW: site.WWW, PHPSource: site.PHP.Source,
		DiskUsedMiB: site.DiskUsedMiB, DiskLimitMiB: site.DiskLimitMiB, Databases: []cpsource.Database{}, Users: slices.Clone(a.Users),
		GrantsSkipped: []string{}, Cron: slices.Clone(site.Cron), CronSkipped: []string{}, Probes: []MigrationProbe{}, TierCauses: []string{},
		Converted: []MigrationFolder{}, TierRefusals: []string{}, NotCarried: moved.notCarried(slices.Clone(site.NotCarried)), DNSZone: a.Zone}
	for _, d := range site.Databases {
		db := cpsource.Database{Name: d.Name, Users: []string{}}
		for _, u := range a.Users {
			if slices.ContainsFunc(u.Grants, func(g cpsource.Grant) bool { return g.Database == d.Name }) {
				db.Users = append(db.Users, u.Name)
			}
		}
		plan.Databases = append(plan.Databases, db)
	}
	if plan.Aliases == nil {
		plan.Aliases = []string{}
	}
	if plan.Cron == nil {
		plan.Cron = []cpsource.CronLine{}
	}
	if err := s.planTier(ctx, m, m.Archive.Home, nil, &plan); err != nil {
		return MigrationPlan{}, err
	}
	return plan, nil
}

// archiveSite checks that the account is the one the backup file holds,
// with its domain: a backup file's copy goes into that account only.
func archiveSite(m migrationRecord, r record) error {
	if r.Account.Username != m.Archive.User || r.Account.Domain != m.Archive.Domain {
		return &MigrationError{Step: "source", Detail: "The backup file holds the account " + m.Archive.User + " with " + m.Archive.Domain + ", not this site."}
	}
	return nil
}

// archiveCertificate is the backup's installed certificate for the
// domain, in the form the SSH path's answer takes, or ErrNoCertificate.
func (s *store) archiveCertificate(ctx context.Context, m migrationRecord) (cpsource.VhostSSL, error) {
	a, err := s.migrate.ReadArchive(ctx, m)
	if err != nil {
		return cpsource.VhostSSL{}, err
	}
	defer clear(a.KeyPEM)
	if len(a.CertificatePEM) == 0 || len(a.KeyPEM) == 0 {
		return cpsource.VhostSSL{}, cpsource.ErrNoCertificate
	}
	return cpsource.VhostSSL{Certificate: string(a.CertificatePEM), Key: string(a.KeyPEM)}, nil
}

// linkSource is where a move read a home's links, for a refusal's words:
// what holds the copy, what to do once a link is put right there, what an
// old server listed (homeFailure), and what a link must stay inside, as
// "outside ..." and then "inside ..." name it. was is websiteWas's answer,
// for the folders above the website.
type linkSource struct{ holds, again, listed, outside, inside, was string }

// of is the source with what the record says of its home's layout.
func (from linkSource) of(rec migrationRecord) linkSource {
	from.was = websiteWas(rec)
	return from
}

var (
	fromBackupFile = linkSource{holds: "the backup file", again: "make a new backup file", outside: "the account's home", inside: "the home"}
	fromOldServer  = linkSource{holds: "the old server's home folder", again: "move the website again", listed: "the account's home folder", outside: "the account's home", inside: "the home"}
	// fromServerSite is another Linux server's: its copy is the website's
	// folder alone, staged as the home's public_html, so a link must stay
	// inside that folder.
	fromServerSite = linkSource{holds: "the website's folder", again: "move the website again", listed: "the website's folder", outside: "the website's folder", inside: "that folder"}
)

// archiveLinks is the move's one rule for the links of a website's home,
// for every Source, and the seam each step calls that judges them: the
// plan, before anything is made, and the files step, from what it staged,
// so no Source and no step can judge a link differently. A backup file's
// links are those cpmove.Read found in it; a cPanel server's (WHM or SSH)
// are those of rsync's listing of the old home at the plan, and of the
// staged copy at the files step (HomeLinks, stagedLinks); another Linux
// server's are those of its website's folder, followed in that folder
// alone and named as the copy stages it, below public_html (ServerLinks,
// stagedLinks, inPublicHTML).
//
// links are cpmove's: each link followed among the home's own entries as
// the kernel will follow it once the home is copied (cpmove.Home, this
// rule's internal seam). oldHome is the path on the old server of what
// the copy holds: the home, or another Linux server's website folder;
// from says where the links were read. archiveLinks returns what moves
// and what the move leaves out (movedLinks); or, when any link cannot
// move, a *MigrationError (step "source") that explains the first, says
// what to do on the old server, and names the others as far as the panel
// shows a detail (its last 512 bytes, in ASCII). It reads and changes
// nothing else. leftOut and linkRefusal hold the rule itself.
func archiveLinks(links []cpmove.Link, oldHome string, from linkSource) (movedLinks, error) {
	moved, above := movedLinks{carried: map[string]bool{}}, aboveWebsite(from.was)
	var detail string
	var refused []string
	for _, l := range links {
		if leftOut(l, above) {
			moved.leftOut = append(moved.leftOut, l.Name)
			continue
		}
		if why := linkRefusal(l, oldHome, from); why != "" {
			if detail == "" {
				detail = why
			}
			refused = append(refused, linkWords(l.Name))
			continue
		}
		if rel, ok := strings.CutPrefix(l.Name, "public_html/"); ok {
			moved.carried[rel] = true
		}
	}
	if len(refused) == 0 {
		return moved, nil
	}
	if rest := refused[1:]; len(rest) > 0 {
		var names []string
		for _, word := range rest {
			if len(detail)+len(" Also: ")+len(strings.Join(names, ", "))+len(", ")+len(word)+len(" and 99999 more.") > 512 {
				break
			}
			names = append(names, word)
		}
		switch more := len(rest) - len(names); {
		case len(names) == 0:
			detail += " " + strings.ToUpper(from.holds[:1]) + from.holds[1:] + " has " + strconv.Itoa(more) + " more links like it."
		case more > 0:
			detail += " Also: " + strings.Join(names, ", ") + " and " + strconv.Itoa(more) + " more."
		default:
			detail += " Also: " + strings.Join(names, ", ") + "."
		}
	}
	return movedLinks{}, &MigrationError{Step: "source", Detail: detail}
}

// movedLinks is what the link rule decided for a home it did not refuse.
type movedLinks struct {
	// carried are the links in public_html that move as links, relative
	// to public_html, which the tier check sets aside (htaccess
	// SiteResult.WithoutLinks).
	carried map[string]bool
	// leftOut are the links the move leaves out, by home-relative name,
	// in name order: the files step takes them out of what it staged.
	leftOut []string
}

// leftOut is a link outside public_html that leads out of the home: an
// app's link to the old server's own programs, such as the many absolute
// links to /opt/alt in the virtualenv/ and nodevenv/ folders CloudLinux's
// Python and Node.js selectors make. The copy could not keep it working,
// and the website does not serve it, so the move leaves it out and says so
// (movedLinks.notCarried) instead of refusing the home. Inside public_html
// the rule refuses such a link: the website would serve it. So it does a
// .htaccess file of above (aboveWebsite): its rules were the website's, and
// the tier check cannot see a file the copy does not hold.
func leftOut(l cpmove.Link, above []string) bool {
	return l.Problem == cpmove.LinkOutside && l.Name != "public_html" && !strings.HasPrefix(l.Name, "public_html/") && !slices.Contains(above, l.Name)
}

// notCarried adds to items one note that names the links left out, as
// many as a note holds (1024 bytes), and says what to do: set the app
// they belong to up again here. A full list (sitemodel.MaxNotCarried)
// ends with sitemodel's own last item instead.
func (m movedLinks) notCarried(items []sitemodel.Item) []sitemodel.Item {
	if len(m.leftOut) == 0 {
		return items
	}
	const why = ". Each names a place outside the account's home, or the old home by its full path, as the links of an app set up with CloudLinux's Python or Node.js selector do (to /opt/alt); a copy would not keep working here. Set that app up again on this server once the website is here."
	text := "The move leaves out " + strconv.Itoa(len(m.leftOut)) + " link(s) outside public_html: "
	var names []string
	for _, name := range m.leftOut {
		if len(text)+len(strings.Join(names, ", "))+len(", ")+len(linkWords(name))+len(" and 999999 more")+len(why) > 1024 {
			break
		}
		names = append(names, linkWords(name))
	}
	text += strings.Join(names, ", ")
	if more := len(m.leftOut) - len(names); more > 0 {
		text += " and " + strconv.Itoa(more) + " more"
	}
	s := sitemodel.Site{NotCarried: items}
	s.Skip("files", text+why, "")
	return s.NotCarried
}

// linkRefusal is the rule for one link: "" when it moves as a link, else
// why it cannot and what to do on the old server. A link moves when it
// stays inside the home and leads to something the copy holds. Inside
// public_html, a link to a folder moves only when that folder holds no
// .htaccess file and no link to a folder below it: the tier check converts
// a folder's rules at the folder's own address, and through the link they
// would not apply. public_html itself must be a folder.
func linkRefusal(l cpmove.Link, oldHome string, from linkSource) string {
	name, target := linkWords(l.Name), linkWords(l.Target)
	fix := " On the old server, replace the link with what it leads to or remove it, then " + from.again + "."
	switch {
	case l.Name == "public_html":
		return "public_html is itself a link (to " + target + "); this version moves a website whose public_html is a real folder. On the old server, put the site's files in public_html itself, then " + from.again + "."
	case l.Problem == cpmove.LinkOutside && slices.Contains(aboveWebsite(from.was), l.Name):
		return "The link " + name + " leads to " + target + ", outside " + from.outside + ", so its rules cannot be read. The old web server applied them to the website. On the old server, put the rules the website needs in public_html/.htaccess and remove the link, then " + from.again + "."
	case l.Problem == cpmove.LinkOutside:
		why := "The link " + name + " leads to " + target + ", outside " + from.outside + "; a link moves only when it stays inside " + from.inside + "."
		if l.Target == oldHome || strings.HasPrefix(l.Target, oldHome+"/") {
			why += " It names " + from.inside + " by its full path: write it relative to the link's own folder."
		}
		return why + fix
	case l.Problem == cpmove.LinkLoop:
		return "The link " + name + " leads round a loop of links, or through more than 40." + fix
	case l.Problem == cpmove.LinkMissing:
		return "The link " + name + " leads to " + target + ", which " + from.holds + " does not hold or this move leaves out (mail, logs, tmp, ssl, .ssh and the like)." + fix
	case l.Problem != "":
		// A reason this rule does not know refuses too.
		return "The link " + name + " leads to " + target + ", which this move cannot follow." + fix
	case strings.HasPrefix(l.Name, "public_html/") && l.Folder && l.Holds:
		return "The link " + name + " leads to the folder " + linkWords(l.To) + ", which holds .htaccess files or links to folders; this server applies a folder's .htaccess rules at its own address, not through a link." + fix
	}
	return ""
}

// linkWords is a name or link text from a home as a refusal shows it:
// printable ASCII (the panel keeps no other byte), at most 80 bytes, so
// the longest first refusal (two of these, the full-path hint and what to
// do: at most 446 bytes, with fromServerSite's words) and the count of the
// others (at most 60, with six digits) fit the panel's 512.
func linkWords(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c < 0x20 || c > 0x7e {
			b[i] = '?'
		}
	}
	if len(b) > 80 {
		return string(b[:77]) + "..."
	}
	return string(b)
}

// archiveFailure says in plain words why a backup file cannot be used.
func archiveFailure(err error) error {
	var below *cpmove.LinkError
	var hard *cpmove.HardLinkError
	var refused *dabackup.Refusal
	var cyber *cyberbackup.Refusal
	var plesk *pleskbackup.Refusal
	switch {
	case errors.As(err, &plesk):
		return &MigrationError{Step: "archive_refused", Detail: plesk.Text}
	case errors.As(err, &cyber):
		return &MigrationError{Step: "archive_refused", Detail: cyber.Text}
	case errors.As(err, &below) && below.Entry == "":
		return &MigrationError{Step: "archive", Detail: "The backup file makes " + linkWords(below.Link) + " a link and also holds entries inside it. A backup of real folders never holds both, and writing them would follow the link, so the file was not used. Make a new backup file on the old server and upload that."}
	case errors.As(err, &below):
		return &MigrationError{Step: "archive", Detail: "The backup file holds " + linkWords(below.Entry) + " inside " + linkWords(below.Link) + ", which the same file makes a link. A backup of real folders never holds both, and writing it would follow the link, so the file was not used. Make a new backup file on the old server and upload that."}
	case errors.As(err, &refused):
		return &MigrationError{Step: "archive_refused", Detail: refused.Text}
	case errors.As(err, &hard):
		return &MigrationError{Step: "archive_refused", Detail: "The backup file holds " + linkWords(hard.Name) + " as a second name (hard link) of another file, which Sifruno does not copy, so its rules would be lost. On the old server, replace it with a copy of the file, then make the backup again."}
	case errors.Is(err, cpmove.ErrNotCPMove), errors.Is(err, dabackup.ErrNotDirectAdmin), errors.Is(err, cyberbackup.ErrNotCyberPanel):
		return &MigrationError{Step: "archive", Detail: "Sifruno reads four kinds of backup file: a cPanel full account backup (with a cp/USER file and a readable main domain), a DirectAdmin user backup (user.ADMIN.NAME.tar.zst or .tar.gz, with backup/user.conf), a CyberPanel website backup (backup-DOMAIN-DATE.tar.gz, with meta.xml) and a Plesk backup of one subscription (backup_DOMAIN_DATE.tar, with backup_info_DATE.xml). This file is none of these."}
	case errors.Is(err, cpmove.ErrLimit):
		return &MigrationError{Step: "archive", Detail: "The backup file holds more than this server takes in one move: a file over 32 GiB, more than 100,000 files and folders (or 200,000 folders, counting those it does not list) besides the account's mail, logs and other parts that do not move, more than 2,000,000 of those, a name longer than 4096 bytes, names or links that take too long to read and follow, more data than this server has free, or more than 64 times its own size once unpacked."}
	case errors.Is(err, sitemodel.ErrInvalid):
		return &MigrationError{Step: "archive", Detail: installDetail([]byte(err.Error())) + "."}
	case errors.Is(err, cpmove.ErrCanceled):
		return &MigrationError{Step: "archive", Detail: "Reading the backup file took longer than this server waits, so it stopped."}
	case errors.Is(err, cpmove.ErrArchive), errors.Is(err, cpmove.ErrUnsupported):
		return &MigrationError{Step: "archive", Detail: "The backup file is damaged or in a form Sifruno does not read. It must be the whole .tar.gz, .tar.zst or .tar that cPanel's, DirectAdmin's, CyberPanel's or Plesk's backup made, as it was made."}
	}
	return ErrUnavailable
}
