// Command brokerdrive calls the root account broker the way the panel does:
// as the controller user, over the broker's Unix socket, through the same
// client library. The dev VM proofs use it so they exercise the real broker
// operations without needing the panel's HTTP API and session in front.
//
// It prints the broker's JSON answer and exits 0, or prints the error class
// and exits 1. It is a proof tool, not a product command.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"strings"
	"time"

	"sifruno/internal/acme"
	"sifruno/internal/hostaccounts"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	global := flag.NewFlagSet("brokerdrive", flag.ContinueOnError)
	global.SetOutput(stderr)
	socket := global.String("socket", "", "Absolute path of the broker's Unix socket")
	actor := global.String("actor", "devvm proof", "Actor recorded in the broker journal")
	if global.Parse(args) != nil || *socket == "" || global.NArg() == 0 {
		fmt.Fprintln(stderr, "usage: brokerdrive --socket PATH [--actor NAME] capability|list|create|state|plan|ssh-keys|show-keys|web|temporary-https|certificate|domains|show-domains|secure|wordpress|public-html|delete|abandon-create|finish-delete|cron|set-cron|cron-run|log|usage|usage-all|backup-status|backup-target|backup-password|backup-password-saved|backup|backups|backup-open|backup-lock-check|old-websites|restore-old|server-copy|restore|drill|prune|files-list|files-read|files-write|files-upload|files-download|files-mkdir|files-rename|files-delete|files-trash|files-trash-list|files-trash-restore|files-trash-purge|files-trash-empty|files-mode|files-extract|files-compress|files-copy|dns-show|dns-enable|dns-set|dns-nameservers|dns-sign|dns-unsign|dns-disable|email-show|email-enable|email-allowance|email-disable|mailbox-create|mailbox-password|mailbox-quota|mailbox-delete|forwarder-create|forwarder-change|forwarder-delete|catch-all|mailbox-settings|mailbox-reply|mailbox-spam|mail-certificate-show|mail-certificate [flags]")
		return 2
	}
	service := hostaccounts.NewClient(*socket)
	// A WordPress install downloads WordPress and takes minutes; a web
	// change, a certificate and a delete rewrite the web server's config,
	// which the broker allows up to four minutes on a busy host.
	timeout := 60 * time.Second
	switch global.Arg(0) {
	case "wordpress", "secure":
		// A certificate is asked for, validated and installed: the issue
		// alone may take three minutes, the install six.
		timeout = 12 * time.Minute
	case "create", "web", "temporary-https", "certificate", "domains", "delete", "abandon-create", "finish-delete", "state", "plan", "backup-target", "backup-open", "backup-lock-check", "backups", "old-websites":
		// A state change of a live site re-applies the site list too, and
		// so does a plan change of its limits. A create writes the slice
		// limits and may reload systemd first. An abandon of a create and a
		// finish of a delete run userdel and groupdel on the broker's
		// four-minute limit.
		timeout = 6 * time.Minute
	case "backup", "restore", "restore-old", "server-copy", "drill", "prune":
		timeout = 125 * time.Minute
	case "files-list", "files-read", "files-write", "files-mkdir", "files-rename", "files-delete", "files-mode", "files-trash", "files-trash-list", "files-trash-restore", "files-trash-purge", "files-trash-empty":
		timeout = 3 * time.Minute
	case "files-upload", "files-download", "files-extract", "files-compress", "files-copy":
		timeout = 16 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	command := flag.NewFlagSet(global.Arg(0), flag.ContinueOnError)
	command.SetOutput(stderr)
	id := command.String("id", "", "Account ID")
	revision := command.Uint64("revision", 0, "Expected account revision")
	reason := command.String("reason", "Dev VM proof", "Reason recorded in the broker journal")
	username := command.String("username", "", "Account username (create)")
	domain := command.String("domain", "", "Account domain (create)")
	state := command.String("state", "", "active or suspended (state)")
	plan := command.String("plan", "default", "Plan name (plan)")
	processes := command.Int("processes", 0, "Process limit of the account; with --memory-mib and --cpu-percent, or none to keep the limits (plan)")
	memoryMiB := command.Int("memory-mib", 0, "Memory limit of the account in MiB (plan)")
	cpuPercent := command.Int("cpu-percent", 0, "CPU limit of the account, 100 is one CPU (plan)")
	serial := command.Uint("serial", 0, "The zone serial the change was made against (dns-set, dns-nameservers, dns-sign, dns-unsign, dns-disable)")
	recordName := command.String("name", "", "Record name inside the zone, @ for the domain itself (dns-set)")
	recordType := command.String("type", "", "Record type (dns-set)")
	recordTTL := command.Uint("ttl", 0, "Record TTL in seconds, 0 for the default (dns-set)")
	address := command.String("address", "", "The server's public IPv4 address (dns-enable, dns-nameservers, dns-set with --customer)")
	customer := command.Bool("customer", false, "The change is a customer's, which keeps to what the host does not keep (dns-set)")
	var nameservers, panelHosts, values multiFlag
	command.Var(&nameservers, "ns", "Name server of the server (dns-enable, dns-nameservers, dns-set with --customer); give two")
	command.Var(&panelHosts, "panel-host", "The panel's own name inside the zone (dns-enable, dns-set with --customer); repeat for several")
	command.Var(&values, "value", "Record value (dns-set); repeat for several, omit all to remove the set")
	mailbox := command.String("mailbox", "", "Mailbox or forwarder name, the part before the @ (mailbox-*, forwarder-*, catch-all; there none turns it off)")
	var forwardTo multiFlag
	command.Var(&forwardTo, "forward-to", "Whole address a forwarder passes its mail on to (forwarder-create, forwarder-change); repeat for several")
	emailVersion := command.String("email-version", "", "Email version the change is for, as email-show said (mailbox-delete, forwarder-change, forwarder-delete, catch-all), or the mailbox's own, as mailbox-settings said (mailbox-reply, mailbox-spam); the one of now without it")
	allowanceMiB := command.Uint("allowance-mib", 0, "Space for all of the website's mailboxes in MiB (email-enable, email-allowance)")
	replyOn := command.Bool("reply-on", false, "Turn the automatic reply on, with its subject, text and days; without it off (mailbox-reply)")
	replySubject := command.String("subject", "", "The automatic reply's subject (mailbox-reply)")
	replyTextFile := command.String("text-file", "", "File holding the automatic reply's text (mailbox-reply)")
	firstDay := command.String("first-day", "", "The reply's first day, 2006-01-02; none without it (mailbox-reply)")
	lastDay := command.String("last-day", "", "The reply's last day, 2006-01-02; none without it (mailbox-reply)")
	spamFolder := command.String("spam-folder", hostaccounts.SpamToJunk, "Where mail that looks like spam goes, junk or inbox (mailbox-spam)")
	var never, always multiFlag
	command.Var(&never, "never", "Sender whose mail is never spam, an address or @domain (mailbox-spam); repeat for several")
	command.Var(&always, "always", "Sender whose mail always is (mailbox-spam); repeat for several")
	mailboxMiB := command.Uint("mailbox-mib", 0, "Space for one mailbox in MiB (mailbox-create, mailbox-quota)")
	ioMiB := command.Int("io-mib", 0, "Disk limit in MiB a second, for reads and for writes; 0 keeps it (plan)")
	iops := command.Int("iops", 0, "Disk limit in operations a second, for reads and for writes; 0 keeps it (plan)")
	php := command.String("php", "8.3", "PHP version for the site (web)")
	quota := command.Int("quota-mib", 0, "Disk quota in MiB (web)")
	title := command.String("title", "", "Site title (wordpress)")
	adminUser := command.String("admin-user", "", "WordPress admin username (wordpress)")
	adminEmail := command.String("admin-email", "", "WordPress admin email (wordpress)")
	https := command.Bool("https", false, "Site address uses https (wordpress)")
	dbName := command.String("db-name", "", "Database name (wordpress)")
	dbUser := command.String("db-user", "", "Database user (wordpress)")
	// Passwords come from files, so they are not in this process's arguments.
	adminPasswordFile := command.String("admin-password-file", "", "File holding the WordPress admin password (wordpress)")
	dbPasswordFile := command.String("db-password-file", "", "File holding the database password (wordpress)")
	certFile := command.String("cert-file", "", "PEM certificate chain, leaf first (certificate)")
	host := command.String("host", "", "Storage server host (backup-target)")
	port := command.Int("port", 22, "Storage server SSH port (backup-target)")
	user := command.String("user", "", "Storage server SFTP user (backup-target)")
	path := command.String("path", "", "Repository folder on the storage server (backup-target)")
	knownHostsFile := command.String("known-hosts-file", "", "ssh-keyscan output for the storage server (backup-target)")
	// The repository password is shown until it is confirmed saved; it goes
	// to this file, never to the output.
	passwordOut := command.String("password-out", "", "File (0600) that receives the repository password when it is shown (backup-target, backup-password)")
	repositoryPasswordFile := command.String("password-file", "", "File holding the saved repository password (backup-open) or a mailbox's password (mailbox-create, mailbox-password)")
	appendOnly := command.Bool("append-only", false, "Storage this server can only add to (backup-target, backup-open)")
	replace := command.Bool("replace", false, "Use this storage in place of the one set up with another password (backup-open)")
	oldID := command.String("old-id", "", "Account ID the old website had (restore-old)")
	snapshot := command.String("snapshot", "", "Snapshot ID (restore, restore-old)")
	files := command.Bool("files", false, "Restore the files (restore)")
	var databases multiFlag
	command.Var(&databases, "db", "Database to back up or restore; repeat for several (backup, restore); with restore-old OLD=NEW")
	kind := command.String("kind", "access", "access or error (log)")
	var jobs multiFlag
	command.Var(&jobs, "job", "A job as five cron fields, a space and the command (set-cron); repeat for several, omit all to remove every job. With cron-run: the saved job to run, once")
	inputFile := command.String("input-file", "", "JSON file with exactly aliases and redirects, as the broker takes them (domains)")
	acmeDirectory := command.String("acme-directory", "", "ACME directory URL (secure)")
	acmeCAFile := command.String("acme-ca-file", "", "PEM bundle trusted for the ACME server only (secure)")
	acmeTestProbeLoopback := command.Bool("acme-test-probe-loopback", false, "Let the alias probe connect to loopback addresses, for Pebble on this machine (secure)")
	acmeState := command.String("acme-state", "", "Private folder for the ACME account key (secure)")
	acmeEmail := command.String("acme-email", "", "ACME account contact (secure)")
	filePath := command.String("file-path", "", "Path in the account's home (files-*)")
	fileTo := command.String("file-to", "", "New path in the home (files-rename), the folder to unpack or copy into (files-extract, files-copy) or the new .zip (files-compress)")
	var fileNames multiFlag
	command.Var(&fileNames, "file-name", "Name in the folder at --file-path (files-compress, files-copy); repeat for several")
	item := command.String("item", "", "ID of an item of the trash, from files-trash-list (files-trash-restore, files-trash-purge)")
	fileMode := command.String("file-mode", "", "Permission bits such as 0644 (files-mode)")
	contentFile := command.String("content-file", "", "File whose text is written (files-write)")
	fileVersion := command.String("file-version", "", "Version the write expects, from files-read (files-write)")
	from := command.String("from", "", "Local file or pipe to upload (files-upload)")
	size := command.Int64("size", -1, "Bytes to upload; default the size of --from (files-upload)")
	overwrite := command.Bool("overwrite", false, "Let the upload or the archive replace a file (files-upload, files-extract)")
	to := command.String("to", "", "Local file that receives a download (files-download)")
	var keyFiles multiFlag
	command.Var(&keyFiles, "key-file", "Public key file to install (ssh-keys); repeat for several, omit all to remove access. With certificate: the PEM private key, once")
	if command.Parse(global.Args()[1:]) != nil || command.NArg() != 0 {
		return 2
	}

	var result any
	var err error
	switch global.Arg(0) {
	case "capability":
		result, err = service.Capability(ctx)
	case "list":
		result, err = service.List(ctx)
	case "create":
		result, err = service.Create(ctx, hostaccounts.CreateInput{Username: *username, Domain: *domain, Reason: *reason}, *actor)
	case "state":
		result, err = service.SetState(ctx, *id, hostaccounts.StateInput{State: *state, ExpectedRevision: *revision, Reason: *reason}, *actor)
	case "plan":
		limits := hostaccounts.AccountLimits{Processes: *processes, MemoryMiB: *memoryMiB, CPUPercent: *cpuPercent, IOMiBPerSecond: *ioMiB, IOPS: *iops}
		result, err = service.SetPlan(ctx, *id, hostaccounts.PlanInput{Plan: *plan, Limits: limits, ExpectedRevision: *revision, Reason: *reason}, *actor)
	case "delete":
		result, err = service.Delete(ctx, *id, hostaccounts.DeleteInput{ExpectedRevision: *revision, Reason: *reason}, *actor)
	case "abandon-create":
		recovery, ok := service.(hostaccounts.CreateRecoveryService)
		if !ok {
			fmt.Fprintln(stderr, "this client has no create recovery surface")
			return 1
		}
		result, err = recovery.AbandonCreate(ctx, *id, hostaccounts.AbandonCreateInput{Reason: *reason}, *actor)
	case "finish-delete":
		recovery, ok := service.(hostaccounts.DeleteRecoveryService)
		if !ok {
			fmt.Fprintln(stderr, "this client has no delete recovery surface")
			return 1
		}
		result, err = recovery.FinishDelete(ctx, *id, hostaccounts.FinishDeleteInput{Reason: *reason}, *actor)
	case "cron", "set-cron", "cron-run", "log", "usage", "usage-all":
		tools, ok := service.(hostaccounts.SiteToolsService)
		if !ok {
			fmt.Fprintln(stderr, "this client has no scheduled jobs, logs and usage surface")
			return 1
		}
		switch global.Arg(0) {
		case "cron":
			result, err = tools.Cron(ctx, *id)
		case "set-cron", "cron-run":
			input := hostaccounts.CronInput{Jobs: []hostaccounts.CronJob{}, ExpectedRevision: *revision, Reason: *reason}
			for _, job := range jobs {
				fields := strings.SplitN(job, " ", 6)
				if len(fields) != 6 {
					fmt.Fprintf(stderr, "a job needs five fields and a command: %q\n", job)
					return 2
				}
				input.Jobs = append(input.Jobs, hostaccounts.CronJob{Schedule: strings.Join(fields[:5], " "), Command: fields[5]})
			}
			if global.Arg(0) == "set-cron" {
				result, err = tools.SetCron(ctx, *id, input, *actor)
				break
			}
			now, ok := service.(hostaccounts.CronNowService)
			if !ok || len(input.Jobs) != 1 {
				fmt.Fprintln(stderr, "cron-run needs exactly one --job")
				return 2
			}
			press := make([]byte, 16)
			_, _ = rand.Read(press) // never fails
			result, err = now.RunCronNow(ctx, *id, hostaccounts.CronNowInput{Job: hostaccounts.CronJobID(input.Jobs[0]), ExpectedRevision: *revision, Request: hex.EncodeToString(press)}, *actor)
		case "log":
			result, err = tools.SiteLog(ctx, *id, *kind)
		case "usage":
			result, err = tools.SiteUsage(ctx, *id)
		case "usage-all":
			result, err = tools.UsageAll(ctx)
		}
	case "dns-show", "dns-enable", "dns-set", "dns-nameservers", "dns-sign", "dns-unsign", "dns-disable":
		zones, ok := service.(hostaccounts.DNSService)
		if !ok {
			fmt.Fprintln(stderr, "this client has no DNS surface")
			return 1
		}
		if *serial > math.MaxUint32 || *recordTTL > math.MaxUint32 {
			fmt.Fprintln(stderr, "a serial and a TTL are 32-bit numbers")
			return 2
		}
		switch global.Arg(0) {
		case "dns-show":
			result, err = zones.DNSZone(ctx, *id)
		case "dns-enable":
			result, err = zones.EnableDNS(ctx, *id, hostaccounts.EnableDNSInput{ExpectedRevision: *revision, Nameservers: nameservers, Address: *address, PanelHosts: panelHosts}, *actor)
		case "dns-set":
			result, err = zones.SetDNSRecords(ctx, *id, hostaccounts.DNSRecordsInput{ExpectedRevision: *revision, ExpectedSerial: uint32(*serial), Name: *recordName, Type: *recordType, TTL: uint32(*recordTTL), Values: values,
				Customer: *customer, PanelHosts: panelHosts, Nameservers: nameservers, Address: *address}, *actor)
		case "dns-nameservers":
			result, err = zones.SetDNSNameservers(ctx, *id, hostaccounts.DNSNameserversInput{ExpectedRevision: *revision, ExpectedSerial: uint32(*serial), Nameservers: nameservers, Address: *address}, *actor)
		case "dns-sign":
			result, err = zones.SignDNS(ctx, *id, hostaccounts.SignDNSInput{ExpectedRevision: *revision, ExpectedSerial: uint32(*serial)}, *actor)
		case "dns-unsign":
			result, err = zones.UnsignDNS(ctx, *id, hostaccounts.UnsignDNSInput{ExpectedRevision: *revision, ExpectedSerial: uint32(*serial)}, *actor)
		case "dns-disable":
			result, err = zones.DisableDNS(ctx, *id, hostaccounts.DisableDNSInput{ExpectedRevision: *revision, ExpectedSerial: uint32(*serial)}, *actor)
		}
	case "email-show", "email-enable", "email-allowance", "email-disable", "mailbox-create", "mailbox-password", "mailbox-quota", "mailbox-delete", "forwarder-create", "forwarder-change", "forwarder-delete", "catch-all", "mailbox-settings", "mailbox-reply", "mailbox-spam", "mail-certificate-show", "mail-certificate":
		if *allowanceMiB > math.MaxUint32 || *mailboxMiB > math.MaxUint32 {
			fmt.Fprintln(stderr, "the sizes are too large")
			return 2
		}
		result, err = email(ctx, service, global.Arg(0), emailOptions{id: *id, domain: *domain, mailbox: *mailbox, version: *emailVersion, revision: *revision, allowanceMB: uint32(*allowanceMiB), quotaMB: uint32(*mailboxMiB), passwordFile: *repositoryPasswordFile, certFile: *certFile, keyFiles: keyFiles, to: forwardTo, actor: *actor,
			reply: hostaccounts.AutomaticReply{On: *replyOn, Subject: *replySubject, FirstDay: *firstDay, LastDay: *lastDay}, textFile: *replyTextFile, folder: *spamFolder, never: never, always: always})
	case "public-html":
		folders, ok := service.(hostaccounts.SiteFolderService)
		if !ok {
			fmt.Fprintln(stderr, "this client has no site folder surface")
			return 1
		}
		result, err = folders.AdoptPublicHTML(ctx, *id, hostaccounts.AdoptInput{ExpectedRevision: *revision, Reason: *reason}, *actor)
	case "show-keys":
		keys, ok := service.(hostaccounts.SSHKeyService)
		if !ok {
			fmt.Fprintln(stderr, "this client has no SSH key surface")
			return 1
		}
		result, err = keys.SSHKeys(ctx, *id)
	case "ssh-keys":
		keys, ok := service.(hostaccounts.SSHKeyService)
		if !ok {
			fmt.Fprintln(stderr, "this client has no SSH key surface")
			return 1
		}
		lines := []string{}
		for _, file := range keyFiles {
			raw, readErr := os.ReadFile(file)
			if readErr != nil {
				fmt.Fprintf(stderr, "cannot read %s\n", file)
				return 1
			}
			lines = append(lines, strings.TrimSpace(string(raw)))
		}
		result, err = keys.SetSSHKeys(ctx, *id, hostaccounts.SSHKeysInput{Keys: lines, ExpectedRevision: *revision, Reason: *reason}, *actor)
	case "web":
		web, ok := service.(hostaccounts.WebService)
		if !ok {
			fmt.Fprintln(stderr, "this client has no web surface")
			return 1
		}
		result, err = web.SetWeb(ctx, *id, hostaccounts.WebInput{PHPVersion: *php, QuotaMiB: *quota, ExpectedRevision: *revision, Reason: *reason}, *actor)
	case "temporary-https":
		temporary, ok := service.(hostaccounts.TemporaryHTTPSService)
		if !ok {
			fmt.Fprintln(stderr, "this client has no temporary https surface")
			return 1
		}
		result, err = temporary.SetTemporaryHTTPS(ctx, *id, hostaccounts.TemporaryHTTPSInput{ExpectedRevision: *revision, Reason: *reason}, *actor)
	case "certificate":
		certs, ok := service.(hostaccounts.CertificateService)
		if !ok {
			fmt.Fprintln(stderr, "this client has no certificate surface")
			return 1
		}
		if *certFile == "" || len(keyFiles) != 1 {
			fmt.Fprintln(stderr, "certificate needs --cert-file and one --key-file")
			return 2
		}
		chain, readErr := os.ReadFile(*certFile)
		if readErr != nil {
			fmt.Fprintln(stderr, "read the certificate file:", readErr)
			return 2
		}
		// The key goes to the broker in the request body and is never printed.
		key, readErr := os.ReadFile(keyFiles[0])
		if readErr != nil {
			fmt.Fprintln(stderr, "read the key file:", readErr)
			return 2
		}
		result, err = certs.SetCertificate(ctx, *id, hostaccounts.CertificateInput{ExpectedRevision: *revision, CertPEM: string(chain), KeyPEM: string(key), Reason: *reason}, *actor)
	case "show-domains", "domains":
		domains, ok := service.(hostaccounts.SiteDomainsService)
		if !ok {
			fmt.Fprintln(stderr, "this client has no domains surface")
			return 1
		}
		if global.Arg(0) == "show-domains" {
			result, err = domains.SiteDomains(ctx, *id)
			break
		}
		set, readErr := readSiteDomains(*inputFile)
		if readErr != nil {
			fmt.Fprintln(stderr, "read the domains file:", readErr)
			return 2
		}
		result, err = domains.SetSiteDomains(ctx, *id, hostaccounts.SiteDomainsInput{Aliases: set.Aliases, Redirects: set.Redirects, ExpectedRevision: *revision, Reason: *reason}, *actor)
	case "secure":
		// The panel's own certificate manager, with its reachability probe,
		// against the given ACME server, installing through the broker.
		certs, ok := service.(hostaccounts.CertificateService)
		if !ok {
			fmt.Fprintln(stderr, "this client has no certificate surface")
			return 1
		}
		result, err = secure(ctx, service, certs, *id, acme.Config{Email: *acmeEmail, Directory: *acmeDirectory, CAFile: *acmeCAFile, StateDir: *acmeState, TestProbeLoopback: *acmeTestProbeLoopback}, *actor)
	case "wordpress":
		wp, ok := service.(hostaccounts.WordPressService)
		if !ok {
			fmt.Fprintln(stderr, "this client has no WordPress surface")
			return 1
		}
		adminPassword, readErr := readSecret(*adminPasswordFile)
		if readErr != nil {
			fmt.Fprintln(stderr, "read the admin password file:", readErr)
			return 2
		}
		dbPassword, readErr := readSecret(*dbPasswordFile)
		if readErr != nil {
			fmt.Fprintln(stderr, "read the database password file:", readErr)
			return 2
		}
		var installed hostaccounts.WordPressResult
		installed, err = wp.InstallWordPress(ctx, *id, hostaccounts.WordPressInput{ExpectedRevision: *revision, HTTPS: *https, Title: *title, AdminUser: *adminUser, AdminEmail: *adminEmail, AdminPassword: adminPassword, DBName: *dbName, DBUser: *dbUser, DBPassword: dbPassword}, *actor)
		var failed *hostaccounts.InstallError
		if errors.As(err, &failed) {
			fmt.Fprintf(stderr, "broker refused: WordPress %s step failed: %s\n", failed.Step, failed.Detail)
			return 1
		}
		result = installed
	case "backup-status", "backup-target", "backup-open", "backup-password", "backup-password-saved", "backup-lock-check", "backup", "backups", "old-websites", "restore", "restore-old", "server-copy", "drill", "prune":
		backups, ok := service.(hostaccounts.BackupService)
		if !ok {
			fmt.Fprintln(stderr, "this client has no backup surface")
			return 1
		}
		dbs := []string(databases)
		if dbs == nil {
			dbs = []string{}
		}
		switch global.Arg(0) {
		case "backup-status":
			result, err = backups.BackupStatus(ctx)
		case "backup-target":
			known, readErr := os.ReadFile(*knownHostsFile)
			if readErr != nil || *passwordOut == "" {
				fmt.Fprintln(stderr, "backup-target needs --known-hosts-file and --password-out")
				return 2
			}
			var saved hostaccounts.BackupTargetResult
			saved, err = backups.SetBackupTarget(ctx, hostaccounts.BackupTargetInput{Host: *host, Port: *port, User: *user, Path: *path, KnownHosts: string(known), AppendOnly: *appendOnly, Reason: *reason}, *actor)
			if err == nil && saved.Password != "" {
				if writeErr := os.WriteFile(*passwordOut, []byte(saved.Password+"\n"), 0600); writeErr != nil {
					fmt.Fprintln(stderr, "write the password file:", writeErr)
					return 1
				}
				fmt.Fprintf(stderr, "repository password shown (until it is confirmed saved): written to %s\n", *passwordOut)
				saved.Password = ""
			}
			result = saved
		case "backup-open":
			known, readErr := os.ReadFile(*knownHostsFile)
			password, passwordErr := os.ReadFile(*repositoryPasswordFile)
			if readErr != nil || passwordErr != nil {
				fmt.Fprintln(stderr, "backup-open needs --known-hosts-file and --password-file")
				return 2
			}
			result, err = backups.OpenBackupTarget(ctx, hostaccounts.BackupOpenInput{Host: *host, Port: *port, User: *user, Path: *path, KnownHosts: string(known), AppendOnly: *appendOnly, Password: strings.TrimSpace(string(password)), Replace: *replace, Reason: *reason}, *actor)
		case "backup-lock-check":
			result, err = backups.CheckBackupLock(ctx, hostaccounts.BackupLockInput{Reason: *reason}, *actor)
		case "old-websites":
			result, err = backups.OldWebsites(ctx)
		case "restore-old":
			old := hostaccounts.OldRestoreInput{ExpectedRevision: *revision, AccountID: *oldID, Snapshot: *snapshot, Databases: []hostaccounts.OldDatabase{}, Reason: *reason}
			for _, pair := range dbs {
				from, to, _ := strings.Cut(pair, "=")
				old.Databases = append(old.Databases, hostaccounts.OldDatabase{From: from, To: to})
			}
			result, err = backups.RestoreOldWebsite(ctx, *id, old, *actor)
		case "server-copy":
			result, err = backups.BackupServer(ctx, hostaccounts.ServerCopyInput{Reason: *reason}, *actor)
		case "backup-password":
			if *passwordOut == "" {
				fmt.Fprintln(stderr, "backup-password needs --password-out")
				return 2
			}
			var shown hostaccounts.BackupPassword
			shown, err = backups.ShowBackupPassword(ctx, hostaccounts.BackupPasswordInput{Reason: *reason}, *actor)
			if err == nil {
				if writeErr := os.WriteFile(*passwordOut, []byte(shown.Password+"\n"), 0600); writeErr != nil {
					fmt.Fprintln(stderr, "write the password file:", writeErr)
					return 1
				}
				fmt.Fprintf(stderr, "repository password shown again: written to %s\n", *passwordOut)
			}
			result = struct {
				Written string `json:"written"`
			}{*passwordOut}
		case "backup-password-saved":
			result, err = backups.ConfirmBackupPassword(ctx, hostaccounts.BackupPasswordInput{Reason: *reason}, *actor)
		case "backup":
			result, err = backups.BackupAccount(ctx, *id, hostaccounts.BackupInput{Databases: dbs, Reason: *reason}, *actor)
		case "backups":
			result, err = backups.ListBackups(ctx, *id)
		case "restore":
			result, err = backups.RestoreAccount(ctx, *id, hostaccounts.RestoreInput{ExpectedRevision: *revision, Snapshot: *snapshot, Files: *files, Databases: dbs, Reason: *reason}, *actor)
		case "drill":
			result, err = backups.DrillAccount(ctx, *id, hostaccounts.DrillInput{Reason: *reason}, *actor)
		case "prune":
			result, err = backups.PruneBackups(ctx, hostaccounts.PruneInput{Reason: *reason}, *actor)
		}
		var failed *hostaccounts.BackupError
		if errors.As(err, &failed) {
			fmt.Fprintf(stderr, "broker refused: backup %s step failed: %s\n", failed.Step, failed.Detail)
			return 1
		}
	case "files-list", "files-read", "files-write", "files-upload", "files-download", "files-mkdir", "files-rename", "files-delete", "files-mode", "files-extract", "files-compress", "files-copy", "files-trash", "files-trash-list", "files-trash-restore", "files-trash-purge", "files-trash-empty":
		files, ok := service.(hostaccounts.FilesService)
		if !ok {
			fmt.Fprintln(stderr, "this client has no file surface")
			return 1
		}
		result, err = runFiles(ctx, files, global.Arg(0), *id, *actor, fileArgs{path: *filePath, to: *fileTo, mode: *fileMode, content: *contentFile, version: *fileVersion, from: *from, size: *size, overwrite: *overwrite, out: *to, names: fileNames, item: *item})
		var failed *hostaccounts.FileError
		if errors.As(err, &failed) {
			fmt.Fprintf(stderr, "broker refused: file operation failed: %s\n", failed.Code)
			return 1
		}
	default:
		fmt.Fprintf(stderr, "unknown command %q\n", global.Arg(0))
		return 2
	}
	if err != nil {
		// A broker that is not there has refused nothing: say so, so that a
		// proof's failure points at the start and not at the request.
		if errors.Is(err, hostaccounts.ErrUnavailable) {
			if dialErr := dialBroker(*socket); dialErr != nil {
				fmt.Fprintf(stderr, "the broker does not answer at %s (is it running? has it finished starting?): %v\n", *socket, dialErr)
				return 1
			}
		}
		fmt.Fprintf(stderr, "broker refused: %v\n", err)
		return 1
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	if encoder.Encode(result) != nil {
		return 1
	}
	return 0
}

type fileArgs struct {
	path, to, mode, content, version, from, out string
	size                                        int64
	overwrite                                   bool
	names                                       []string
	item                                        string
}

// runFiles runs one file operation; the account's helper does the work as
// the site's user. A read prints the text in the answer; a download writes
// the bytes to --to and prints the entry.
func runFiles(ctx context.Context, files hostaccounts.FilesService, op, id, actor string, a fileArgs) (any, error) {
	switch op {
	case "files-list":
		return files.ListFiles(ctx, id, a.path, actor)
	case "files-read":
		return files.ReadFile(ctx, id, a.path, actor)
	case "files-write":
		text, err := os.ReadFile(a.content)
		if err != nil {
			return nil, err
		}
		return files.WriteFile(ctx, id, hostaccounts.FileWriteInput{Path: a.path, Content: string(text), ExpectedVersion: a.version}, actor)
	case "files-upload":
		in, err := os.Open(a.from)
		if err != nil {
			return nil, err
		}
		defer in.Close()
		if a.size < 0 {
			info, err := in.Stat()
			if err != nil {
				return nil, err
			}
			a.size = info.Size()
		}
		return files.UploadFile(ctx, id, hostaccounts.FileUploadInput{Path: a.path, Size: a.size, Overwrite: a.overwrite}, in, actor)
	case "files-download":
		entry, body, err := files.DownloadFile(ctx, id, a.path, actor)
		if err != nil {
			return nil, err
		}
		defer body.Close()
		out, err := os.OpenFile(a.out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return nil, err
		}
		if _, err = io.Copy(out, body); err != nil {
			out.Close()
			return nil, err
		}
		return entry, out.Close()
	case "files-mkdir":
		return files.MakeFolder(ctx, id, a.path, actor)
	case "files-rename":
		return files.RenameFile(ctx, id, a.path, a.to, actor)
	case "files-delete":
		return files.DeleteFile(ctx, id, a.path, actor)
	case "files-trash", "files-trash-list", "files-trash-restore", "files-trash-purge", "files-trash-empty":
		trash, ok := files.(hostaccounts.TrashService)
		if !ok {
			return nil, errors.New("this client has no trash")
		}
		switch op {
		case "files-trash":
			return trash.TrashFile(ctx, id, a.path, actor)
		case "files-trash-list":
			return trash.ListTrash(ctx, id, actor)
		case "files-trash-restore":
			return trash.RestoreTrash(ctx, id, a.item, actor)
		case "files-trash-purge":
			left, err := trash.PurgeTrash(ctx, id, a.item, actor)
			return map[string]int{"left": left}, err
		}
		left, err := trash.EmptyTrash(ctx, id, actor)
		return map[string]int{"left": left}, err
	case "files-mode":
		return files.SetFileMode(ctx, id, a.path, a.mode, actor)
	case "files-extract":
		return files.ExtractArchive(ctx, id, hostaccounts.FileExtractInput{Path: a.path, To: a.to, Overwrite: a.overwrite}, actor)
	case "files-compress":
		return files.CompressFiles(ctx, id, hostaccounts.FileCompressInput{Path: a.path, Names: a.names, To: a.to}, actor)
	case "files-copy":
		return files.CopyFiles(ctx, id, hostaccounts.FileCopyInput{Path: a.path, Names: a.names, To: a.to}, actor)
	}
	return nil, errors.New("unknown file command")
}

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

// readSecret reads a one-line secret file, without its line ending.
func readSecret(path string) (string, error) {
	if path == "" {
		return "", errors.New("no file given")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(raw), "\r\n"), nil
}

// dialBroker reports whether anything takes connections on the socket.
func dialBroker(socket string) error {
	conn, err := net.DialTimeout("unix", socket, 5*time.Second)
	if err != nil {
		return err
	}
	return conn.Close()
}
