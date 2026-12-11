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
// drill, prune or list. A list's message is the reason a website's Backups
// tab shows to its customer as well as to an admin (ExplainList).
func Explain(err error, kind string) (message, step, detail string) {
	if kind == "list" {
		return explainList(err)
	}
	var failed *hostaccounts.BackupError
	var registry *registryError
	switch {
	case errors.As(err, &failed):
		return stepMessage(failed.Step, failed.Detail, kind), failed.Step, failed.Detail
	case errors.As(err, &registry):
		return "The panel could not read this site's databases from its registry, so nothing was backed up. Check that MariaDB is running, then try again.", "registry", technical(registry.err.Error())
	case errors.Is(err, hostaccounts.ErrConflict):
		return "The site was busy with another change, or its folders were changed, so the account service refused and nothing changed. Try again in a few minutes.", "", "account service: " + err.Error()
	case errors.Is(err, hostaccounts.ErrInvalid):
		return "The account service refused the request as invalid, so nothing changed. Reload the page and try again.", "", "account service: " + err.Error()
	case errors.Is(err, hostaccounts.ErrNotFound):
		return "The site's hosting account was not found, so nothing changed. It may have been deleted: reload the page to see the websites as they are now.", "", "account service: " + err.Error()
	case errors.Is(err, hostaccounts.ErrRecovery):
		return "The account service has an unfinished change and refuses every other change until someone has checked it. Nothing changed. Check its log (journalctl -u sifruno-broker), put it right, then try again.", "", "account service: " + err.Error()
	case errors.Is(err, hostaccounts.ErrUnavailable):
		return "The account service could not run the backup tools, so nothing changed. restic, ssh or the MariaDB tools may be missing, or restic is not the version the panel was built for. Run the installer again, then try again.", "", "account service: " + err.Error()
	default:
		return "The account service did not answer, so the panel cannot tell how this ended. Reload the page to see the backups as they are now.", "", technical(err.Error())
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

// explainList is ExplainList as Explain answers it: the reason, the step,
// and the admin's step with the internal names and the broker's words.
func explainList(err error) (reason, step, detail string) {
	const cannot = ", so the backups cannot be listed."
	lines := func(parts ...string) string {
		kept := make([]string, 0, len(parts))
		for _, p := range parts {
			if p != "" {
				kept = append(kept, p)
			}
		}
		return strings.Join(kept, "\n")
	}
	var failed *hostaccounts.BackupError
	var registry *registryError
	switch {
	case errors.As(err, &failed):
		said := technical(failed.Detail)
		switch failed.Step {
		case "target":
			return "Backup storage is not set up" + cannot, failed.Step, lines("set up backup storage under Backups, then try again", said)
		case "connect":
			return "The backup storage server could not be reached" + cannot, failed.Step, lines("check the storage server's address, user and host key under Backups, and that this server's backup key is installed for that user", said)
		case "password":
			return "The backups in the backup storage were made with another password, so this server cannot read them.", failed.Step, lines("the storage folder holds a restic repository this server's password does not open: choose an empty folder under Backups, or the folder this server's own backups are in", said)
		case "repository":
			return "The backup storage server answered, but the backups there could not be opened" + cannot, failed.Step, lines("restic could not open the repository in the storage folder; restic's message:", said)
		case "space":
			return "There is not enough free disk space on this server" + cannot, failed.Step, lines("free up disk space on the server, then try again", said)
		case "snapshot":
			return "The list of backups could not be read from the backup storage server.", failed.Step, lines("try again; if it keeps failing, check the storage server", said)
		}
		return "A backup step failed" + cannot, failed.Step, lines("the account service's backup step failed", said)
	case errors.As(err, &registry):
		return "The panel could not read this website's databases" + cannot, "registry", lines("check that MariaDB is running", technical(registry.Error()))
	case errors.Is(err, hostaccounts.ErrConflict):
		return "This website was busy with another change" + cannot, "", "account service: " + technical(err.Error())
	case errors.Is(err, hostaccounts.ErrInvalid):
		return "The server refused the request as invalid" + cannot, "", lines("account service: "+technical(err.Error()), "the panel and the account service may be different versions")
	case errors.Is(err, hostaccounts.ErrNotFound):
		return "This website's hosting account was not found, so its backups cannot be listed. It may have been deleted.", "", "account service: " + technical(err.Error())
	case errors.Is(err, hostaccounts.ErrRecovery):
		return "This website's hosting account has an unfinished change that must be checked first" + cannot, "", lines("account service: "+technical(err.Error()), "it refuses changes until it is checked: check its log (journalctl -u sifruno-broker), put it right, then try again")
	case errors.Is(err, hostaccounts.ErrUnavailable):
		return "The server's backup tools could not run" + cannot, "", lines("account service: "+technical(err.Error()), "restic, ssh or the MariaDB tools may be missing, or restic is not the version the panel was built for: run the installer again, then try again")
	default:
		return "The server did not answer" + cannot, "", technical(err.Error())
	}
}

func stepMessage(step, detail, kind string) string {
	done := map[string]string{"backup": "nothing was backed up", "restore": "the site was not changed", "drill": "the drill could not finish", "prune": "no old backups were removed", "list": "the backups cannot be listed"}[kind]
	if done == "" {
		done = "nothing changed"
	}
	human := strings.HasPrefix(detail, "The ") || strings.HasPrefix(detail, "That ") || strings.HasPrefix(detail, "This ")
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
		if human {
			return strings.ToUpper(done[:1]) + done[1:] + ". " + detail
		}
		return "MariaDB did not answer the check of this site's databases, so " + done + ". Check that MariaDB is running, then try again."
	case "space":
		if human {
			return "There is not enough free disk space on this server, so " + done + ". " + detail
		}
		return "There is not enough free disk space on this server, so " + done + ". Free up disk space on the server, then try again."
	case "dump":
		return "MariaDB could not dump this site's database, so nothing was backed up. Check that MariaDB is running, then try again."
	case "backup":
		return "restic could not finish the backup, so no new backup was made. The storage server may be full or out of reach. Open Technical details for restic's message."
	case "snapshot":
		if human {
			return detail
		}
		return "The list of backups could not be read from the storage server, so " + done + ". Try again; if it keeps failing, check the storage server."
	case "restore":
		if kind == "drill" {
			return "The drill could not restore the latest backup. The backup may be damaged or out of reach. Make a new backup and run the drill again; open Technical details for restic's message."
		}
		return "restic could not restore the backup into the staging folder, so the site was not changed. Open Technical details for restic's message, then try again."
	case "copy":
		return "The backup was restored to a staging folder, but copying the files into the site stopped partway, so some files may already be restored. Open Technical details, fix the cause, then restore the files again."
	case "import":
		return "The database could not be loaded from the backup, so it may be partly restored. Open Technical details, fix the cause, then restore the database again."
	case "compare":
		return "The drill restored the latest backup, but it did not match the backup's own file list, so the backup may be damaged. Make a new backup now and run the drill again."
	case "check":
		return "restic found a problem in the stored backup data. Make a new backup and run the drill again; if it fails again, check the storage server's disk."
	case "prune":
		return "restic could not remove old backups. New backups still run. Open Technical details for restic's message."
	}
	return "A backup step failed, so " + done + ". Open Technical details for what the account service said."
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
