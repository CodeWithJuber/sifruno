package wizard

import (
	"context"
	"strings"

	"sifruno/internal/cpsource"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/sitemodel"
)

// cpanelSite is the cPanel adapter onto the website model
// (docs/migration-design.md): the broker's plan of a cPanel account, read
// over SSH, through WHM or from a backup file, as a sitemodel.Site. What
// this version does not carry (the site's other domains, grants on other
// databases, cron lines this server's jobs cannot hold) is the model's
// NotCarried, which the job shows as notes.
func cpanelSite(plan hostaccounts.MigrationPlan, source, php string, exact bool) sitemodel.Site {
	s := sitemodel.Site{Source: source, Account: plan.Username, Domain: plan.Domain, WWW: plan.WWW,
		DiskUsedMiB: plan.DiskUsedMiB, DiskLimitMiB: plan.DiskLimitMiB, DocRoot: "public_html",
		Databases: []sitemodel.Database{}, Users: []sitemodel.User{}, Cron: append([]cpsource.CronLine{}, plan.Cron...),
		PHP:     sitemodel.PHP{Source: plan.PHPSource, Version: php, Exact: exact, Settings: []sitemodel.Setting{}},
		Rules:   sitemodel.Rules{Native: plan.Tier == "native", Htaccess: plan.Htaccess, Redirects: []sitemodel.Redirect{}, Folders: []string{}, Rewrites: []string{}},
		Aliases: []string{}, NotCarried: []sitemodel.Item{}}
	dump := "ssh"
	if source == sitemodel.SourceArchive {
		dump = "archive"
	}
	for _, d := range plan.Databases {
		s.Databases = append(s.Databases, sitemodel.Database{Name: d.Name, Dump: dump})
	}
	for _, u := range plan.Users {
		s.Users = append(s.Users, sitemodel.User{Name: u.Name, HasHash: u.Hash != "", Grants: u.Grants})
	}
	if len(plan.Aliases) > 0 {
		s.Skip("domain", "The site's other domains ("+strings.Join(plan.Aliases, ", ")+") were not added; this version moves the main domain. Add them on the website's Domains and SSL page.", "")
	}
	for _, g := range plan.GrantsSkipped {
		s.Skip("database", "A database grant was not copied: "+g+".", "")
	}
	for _, c := range plan.CronSkipped {
		s.Skip("cron", "A scheduled-job line was not copied: "+c+".", "")
	}
	for _, r := range plan.TierRefusals {
		s.Skip("rule", r, "")
	}
	// The broker's plan says itself what else does not move: what a
	// backup file holds, and links the move leaves out. What it says as
	// information only, a DNS zone it keeps or the backup file does not
	// hold, the source step says itself.
	for _, item := range plan.NotCarried {
		if item.Part == "info" {
			continue
		}
		s.Skip(item.Part, item.Text, item.Where)
	}
	return s
}

// siteSource is the model's name for where a migration reads from.
func siteSource(via string) string {
	if via == hostaccounts.ViaArchive {
		return sitemodel.SourceArchive
	}
	return sitemodel.SourceCPanel
}

// sourceName names the old server, or the backup file, in the job's words.
func sourceName(m hostaccounts.Migration) string {
	if m.Via != hostaccounts.ViaArchive {
		return m.Host
	}
	panel := ""
	if m.Archive != nil {
		panel = m.Archive.Panel
	}
	return hostaccounts.ArchivePanels[panel]
}

// renamedTaken refuses a backup file's renamed database when a name it
// takes is in use here, before anything is made: in the registry, on the
// database server, or inside another account's prefix.
func (j *run) renamedTaken(ctx context.Context, w *hostaccounts.ArchiveWordPress, account string) *stepError {
	accounts, err := j.runner.accounts.List(ctx)
	if err != nil {
		return &stepError{why: "The Panel helper is not answering, so the database's new name could not be checked. Nothing was created here.", next: "Check that it is running, then move the website again.", technical: j.technical(err)}
	}
	for _, name := range []string{w.Database, w.User} {
		named := "The database " + w.Source + " would be named " + name + " here"
		switch {
		case name == w.Source:
			named = "The database " + name + " would keep its name here"
		case name != w.Database:
			named = "The user of the database " + w.Source + " would be named " + name + " here"
		}
		for _, a := range accounts {
			if a.Username != account && strings.HasPrefix(name, a.Username+"_") {
				return &stepError{why: named + ", which belongs under the account " + a.Username + ". Nothing was created here.", next: "Move this website by hand: import the backup's dump into a database of another name, and put that name in wp-config.php."}
			}
		}
		taken, err := j.nameTaken(ctx, name)
		if err != nil {
			return &stepError{why: "The database server did not answer, so the database's new name could not be checked. Nothing was created here.", next: "Check that MariaDB is running, then move the website again.", technical: j.technical(err)}
		}
		if taken {
			return &stepError{why: named + ", and a database or database user of that name is on this server already. Nothing was created here.", next: "Remove it on the Databases page of the website that has it, if nothing uses it, then move this website again."}
		}
	}
	return nil
}

// archiveStepTitles are the steps whose words differ for a move from a
// backup file: the source is the file, and the last step deletes it.
var archiveStepTitles = map[string]string{
	StepSource: "Read the website from the backup file",
	StepKey:    "Delete the uploaded backup file",
}

// retitle gives a backup file's move its own step titles.
func retitle(job *Job) {
	for i, s := range job.Steps {
		if title, ok := archiveStepTitles[s.Name]; ok {
			job.Steps[i].Title = title
		}
	}
}
