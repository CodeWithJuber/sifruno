package sitebackups

import (
	"errors"
	"strings"

	"sifruno/internal/hostaccounts"
)

// registryError is a failure to read the site's databases from dbhost's
// registry.
type registryError struct{ err error }

func (e *registryError) Error() string { return "database registry: " + e.err.Error() }
func (e *registryError) Unwrap() error { return e.err }

// Explain turns a failed backup, restore, drill or prune into a message that
// says what happened, why and what to do next, with the step and the
// broker's own words for "Technical details". kind is backup, restore,
// drill, prune, list, open (opening backups made with a saved password),
// old (the storage's backups of websites that are not here), lock (the
// check of add-only storage), or server (a copy of the server's own
// settings). AddOnly may follow it (lock.go). A list's message is the
// reason a website's Backups tab shows to its customer as well as to an
// admin (ExplainList); that tab shows a failed backup or restore in
// JobFailure's words, made from the step and detail given here.
func Explain(err error, kind string) (message, step, detail string) {
	asked := kind
	kind = strings.TrimSuffix(kind, AddOnly)
	if kind == "list" {
		return explainList(err)
	}
	if (kind == "open" || kind == "old" || kind == "lock") && errors.Is(err, hostaccounts.ErrNotFound) {
		// Neither names a website: the account service has no such request.
		what := "open old backups, so nothing changed"
		switch kind {
		case "old":
			what = "list old websites, so none can be restored yet"
		case "lock":
			what = "check whether the backups are locked, so it is not known"
		}
		return "The Panel helper cannot " + what + ". It may be older than the panel: run the installer again, then try again.", "", "account service: " + err.Error()
	}
	var failed *hostaccounts.BackupError
	var registry *registryError
	switch {
	case errors.As(err, &failed):
		return stepMessage(failed.Step, failed.Detail, asked), failed.Step, failed.Detail
	case kind == "server" && (errors.Is(err, hostaccounts.ErrConflict) || errors.Is(err, hostaccounts.ErrInvalid) || errors.Is(err, hostaccounts.ErrNotFound)):
		return "The Panel helper refused to copy the server's own settings, so nothing was copied. It may be older than the panel: run the installer again, then try again.", "", "account service: " + err.Error()
	case errors.As(err, &registry):
		return "The panel could not read this site's databases from its registry, so nothing was backed up. Check that MariaDB is running, then try again.", "registry", technical(registry.err.Error())
	case errors.Is(err, hostaccounts.ErrConflict):
		return "The site was busy with another change, or its folders were changed, so the Panel helper refused and nothing changed. Try again in a few minutes.", "", "account service: " + err.Error()
	case errors.Is(err, hostaccounts.ErrInvalid):
		return "The Panel helper refused the request as invalid, so nothing changed. Reload the page and try again.", "", "account service: " + err.Error()
	case errors.Is(err, hostaccounts.ErrNotFound):
		return "The site's hosting account was not found, so nothing changed. It may have been deleted: reload the page to see the websites as they are now.", "", "account service: " + err.Error()
	case errors.Is(err, hostaccounts.ErrBusy):
		return "The server was busy with other work and did not get to this in time, so nothing changed. Try again in a few minutes.", "", "account service: " + err.Error()
	case errors.Is(err, hostaccounts.ErrRecovery):
		return "The Panel helper has an unfinished change and refuses every other change until someone has checked it. Nothing changed. Check its log (journalctl -u sifruno-broker), put it right, then try again.", "", "account service: " + err.Error()
	case errors.Is(err, hostaccounts.ErrUnavailable):
		return "The Panel helper could not run the backup tools, so nothing changed. restic, ssh or the MariaDB tools may be missing, or restic is not the version the panel was built for. Run the installer again, then try again.", "", "account service: " + err.Error()
	default:
		return "The Panel helper did not answer, so the panel cannot tell how this ended. Reload the page to see the backups as they are now.", "", technical(err.Error())
	}
}

// ExplainList says why a website's backups could not be listed. reason is
// read first by the website's customer as well as by an admin, so it says
// what happened in plain words that are true for both, and no step: the
// panel adds the step that fits its reader. details holds what reason
// leaves out, for Technical details: the step, the admin's step and the
// internal names, then the broker's own words.
func ExplainList(err error) (reason, details string) {
	reason, step, details := explainList(err)
	if step != "" {
		details = strings.TrimSpace("step: " + step + "\n" + details)
	}
	return reason, details
}

// The admin's steps and the internal names that a website's Backups page
// keeps under Technical details, for a list and for a finished job alike.
const (
	adminSetUpStorage = "set up backup storage under Backups, then try again"
	adminConnect      = "check the storage server's address, user and host key under Backups, and that this server's backup key is installed for that user (on storage this server can only add to, with the line Backups shows)"
	adminPassword     = "the storage folder holds a restic repository this server's password does not open: choose an empty folder under Backups, or the folder this server's own backups are in"
	adminRepository   = "restic could not open the repository in the storage folder; restic's message:"
	adminFreeSpace    = "free up disk space on the server, then try again"
	adminSnapshots    = "try again; if it keeps failing, check the storage server"
	adminStepFailed   = "the Panel helper's backup step failed"
	adminMariaDB      = "check that MariaDB is running"
	adminInvalid      = "the panel and the Panel helper may be different versions"
	adminRecovery     = "it refuses changes until it is checked: check its log (journalctl -u sifruno-broker), put it right, then try again"
	adminUnavailable  = "restic, ssh or the MariaDB tools may be missing, or restic is not the version the panel was built for: run the installer again, then try again"
)

// lines joins the parts that are not empty, one to a line.
func lines(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, "\n")
}

// human is whether the broker's words for a step are a sentence written
// for a person, not a program's output.
func human(detail string) bool {
	return strings.HasPrefix(detail, "The ") || strings.HasPrefix(detail, "That ") || strings.HasPrefix(detail, "This ")
}

// unrestored is whether the broker refused a database's views, triggers,
// routines and events before it changed anything, which it says itself.
func unrestored(detail string) bool {
	return human(detail) && strings.Contains(detail, "so nothing was restored.")
}

// explainList is ExplainList as Explain answers it: the reason, the step,
// and the admin's step with the internal names and the broker's words.
func explainList(err error) (reason, step, detail string) {
	const cannot = ", so the backups cannot be listed."
	var failed *hostaccounts.BackupError
	var registry *registryError
	switch {
	case errors.As(err, &failed):
		said := technical(failed.Detail)
		switch failed.Step {
		case "target":
			return "Backup storage is not set up" + cannot, failed.Step, lines(adminSetUpStorage, said)
		case "connect":
			return "The backup storage server could not be reached" + cannot, failed.Step, lines(adminConnect, said)
		case "password":
			return "The backups in the backup storage were made with another password, so this server cannot read them.", failed.Step, lines(adminPassword, said)
		case "repository":
			return "The backup storage server answered, but the backups there could not be opened" + cannot, failed.Step, lines(adminRepository, said)
		case "space":
			return "There is not enough free disk space on this server" + cannot, failed.Step, lines(adminFreeSpace, said)
		case "snapshot":
			return "The list of backups could not be read from the backup storage server.", failed.Step, lines(adminSnapshots, said)
		}
		return "A backup step failed" + cannot, failed.Step, lines(adminStepFailed, said)
	case errors.As(err, &registry):
		return "The panel could not read this website's databases" + cannot, "registry", lines(adminMariaDB, technical(registry.Error()))
	case errors.Is(err, hostaccounts.ErrConflict):
		return "This website was busy with another change" + cannot, "", "account service: " + technical(err.Error())
	case errors.Is(err, hostaccounts.ErrInvalid):
		return "The server refused the request as invalid" + cannot, "", lines("account service: "+technical(err.Error()), adminInvalid)
	case errors.Is(err, hostaccounts.ErrNotFound):
		return "This website's hosting account was not found, so its backups cannot be listed. It may have been deleted.", "", "account service: " + technical(err.Error())
	case errors.Is(err, hostaccounts.ErrBusy):
		return "The server was busy with other work and did not get to this in time" + cannot, "", "account service: " + technical(err.Error())
	case errors.Is(err, hostaccounts.ErrRecovery):
		return "This website's hosting account has an unfinished change that must be checked first" + cannot, "", lines("account service: "+technical(err.Error()), adminRecovery)
	case errors.Is(err, hostaccounts.ErrUnavailable):
		return "The server's backup tools could not run" + cannot, "", lines("account service: "+technical(err.Error()), adminUnavailable)
	default:
		return "The server did not answer" + cannot, "", technical(err.Error())
	}
}

// JobFailure is a failed backup or restore as a website's Backups page and
// its activity show it, made from what the job's record keeps: its kind,
// and the step and detail Explain gave when the job ended. The website's
// customer reads it as well as an admin, so reason says what happened and
// why in plain words that are true for both, and names no step: the panel
// adds the step that fits its reader. details holds what reason leaves
// out, for Technical details: the admin's step and the internal names,
// then the broker's own words. The step itself stays in the record's step.
//
// The record keeps Explain's message, the admin's words, which the job's
// start and the Backup storage page answer with.
func JobFailure(kind, step, detail string) (reason, details string) {
	return jobFailure(recorded(step, detail), kind)
}

// WebsiteResult is a finished job as a website's Backups page shows it: a
// failed backup or restore with JobFailure's reason and details, and so a
// WordPress update whose backup failed; anything else as it is. An update's
// own failure is already in words for both readers (explainUpdate). r itself
// is not changed.
func WebsiteResult(r *BackupResult) *BackupResult {
	if r == nil || r.Status != "failed" {
		return r
	}
	out := *r
	switch r.Kind {
	case "backup", "restore":
	case "update":
		// An update has the backup made before it from the moment there is one.
		if r.Snapshot != "" {
			return r
		}
		out.Message, out.Detail = JobFailure("backup", r.Step, r.Detail)
		out.Message = beforeUpdateFailed + out.Message
		return &out
	default:
		return r
	}
	if r.BeforeFailed {
		// The failure is the backup's before the restore, not the restore's.
		out.Message, out.Detail = JobFailure("backup", r.Step, r.Detail)
		out.Message = beforeRestoreFailed + out.Message
		return &out
	}
	out.Message, out.Detail = JobFailure(r.Kind, r.Step, r.Detail)
	if words := itemStopped(r); words != "" {
		out.Message = words
	}
	return &out
}

// A website that putting its test copy live left closed is not backed up: put
// back, such a backup would close it again.
const (
	websiteIsClosed = "This website is closed to visitors, because putting its test copy live stopped before it was finished, and it can have parts of both now"
	putItBackFirst  = "Put the website back first, on its own page."
)

// mayBeFull is the usual reason a copy into a website stops part way. The
// program's own words are under Technical details.
const mayBeFull = "The website may be out of disk space."

// itemStopped says how one file or folder is left when copying it into the
// website stopped part way, for the website's customer as well as an admin;
// "" for any other result. A copy beside it is removed again
// (hostaccounts, store_backup_files.go). In its old place it was copied over
// what was there, and the backup made just before has that whole.
func itemStopped(r *BackupResult) string {
	if r.What != "item" || r.Step != "copy" || human(r.Detail) {
		return ""
	}
	name, why := r.Path[strings.LastIndex(r.Path, "/")+1:], mayBeFull
	if strings.Contains(r.Detail, "Permission denied") {
		why = "The access rights of a file or folder there do not let the website change it."
	}
	if r.CopyAs != "" {
		stopped := "Restoring " + name + " as a copy stopped part way"
		if _, left, ok := strings.Cut(r.Detail, hostaccounts.CopyLeft); ok {
			hidden, _, _ := strings.Cut(left, " ")
			return stopped + ". " + why + " The part that was copied could not be removed: it is in the same folder as " + hidden + ". Delete it under Files."
		}
		return stopped + ", so there is no copy, and the website is as it was. " + why
	}
	words := "Putting " + name + " back stopped part way, so what the website has there now may be incomplete. " + why
	if r.Before != "" {
		words += " The backup made just before this restore has it as it was."
	}
	return words
}

// recordedError is the account service's error as a job's record keeps it:
// its words, and the known error they name.
type recordedError struct {
	words string
	known error
}

func (e *recordedError) Error() string { return e.words }
func (e *recordedError) Unwrap() error { return e.known }

// recorded is the error a finished job's record stands for. Explain keeps
// a broker step's own words as they are, the registry's error under the
// step "registry", the account service's error after "account service: ",
// and any other error's text. A broker failure without a step reads as an
// error the panel cannot place; the broker always names its step.
func recorded(step, detail string) error {
	switch step {
	case "":
		if words, ok := strings.CutPrefix(detail, "account service: "); ok {
			for _, known := range []error{hostaccounts.ErrConflict, hostaccounts.ErrInvalid, hostaccounts.ErrNotFound, hostaccounts.ErrRecovery, hostaccounts.ErrUnavailable} {
				if strings.Contains(words, known.Error()) {
					return &recordedError{words: words, known: known}
				}
			}
		}
		return errors.New(detail)
	case "registry":
		return &registryError{errors.New(detail)}
	}
	return &hostaccounts.BackupError{Step: step, Detail: detail}
}

// jobFailure is JobFailure from the error itself.
func jobFailure(err error, kind string) (reason, details string) {
	noun := "backup"
	done := "nothing was backed up"
	if kind == "restore" {
		noun, done = "restore", "the website was not changed"
	}
	end := ", so " + done + "."
	service := func() string { return "account service: " + technical(err.Error()) }
	var failed *hostaccounts.BackupError
	var registry *registryError
	switch {
	case errors.As(err, &failed):
		said := technical(failed.Detail)
		switch failed.Step {
		case "target":
			return "Backup storage is not set up" + end, lines(adminSetUpStorage, said)
		case "connect":
			return "The backup storage server could not be reached" + end, lines(adminConnect, said)
		case "password":
			return "The backups in the backup storage were made with another password, so this server cannot read them and " + done + ".", lines(adminPassword, said)
		case "repository":
			return "The backup storage server answered, but the backups there could not be opened" + end, lines(adminRepository, said)
		case "space":
			return "There is not enough free disk space on this server" + end, lines(adminFreeSpace, said)
		case "database":
			// The broker's own sentence names the database and what to do.
			switch {
			case !human(failed.Detail):
				return "The database server did not answer" + end, lines(adminMariaDB+", then try again", said)
			case kind == "restore":
				return "One of the backup's databases could not be restored into this website" + end, said
			}
			return "One of this website's databases could not be copied into the backup" + end, said
		case "dump":
			if human(failed.Detail) {
				return "One of this website's databases is larger than a backup can take" + end, said
			}
			return "One of this website's databases could not be copied into the backup" + end, lines("MariaDB could not dump the database: "+adminMariaDB+", then try again", said)
		case "backup":
			return "The backup could not be written to the backup storage, so no new backup was made.", lines("restic could not finish the backup: the storage server may be full or out of reach; restic's message:", said)
		case "snapshot":
			if strings.HasPrefix(failed.Detail, "That ") {
				// The broker's own sentence: what the backup does not have,
				// and then what to do, if it says.
				what, next, _ := strings.Cut(strings.ReplaceAll(said, "this site's", "this website's"), ". ")
				return strings.TrimSpace(strings.TrimSuffix(what, ".") + end + " " + next), said
			}
			if human(failed.Detail) {
				return "The chosen backup cannot be used for this " + noun + end, said
			}
			return "The list of backups could not be read from the backup storage server" + end, lines(adminSnapshots, said)
		case "restore":
			return "The backup's files could not be read from the backup storage" + end, lines("restic could not restore the backup into the staging folder; restic's message:", said)
		case "copy":
			if human(failed.Detail) {
				return "The files were restored, but their access rights could not all be set as they should be.", said
			}
			return "Copying the backup's files into this website stopped partway, so some files may already be restored. " + mayBeFull, lines("fix the cause, then restore the files again", said)
		case "place":
			// The broker's own sentences: what is in the way, and what to do.
			return failed.Detail, ""
		case "import":
			return "The database could not be loaded from the backup, so it may be partly restored.", lines("fix the cause, then restore the database again", said)
		case "objects":
			if unrestored(failed.Detail) {
				return "One of the backup's databases could not be restored into this website" + end, said
			}
			return "The database's tables were restored, but not all of its views, triggers, routines and events.", lines("fix the cause, then restore the database again, or make them by hand", said)
		case "config":
			return "The files and databases were restored, but the website cannot sign in to its database yet, because the password in its settings is not the one set here.", said
		case "wait":
			return "Other backups or restores ran on this server all the time and this one never had its turn" + end + " Try again when they have ended.", said
		case "closed":
			return websiteIsClosed + end + " " + putItBackFirst, said
		}
		return "A " + noun + " step failed" + end, lines(adminStepFailed, said)
	case errors.As(err, &registry):
		return "The panel could not read this website's list of databases" + end, lines(adminMariaDB, technical(registry.Error()))
	case errors.Is(err, hostaccounts.ErrConflict):
		return "This website was busy with another change" + end, lines(service(), "the hosting account was busy with another change, or its folders were changed: try again in a few minutes")
	case errors.Is(err, hostaccounts.ErrInvalid):
		return "The server refused the " + noun + " as invalid" + end, lines(service(), adminInvalid)
	case errors.Is(err, hostaccounts.ErrNotFound):
		return "This website's hosting account was not found" + end + " It may have been deleted.", service()
	case errors.Is(err, hostaccounts.ErrBusy):
		return "The server was busy with other work and did not get to this in time" + end, lines(service(), "other work held the hosting accounts for longer than this request could wait: try again in a few minutes")
	case errors.Is(err, hostaccounts.ErrRecovery):
		return "This website's hosting account has an unfinished change that must be checked first" + end, lines(service(), adminRecovery)
	case errors.Is(err, hostaccounts.ErrUnavailable):
		return "The server's backup tools could not run" + end, lines(service(), adminUnavailable)
	default:
		return "The server did not answer, so the panel cannot tell how the " + noun + " ended.", technical(err.Error())
	}
}

// notDone is what a failed kind did not do.
func notDone(kind string) string {
	if done := map[string]string{"backup": "nothing was backed up", "restore": "the site was not changed", "drill": "the drill could not finish", "prune": "no old backups were removed", "list": "the backups cannot be listed", "old": "the old websites cannot be listed", "server": "nothing was copied"}[kind]; done != "" {
		return done
	}
	return "nothing changed"
}

func stepMessage(step, detail, kind string) string {
	if message, ok := addOnlyStep(step, detail, kind); ok {
		return message
	}
	kind = strings.TrimSuffix(kind, AddOnly)
	done := notDone(kind)
	person := human(detail)
	if kind == "open" {
		switch step {
		case "connect":
			return "The panel could not reach the backup storage server, so nothing changed. Check its address, user and host key, and that this server's backup key, not the old server's, is installed for that user, then try again."
		case "password":
			return "The password you gave does not open the backups in that folder, so nothing changed. Check that you copied all of it, and that it is the one saved for that folder, then try again."
		case "repository":
			return "There are no backups in that folder that the panel can open, so nothing changed. Check the folder: it is the one the old server kept its backups in."
		case "in_use":
			return detail + " Nothing changed."
		}
	}
	switch step {
	case "target":
		return "Backup storage is not set up, so " + done + ". Set it up under Backups, then try again."
	case "connect":
		return "The panel could not reach the backup storage server, so " + done + ". Check its address, user and host key, and that this server's backup key is installed for that user, then try again."
	case "password":
		return "That storage folder already holds backups made with another password, so this server cannot use it. Choose an empty folder, or the folder this server's own backups are in."
	case "repository":
		return "The storage server answered, but the backup repository there could not be opened, so " + done + ". Open Technical details for restic's message."
	case "database":
		// What happened first: the broker's words end with what to do.
		if person {
			return strings.ToUpper(done[:1]) + done[1:] + ". " + detail
		}
		return "MariaDB did not answer the check of this site's databases, so " + done + ". Check that MariaDB is running, then try again."
	case "space":
		if person {
			return "There is not enough free disk space on this server, so " + done + ". " + detail
		}
		return "There is not enough free disk space on this server, so " + done + ". Free up disk space on the server, then try again."
	case "dump":
		return "MariaDB could not dump this site's database, so nothing was backed up. Check that MariaDB is running, then try again."
	case "state":
		return "The panel's own settings could not be read for the copy, so nothing was copied. Open Technical details for what stopped it, then try again."
	case "backup":
		return "restic could not finish the backup, so no new backup was made. The storage server may be full or out of reach. Open Technical details for restic's message."
	case "snapshot":
		if person {
			return detail
		}
		return "The list of backups could not be read from the storage server, so " + done + ". Try again; if it keeps failing, check the storage server."
	case "restore":
		if kind == "drill" {
			return "The drill could not restore the latest backup. The backup may be damaged or out of reach. Make a new backup and run the drill again; open Technical details for restic's message."
		}
		return "restic could not restore the backup into the staging folder, so the site was not changed. Open Technical details for restic's message, then try again."
	case "copy":
		return "The backup was restored to a staging folder, but copying the files into the site stopped partway, so some files may already be restored. " + mayBeFull + " Open Technical details, fix the cause, then restore the files again."
	case "place":
		return detail
	case "import":
		return "The database could not be loaded from the backup, so it may be partly restored. Open Technical details, fix the cause, then restore the database again."
	case "objects":
		if unrestored(detail) {
			return detail
		}
		return "The database's tables were restored, but not all of its views, triggers, routines and events. Open Technical details for what stopped it. Fix the cause and restore the database again, or make them by hand."
	case "config":
		return detail
	case "compare":
		return "The drill restored the latest backup, but it did not match the backup's own file list, so the backup may be damaged. Make a new backup now and run the drill again."
	case "check":
		return "restic found a problem in the stored backup data. Make a new backup and run the drill again; if it fails again, check the storage server's disk."
	case "wait":
		return "Other backups or restores ran on this server all the time and this one never had its turn, so " + done + ". Try again when they have ended."
	case "closed":
		return websiteIsClosed + ", so " + done + ". " + putItBackFirst
	case "prune":
		return "restic could not remove old backups. New backups still run. Open Technical details for restic's message."
	}
	return "A backup step failed, so " + done + ". Open Technical details for what the Panel helper said."
}

// technical keeps an error's text short and printable for "Technical
// details".
func technical(s string) string {
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s) && len(b) < 512; i++ {
		if c := s[i]; c >= 0x20 && c < 0x7f {
			b = append(b, c)
		}
	}
	return string(b)
}
