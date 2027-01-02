package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"sifruno/config"
	"sifruno/internal/acme"
	"sifruno/internal/activitylog"
	"sifruno/internal/adminnote"
	"sifruno/internal/aiauto"
	"sifruno/internal/aihelp"
	"sifruno/internal/alerts"
	"sifruno/internal/api"
	"sifruno/internal/backuphost"
	"sifruno/internal/brand"
	"sifruno/internal/budget"
	"sifruno/internal/compat"
	"sifruno/internal/cronmail"
	"sifruno/internal/customernotice"
	"sifruno/internal/customerrequests"
	"sifruno/internal/dbhost"
	"sifruno/internal/dnshost"
	"sifruno/internal/dnssecond"
	"sifruno/internal/gitauto"
	"sifruno/internal/gitpreviews"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/hostcontact"
	"sifruno/internal/hostpkgs"
	"sifruno/internal/mailhost"
	"sifruno/internal/mailmove"
	"sifruno/internal/malwareweekly"
	"sifruno/internal/mcp"
	"sifruno/internal/migrateverify"
	"sifruno/internal/operator"
	"sifruno/internal/outmail"
	"sifruno/internal/owncert"
	"sifruno/internal/panelcert"
	"sifruno/internal/panelstate"
	"sifruno/internal/phplimits"
	"sifruno/internal/phpmyadmin"
	"sifruno/internal/plans"
	"sifruno/internal/resetmail"
	"sifruno/internal/securestate"
	"sifruno/internal/securityadvice"
	"sifruno/internal/serverinfo"
	otherservers "sifruno/internal/servers"
	"sifruno/internal/sitebackups"
	"sifruno/internal/sites"
	"sifruno/internal/siteterminal"
	"sifruno/internal/siteuse"
	"sifruno/internal/spacemail"
	"sifruno/internal/statuspage"
	"sifruno/internal/suspendnote"
	"sifruno/internal/tlshost"
	"sifruno/internal/trail"
	"sifruno/internal/updates"
	"sifruno/internal/usagedays"
	"sifruno/internal/version"
	"sifruno/internal/webhooks"
	"sifruno/internal/whmapi"
	"sifruno/internal/whmsource"
	"sifruno/internal/wizard"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	listen := flag.String("listen", "127.0.0.1:8080", "Loopback HTTP address")
	sitesListen := flag.String("sites-listen", "127.0.0.1:8082", "Loopback static website address; empty disables serving")
	state := flag.String("state", ".state/sifruno", "Private application-owned state directory")
	ui := flag.String("ui", "web/dist", "Built panel directory")
	accountsSocket := flag.String("accounts-socket", "", "Absolute Unix socket of the separately installed Linux account broker; empty disables accounts")
	backupScheduler := flag.Bool("backup-scheduler", false, "Opt in to app-owned static-site ZIP schedules; no archive rotation")
	whmBaseURL := flag.String("whm-base-url", "https://127.0.0.1", "External HTTPS base URL used in WHM create_user_session login links (per-service port appended)")
	whmListen := flag.String("whm-listen", "", "Optional TLS WHM API ingress address, e.g. 0.0.0.0:2087; requires --whm-tls-cert/--whm-tls-key and --accounts-socket")
	whmTLSCert := flag.String("whm-tls-cert", "", "Operator-provided TLS certificate chain for the WHM ingress")
	whmTLSKey := flag.String("whm-tls-key", "", "Operator-provided TLS private key for the WHM ingress")
	dbDefaults := flag.String("db-defaults-file", "", "Option file with the panel database admin credentials (0600); empty uses socket auth as the invoking user")
	mailHomesFlag := flag.String("mail-homes", "/srv/sfn-mail", "Mailbox root for the mail surface (cPanel mail/ + etc/ layout; controller-writable)")
	dnsRoot := flag.String("dns-root", "/srv/sfn-dns", "DNS zone store root (BIND master files; maps to the reference's /var/named)")
	dnsReload := flag.String("dns-reload-cmd", "", "Program and plain arguments run after zone changes, executed without a shell (e.g. /usr/sbin/rndc reload)")
	dnsNS1 := flag.String("dns-ns1", "ns1.hostlelo.com", "First name server for account zones. A website's Domains and SSL page hosts a DNS zone only when --dns-ns1 and --dns-ns2 are both given; the default is for the WHM API's zones alone")
	dnsNS2 := flag.String("dns-ns2", "ns2.hostlelo.com", "Second name server for account zones; see --dns-ns1")
	dnsSecond := flag.String("dns-second", "", "The second name server's IPv4 address; the panel asks it over DNS whether it is in step")
	dnsIP := flag.String("dns-ip", "127.0.0.1", "Default A-record address for account zones, and the address a website's Domains and SSL page tells people to point its domains at when it is public (set to the public web IP in production)")
	tlsRoot := flag.String("tls-root", "", "TLS certificate store root (installssl/listcrts); empty disables the TLS surface")
	acmeDirectory := flag.String("acme-directory", acme.LetsEncrypt, "ACME v2 directory URL for website certificates; the WHM AutoSSL surface uses it only when this flag is given")
	acmeEmail := flag.String("acme-email", "", "Contact email for the ACME account; with --accounts-socket it turns on website certificates (HTTP-01) and accepts the certificate authority's terms of service")
	acmeCAFile := flag.String("acme-ca-file", "", "Optional PEM bundle trusted for the ACME server only, instead of the system roots (a test CA such as Pebble)")
	acmeTestProbeLoopback := flag.Bool("acme-test-probe-loopback", false, "Test only: let the website aliases' reachability probe connect to loopback addresses, for a test CA such as Pebble whose DNS answers 127.0.0.1; refused unless --acme-directory names a loopback address. Never set in production")
	acmeInsecure := flag.Bool("acme-insecure-skip-verify", false, "Skip ACME directory TLS verification (test rigs with a private CA only; never in production)")
	acmeResolver := flag.String("acme-dns-resolver", "127.0.0.1:53", "Resolver used to confirm _acme-challenge TXT propagation before ACME validation")
	backupRoot := flag.String("backup-root", "", "Backup archive root; empty disables the backup surface")
	httpsListen := flag.String("https-listen", "", "Optional HTTPS address for the panel beyond loopback, e.g. 0.0.0.0:2083; admins and customers sign in there with a password and code, the access key does not work there")
	mailHost := flag.String("mail-host", "", "Host name of this server's mail server (install.sh --email): with --acme-email and --accounts-socket the panel gets its Let's Encrypt certificate and renews it")
	webmail := flag.Bool("webmail", false, "Webmail runs at https://MAIL_HOST/ (install.sh --email); needs --mail-host")
	panelHosts := flag.String("panel-host", "", "Comma-separated host names or IPs the HTTPS listener answers for; required with --https-listen")
	tlsCert := flag.String("tls-cert", "", "Certificate chain for --https-listen; without it a self-signed certificate is kept in the state directory")
	tlsKey := flag.String("tls-key", "", "Private key for --tls-cert")
	dbSocket := flag.String("db-socket", "/var/lib/mysql/mysql.sock", "Local MariaDB unix socket; when reachable the database surface is enabled (fail-closed offline otherwise)")
	pmaListen := flag.String("phpmyadmin-listen", "", "HTTPS address of phpMyAdmin's own origin, e.g. 0.0.0.0:8444: the --panel-host names and certificate of --https-listen on another port, serving phpMyAdmin only. It turns on Open phpMyAdmin on each website's Databases page; empty turns it off")
	pmaUpstream := flag.String("phpmyadmin-upstream", "", "Loopback IP:PORT of OpenLiteSpeed's phpMyAdmin listener (the installer's is 127.0.0.1:8090); required with --phpmyadmin-listen")
	pmaSocket := flag.String("phpmyadmin-socket", "/run/sifruno-panel/phpmyadmin.sock", "Unix socket on which phpMyAdmin's sign-in script redeems a one-time code; its folder must exist")
	pmaUID := flag.Int("phpmyadmin-uid", -1, "User ID phpMyAdmin's PHP runs as (the installer's sifpma); the socket answers that user only")
	showVersion := flag.Bool("version", false, "Print which Sifruno this is and exit")
	releaseFeed := flag.String("release-feed", "", "Test only: ask this loopback address (http://127.0.0.1:PORT/...) for the latest release, in GitHub's form, instead of GitHub's API; refused unless it names a loopback IP address. Never set in production")
	flag.Parse()
	if *showVersion {
		fmt.Println("Sifruno " + version.Current().Version)
		return nil
	}
	// The Updates page asks GitHub which release is the latest; a test asks
	// a stand-in on this machine instead.
	feed := updates.GitHubLatest
	if *releaseFeed != "" {
		u, e := url.Parse(*releaseFeed)
		if e != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || net.ParseIP(u.Hostname()) == nil || !net.ParseIP(u.Hostname()).IsLoopback() {
			return errors.New("--release-feed is for a stand-in release server on this machine only: give an http or https address at a loopback IP, such as http://127.0.0.1:18080/latest, or leave it out")
		}
		feed = *releaseFeed
	}
	given := map[string]bool{}
	flag.Visit(func(f *flag.Flag) { given[f.Name] = true })
	host, port, err := net.SplitHostPort(*listen)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return errors.New("--listen must be an explicit loopback IP address and port")
	}
	if *sitesListen != "" {
		websiteHost, _, e := net.SplitHostPort(*sitesListen)
		websiteIP := net.ParseIP(websiteHost)
		if e != nil || websiteIP == nil || !websiteIP.IsLoopback() {
			return errors.New("static website serving must bind an explicit loopback IP")
		}
	}
	dir, err := securestate.Dir(*state)
	if err != nil {
		return err
	}
	b, obligations, err := config.Load()
	if err != nil {
		return err
	}
	t, err := trail.Open(filepath.Join(dir, "trail"))
	if err != nil {
		return err
	}
	costs, err := budget.Open(filepath.Join(dir, "budget"), b.AIMonthlyCap)
	if err != nil {
		return err
	}
	access, err := operator.Open(filepath.Join(dir, "operator"))
	if err != nil {
		return err
	}
	// The host's name and support contact, set on Settings and shown to
	// customers.
	hostContact, err := hostcontact.Open(filepath.Join(dir, "host-contact"))
	if err != nil {
		return err
	}
	// The brand customers see: the server's, set on Settings, and each
	// reseller's own.
	brands, err := brand.Open(filepath.Join(dir, "brand"))
	if err != nil {
		return err
	}
	// The notice to every customer, written on Settings.
	customerNotice, err := customernotice.Open(filepath.Join(dir, "customer-notice"))
	if err != nil {
		return err
	}
	// What customers ask their host for, and the answers.
	requests, err := customerrequests.Open(filepath.Join(dir, "customer-requests"))
	if err != nil {
		return err
	}
	// The same for a reseller's customers, whose host is the reseller.
	resellerRequests, err := customerrequests.OpenResellers(filepath.Join(dir, "reseller-requests"))
	if err != nil {
		return err
	}
	// Which checks of the Security page's score an admin set aside, and why.
	securityAdvice, err := securityadvice.Open(filepath.Join(dir, "security-advice"))
	if err != nil {
		return err
	}
	// How far customers may change their websites' PHP settings, set on
	// Settings.
	phpLimits, err := phplimits.Open(filepath.Join(dir, "php-limits"))
	if err != nil {
		return err
	}
	namedPlans, err := plans.Open(filepath.Join(dir, "plans"))
	if err != nil {
		return err
	}
	// The reason an admin gave when suspending a website, shown to its
	// customer.
	suspendNotes, err := suspendnote.Open(filepath.Join(dir, "suspend-notes"))
	if err != nil {
		return err
	}
	// The admin's notes of websites, which no customer sees.
	notes, err := adminnote.Open(filepath.Join(dir, "admin-notes"))
	if err != nil {
		return err
	}
	// Which installed certificate is a website's own, so the certificate
	// manager leaves it alone (internal/owncert).
	ownCertificates, err := owncert.Open(filepath.Join(dir, "own-certificates"))
	if err != nil {
		return err
	}
	// The record of changes the Activity page shows an admin.
	activity, err := activitylog.Open(filepath.Join(dir, "activity"))
	if err != nil {
		return err
	}
	// Who signed in, for the same page; inside the folder of the changes, so
	// a copy of that folder holds both.
	signIns, err := activitylog.Open(filepath.Join(dir, "activity", "sign-ins"))
	if err != nil {
		return err
	}
	// Which programs of the admin's are told of events, and what waits to be
	// sent to them.
	eventHooks, damagedQueue, err := webhooks.Open(filepath.Join(dir, "webhooks"), webhooks.Options{})
	if err != nil {
		return err
	}
	if damagedQueue != nil {
		fmt.Fprintln(os.Stderr, damagedQueue)
	}
	// Password sign-ins are saved every 30 seconds and once more here, the
	// last deferred step: after every listener has stopped, so a restart
	// does not sign people out.
	access.StartSaving(func(line string) { fmt.Fprintln(os.Stderr, line) })
	// A failed sign-in is one line in the journal with its time and address,
	// which fail2ban's sifruno-panel filter counts when sign-in blocking is on.
	access.LogFailedSignIns(func(line string) { fmt.Fprintln(os.Stderr, line) })
	defer func() {
		if e := access.Close(); e != nil {
			fmt.Fprintln(os.Stderr, e)
		}
	}()
	websiteStore, err := sites.Open(filepath.Join(dir, "sites"), t)
	if err != nil {
		return err
	}
	defer websiteStore.Close()
	var uiFS fs.FS
	root, err := os.OpenRoot(*ui)
	if err == nil {
		defer root.Close()
		uiFS = root.FS()
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	monitor := serverinfo.NewCollector()
	defer monitor.Close()
	// The status page: off until an admin turns it on. It offers what this
	// server was installed with, and looks at the services on a schedule of
	// its own (Run, below), never because somebody opened it.
	statusPage, err := statuspage.Open(statuspage.Config{Dir: filepath.Join(dir, "status-page"),
		Groups:  statuspage.Offered(*accountsSocket != "", *mailHost != "", len(zoneNameservers(given, *dnsNS1, *dnsNS2)) > 0, *accountsSocket != ""),
		Monitor: monitor, WebAnswers: statuspage.Answers("127.0.0.1:80")})
	if err != nil {
		return err
	}
	server := &http.Server{Addr: *listen, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	listener, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	defer listener.Close()
	servers := []*http.Server{server}
	listeners := []net.Listener{listener}
	previewPort := uint16(0)
	if *sitesListen != "" {
		websiteListener, e := net.Listen("tcp", *sitesListen)
		if e != nil {
			return e
		}
		defer websiteListener.Close()
		previewPort = uint16(websiteListener.Addr().(*net.TCPAddr).Port)
		servers = append(servers, &http.Server{Addr: *sitesListen, Handler: websiteStore.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10})
		listeners = append(listeners, websiteListener)
	}
	var whmHandler http.Handler
	var whmServer *whmapi.Server
	// The database service is built with the WHM transport and shared with
	// the website wizard, so both write the same registry.
	var dbSvc *dbhost.LocalService
	if *accountsSocket != "" {
		// WHM API 1 compatibility transport over the real account broker.
		// Tokens live in a JSON file of the panel's user, written here and by
		// panelctl; without it, or while it cannot be read, no token is
		// accepted and the rest of the panel works.
		tokens := whmapi.ServeTokenStore(filepath.Join(dir, "whmapi-tokens.json"), os.Stderr)
		pkgs, perr := hostpkgs.Open(filepath.Join(dir, "packages.json"))
		if perr != nil {
			return perr
		}
		sessions, serr := whmapi.OpenSessionStore(filepath.Join(dir, "whmapi-sessions.json"))
		if serr != nil {
			return serr
		}
		whmBackend := whmapi.HostAccounts{
			Svc:    api.EventAccounts(hostaccounts.NewClient(*accountsSocket), eventHooks, access),
			Build:  "11.138.0.11",
			Actor:  "whm-api",
			Server: "127.0.0.1",
		}
		whmServer = whmapi.New(whmBackend, tokens).WithPackageStore(pkgs).WithSessionStore(sessions, *whmBaseURL)
		mailHomes := *mailHomesFlag
		if err := os.MkdirAll(mailHomes, 0o755); err == nil {
			whmServer.SetMailService(&mailhost.LocalService{
				Homes: mailHomes,
				State: dir,
			})
		}
		reloadArgv, rerr := dnshost.ParseReloadCommand(*dnsReload)
		if rerr != nil {
			return rerr
		}
		dnsStore := &dnshost.Store{Root: *dnsRoot, Reload: dnshost.ExecReloader{Argv: reloadArgv}}
		whmServer.SetDNSStore(dnsStore)
		whmServer.SetDNSDefaults(*dnsNS1, *dnsNS2, *dnsIP)
		if *tlsRoot != "" {
			tlsStore := &tlshost.Store{Root: *tlsRoot}
			whmServer.SetTLSStore(tlsStore)
			// Before --acme-directory had a default, AutoSSL ran only when
			// it was given; that stays so.
			if *acmeDirectory != "" && given["acme-directory"] {
				acme := tlshost.NewACMEClient(*acmeDirectory, *acmeEmail, filepath.Join(*tlsRoot, "_acme"))
				if *acmeInsecure {
					acme.HTTPClient = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}} // test rigs only
				}
				whmServer.SetAutoSSL(&tlshost.Runner{
					Store:     tlsStore,
					ACME:      acme,
					Publisher: whmapi.DNSChallengePublisher{DNS: dnsStore, ResolverAddr: *acmeResolver},
				})
			}
		}
		whmHandler = whmServer
		dbReg, dberr := dbhost.OpenRegistry(filepath.Join(dir, "dbmap.json"))
		if dberr != nil {
			return dberr
		}
		dbSvc = &dbhost.LocalService{
			Run:      dbhost.CLIRunner{Socket: *dbSocket, DefaultsFile: *dbDefaults},
			Registry: dbReg,
			Dumper:   dbhost.CLIDumper{Socket: *dbSocket},
		}
		whmServer.SetDBService(dbSvc)
		if *backupRoot != "" {
			dumpOpts := []string{"--protocol=socket", "--socket=" + *dbSocket}
			if *dbDefaults != "" {
				dumpOpts = append([]string{"--defaults-extra-file=" + *dbDefaults}, dumpOpts...)
			}
			bs := &backuphost.Store{
				Root:         *backupRoot,
				MailHomes:    *mailHomesFlag,
				DNSRoot:      *dnsRoot,
				DumpOpts:     dumpOpts,
				PanelVersion: whmBackend.Build,
			}
			bs.Databases = func(ctx context.Context, account string) ([]string, error) {
				dbs, err := dbSvc.ListDatabases(ctx, account)
				if err != nil {
					return nil, err
				}
				names := make([]string, 0, len(dbs))
				for _, d := range dbs {
					names = append(names, d.Name)
				}
				return names, nil
			}
			bs.AccountDomains = func(account string) []string {
				for _, a := range whmBackend.ListAccounts() {
					if a.User == account && a.Domain != "" {
						return []string{a.Domain}
					}
				}
				return nil
			}
			whmServer.SetBackupStore(bs)
		}
	}
	var websiteJobs *wizard.Runner
	var siteMigrations hostaccounts.MigrationService
	// The WHM logins of moves connected that way, in memory only (D-0005).
	migrationLogins := whmsource.NewSessions()
	var siteBackups *sitebackups.Manager
	var mailCopies *mailmove.Runner
	var certificates *acme.Manager
	// The mail host's certificate, when there is a mail server and the panel
	// asks Let's Encrypt for one (mail_certificate.go).
	var mailCertificates *acme.Manager
	if *accountsSocket != "" && dbSvc != nil {
		broker := hostaccounts.NewClient(*accountsSocket)
		web, okWeb := broker.(hostaccounts.WebService)
		wordpress, okWordPress := broker.(hostaccounts.WordPressService)
		placeholder, okPlaceholder := broker.(hostaccounts.PlaceholderService)
		apps, okApps := broker.(hostaccounts.AppService)
		phpSettings, okPHP := broker.(hostaccounts.PHPSettingsService)
		cron, okCron := broker.(hostaccounts.CronService)
		copies, okCopy := broker.(hostaccounts.WordPressCopyService)
		if !okWeb || !okWordPress || !okPlaceholder || !okApps || !okPHP || !okCron || !okCopy {
			return errors.New("the account broker client lacks the web, WordPress, placeholder or app operations")
		}
		jobs, jerr := wizard.OpenStore(filepath.Join(dir, "wizard"))
		if jerr != nil {
			return jerr
		}
		// A nil interface, not a nil *acme.Manager: the wizard reads nil as
		// "certificates are not set up".
		var certs wizard.Certificates
		if *acmeEmail != "" {
			if installer := certificateInstaller(broker); installer == nil {
				fmt.Fprintln(os.Stderr, "Website certificates are off: the account broker client has no certificate operation, so new websites use http")
			} else {
				m, aerr := acme.New(acme.Config{Email: *acmeEmail, Directory: *acmeDirectory, CAFile: *acmeCAFile, StateDir: filepath.Join(dir, "acme"), TestProbeLoopback: *acmeTestProbeLoopback}, installer, brokerSites{Service: broker, own: ownCertificates})
				if aerr != nil {
					return aerr
				}
				certificates, certs = m, m
			}
		}
		if *mailHost != "" {
			var merr error
			if mailCertificates, merr = mailCertificateManager(certificates, broker, *mailHost, filepath.Join(dir, "mail", "acme"), os.Stderr); merr != nil {
				return merr
			}
		}
		websiteJobs = wizard.New(wizard.Broker{Service: broker, WebService: web, WordPressService: wordpress, PlaceholderService: placeholder, AppService: apps, PHPSettingsService: phpSettings, CronService: cron, WordPressCopyService: copies}, dbSvc, jobs, certs)
		// What a test copy left that the panel stopped in the middle of.
		websiteJobs.ClearCopies()
		// Move a website here: the broker reads the old server and copies
		// the account; verify compares the copy on this server's own web
		// server with the old site, and --dns-ip is the address the DNS
		// records point at when the website is marked ready.
		migrationBroker, okMigrations := broker.(wizard.MigrationBroker)
		if !okMigrations {
			return errors.New("the account broker client lacks the migration operations")
		}
		websiteJobs.EnableMigrations(wizard.MigrationOptions{Broker: migrationBroker, Databases: dbSvc, Verify: migrateverify.Run, Connect: "127.0.0.1:80", Address: *dnsIP, WHM: migrationLogins})
		siteMigrations = migrationBroker.(hostaccounts.MigrationService)
		// The old mail of moved websites: the broker copies one mailbox for
		// a while, the panel asks until nothing is left.
		copyBroker, okCopies := broker.(mailmove.Broker)
		if !okCopies {
			return errors.New("the account broker client lacks the mail copy operations")
		}
		if mailCopies, err = mailmove.Open(filepath.Join(dir, "mail-moves"), copyBroker, func(line string) { fmt.Fprintln(os.Stderr, line) }); err != nil {
			return err
		}
		// Website backups: the broker runs restic; the panel schedules the
		// nightly backups, the weekly prune and drill, and the jobs a person
		// starts. Nothing runs until backup storage is set up.
		backupBroker, okBackups := broker.(sitebackups.Broker)
		if !okBackups {
			return errors.New("the account broker client lacks the backup operations")
		}
		if siteBackups, err = sitebackups.Open(sitebackups.StatePath(dir), backupBroker, dbSvc); err != nil {
			return err
		}
		// A test copy on its way over a website when the panel stopped: the
		// website is put back from its backup.
		siteBackups.ResumeLive()
		// The panel's own state goes to the same storage each night. The
		// broker reads it only from the installer's folder
		// (hostaccounts.PanelStatePath).
		if err := siteBackups.SetServerState(panelstate.New(dir, websiteStore)); err != nil {
			return err
		}
	}
	var remoteServer *http.Server
	var remoteListener net.Listener
	var remoteHosts []string
	var remoteTLS *tls.Config
	var httpsNote string
	// The panel's own Let's Encrypt certificate, when it asks for one.
	var panelIssued *panelcert.Issued
	var panelCertificates *acme.Manager
	// What Settings › Panel address shows: the loopback address only, unless
	// the HTTPS listener below starts.
	panelAddress := panelAddressOf(*listen, "", nil, panelcert.Result{}, nil, "")
	if *httpsListen != "" {
		hosts := splitHosts(*panelHosts)
		if len(hosts) == 0 {
			return errors.New("--https-listen needs --panel-host with the names people type to reach the panel")
		}
		cert, cerr := panelcert.Load(dir, *tlsCert, *tlsKey, hosts, time.Now())
		if cerr != nil {
			return cerr
		}
		remoteTLS = httpsTLS(cert.Certificate)
		names, why := panelLetsEncryptWhy(hosts, cert.SelfSigned, *acmeEmail, certificates != nil)
		if len(names) > 0 {
			// The self-signed certificate stays the listener's own: it
			// answers an IP address, and every name until Let's Encrypt's is
			// in place.
			if panelIssued, err = panelcert.OpenIssued(dir, names, time.Now); err != nil {
				return err
			}
			if panelCertificates, err = certificates.Alongside(panelIssued, panelIssued, filepath.Join(dir, "tls", "acme")); err != nil {
				return err
			}
			remoteTLS.GetCertificate = panelIssued.GetCertificate
		}
		panelAddress = panelAddressOf(*listen, *httpsListen, hosts, cert, panelIssued, why)
		listener, lerr := tls.Listen("tcp", *httpsListen, remoteTLS)
		if lerr != nil {
			return lerr
		}
		defer listener.Close()
		remoteServer, remoteListener, remoteHosts = httpsServer(*httpsListen, nil), listener, hosts
		// Customers' setup links start with the address they reach the panel at.
		access.SetPublicAddress(publicAddress(hosts[0], *httpsListen))
		access.SetPasskeySites(passkeyOrigins(hosts, names, cert.SelfSigned, *httpsListen), passkeyCertificateTrusted(cert.SelfSigned, panelIssued))
		kind := "operator-provided"
		switch {
		case panelIssued != nil && !panelIssued.NotAfter().IsZero():
			kind = "self-signed, for an IP address only; " + strings.Join(names, ", ") + " uses its Let's Encrypt certificate: see the line that starts \"Panel certificate:\""
		case panelIssued != nil:
			kind = "self-signed, for an IP address, and for " + strings.Join(names, ", ") + " until Let's Encrypt's is in place: see the line that starts \"Panel certificate:\""
		case cert.SelfSigned:
			kind = "self-signed: " + panelWhyNotLine[why]
		}
		httpsNote = fmt.Sprintf("Panel over HTTPS on %s for %s — password or passkey sign-in (admins and customers)\nTLS certificate (%s), valid until %s, SHA-256 %s\n",
			*httpsListen, strings.Join(hosts, ", "), kind, cert.NotAfter.UTC().Format("2006-01-02"), cert.Fingerprint)
	}
	if *whmListen != "" {
		ingressListener, ingressServer, ierr := listenWHMIngress(*whmListen, *whmTLSCert, *whmTLSKey, whmHandler)
		if ierr != nil {
			return ierr
		}
		defer ingressListener.Close()
		servers = append(servers, ingressServer)
		listeners = append(listeners, ingressListener)
	}
	// phpMyAdmin: temporary database users for one website, handed to
	// phpMyAdmin's sign-in script through a one-time code on a Unix socket
	// only its PHP user is answered on, and phpMyAdmin's own HTTPS origin,
	// which proxies to its listener and serves nothing of the panel's.
	if *webmail && *mailHost == "" {
		return errors.New("--webmail needs --mail-host: webmail runs at the mail server's own name, https://MAIL_HOST/")
	}
	var pma *phpmyadmin.Service
	var pmaListener, pmaOriginListener net.Listener
	var pmaServer *http.Server
	if *pmaUpstream != "" && *pmaListen == "" {
		return errors.New("--phpmyadmin-upstream needs --phpmyadmin-listen: phpMyAdmin is served on its own HTTPS port, never the panel's")
	}
	if *pmaListen != "" {
		if dbSvc == nil {
			return errors.New("--phpmyadmin-listen needs --accounts-socket: phpMyAdmin opens a website's databases")
		}
		if remoteTLS == nil {
			return errors.New("--phpmyadmin-listen needs --https-listen and --panel-host: phpMyAdmin's origin uses the panel's host names and certificate")
		}
		_, pmaPort, perr := net.SplitHostPort(*pmaListen)
		_, panelPort, _ := net.SplitHostPort(*httpsListen)
		publicPort, nerr := strconv.Atoi(pmaPort)
		if perr != nil || nerr != nil || publicPort < 1 || publicPort > 65535 || pmaPort == panelPort {
			return errors.New("--phpmyadmin-listen must be an address with its own port, not --https-listen's, such as 0.0.0.0:8444")
		}
		if *pmaUID < 1 || *pmaUID == os.Getuid() || (*pmaUID >= 20000 && *pmaUID <= 60000) {
			return errors.New("--phpmyadmin-uid must be the user ID phpMyAdmin's PHP runs as: not root, not the panel's own, and outside the hosting accounts' 20000 to 60000")
		}
		if !filepath.IsAbs(*pmaSocket) {
			return errors.New("--phpmyadmin-socket must be an absolute path")
		}
		pmaProxy, perr := phpmyadmin.NewProxy(*pmaUpstream)
		if perr != nil {
			return perr
		}
		if pma, err = phpmyadmin.New(phpmyadmin.Config{StateDir: filepath.Join(dir, "phpmyadmin"), Database: dbSvc, PublicPort: publicPort, LoginTTL: phpMyAdminLoginTTL()}); err != nil {
			return err
		}
		if pmaListener, err = phpmyadmin.ListenRedeem(*pmaSocket); err != nil {
			return fmt.Errorf("phpMyAdmin's sign-in socket %s: %w", *pmaSocket, err)
		}
		defer pmaListener.Close()
		if pmaOriginListener, err = tls.Listen("tcp", *pmaListen, remoteTLS); err != nil {
			return err
		}
		defer pmaOriginListener.Close()
		// Each request may take longer (an import or export): the origin
		// extends its own deadlines.
		pmaServer = httpsServer(*pmaListen, phpmyadmin.NewOrigin(pma, pmaProxy, remoteHosts))
		servers = append(servers, pmaServer)
		listeners = append(listeners, pmaOriginListener)
	}
	// A nil interface, not a nil *phpmyadmin.Service: the API reads nil as
	// "phpMyAdmin is not set up".
	var sitePhpMyAdmin api.PhpMyAdmin
	if pma != nil {
		sitePhpMyAdmin = pma
		access.SetLoginEnded(pma.EndFor)
	}
	// A nil interface, not a nil *dbhost.LocalService: the API reads nil as
	// "databases are not set up".
	var siteDatabases api.Databases
	if dbSvc != nil {
		siteDatabases = dbSvc
	}
	// A nil interface, not a nil *acme.Manager, when certificates are off.
	var siteCertificates api.SiteCertificates
	if certificates != nil {
		siteCertificates = certificates
	}
	// Alerts: the checks run every 5 minutes; what needs attention shows on
	// Settings and goes to the admin's webhook. A source this panel does not
	// have stays nil, and its check reports nothing.
	alertStore, err := alerts.Open(filepath.Join(dir, "alerts"))
	if err != nil {
		return err
	}
	alertLimits, err := alerts.OpenLimits(filepath.Join(dir, "alerts"))
	if err != nil {
		return err
	}
	var alertWebsites alerts.Websites
	var alertBackups alerts.Backups
	var alertUsage alerts.Usage
	var alertAccounts alerts.Accounts
	var alertJobs alerts.Jobs
	var alertRestoreTests alerts.RestoreTests
	var alertServerCopies alerts.ServerCopies
	if *accountsSocket != "" {
		// Every hosting account, for the recovery check; the websites, their
		// disk use and their certificates only where websites are set up.
		accounts := hostaccounts.NewClient(*accountsSocket)
		alertAccounts = accounts
		if websiteJobs != nil {
			alertJobs = websiteJobs
			alertWebsites = alerts.AccountWebsites{Accounts: accounts, Jobs: websiteJobs, Own: ownCertificates}
			if usage, ok := accounts.(hostaccounts.SiteToolsService); ok {
				alertUsage = usage
			}
		}
	}
	if siteBackups != nil {
		alertBackups = siteBackups
		alertRestoreTests = siteBackups
		alertServerCopies = siteBackups
	}
	serverName, _ := os.Hostname()
	if serverName == "" {
		serverName = "this server"
	}
	// The alerts' disk check also says which customers to write to, once the
	// email below is there; the checks run only after that.
	var spaceMail *spacemail.Sender
	diskUseRead := func(read []alerts.WebsiteSpace) {
		if spaceMail != nil {
			spaceMail.See(read)
		}
	}
	checks := []alerts.Check{
		alerts.DiskCheck{Monitor: monitor, Limits: alertLimits}, alerts.WebsiteDiskCheck{Websites: alertWebsites, Usage: alertUsage, Seen: diskUseRead, Limits: alertLimits},
		alerts.WebsiteTrafficCheck{Websites: alertWebsites, Usage: alertUsage, Plans: namedPlans, Limits: alertLimits},
		alerts.CertificateCheck{Websites: alertWebsites, CertificatesOff: certificates == nil},
		alerts.BackupCheck{Websites: alertWebsites, Backups: alertBackups, Copies: alertServerCopies},
		alerts.RecoveryCheck{Accounts: alertAccounts, Jobs: alertJobs}, alerts.RestoreTestCheck{Tests: alertRestoreTests},
	}
	checks = append(checks, alerts.ServiceChecks(monitor)...)
	// A second name server (--dns-second) is asked over DNS whether it has
	// each website's zone; a nil interface where there is none.
	var secondNameServer alerts.SecondNameServer
	var secondNameServerAt api.NameServerAt
	if *dnsSecond != "" {
		if !hostaccounts.ValidDNSZoneAddress(*dnsSecond) || *accountsSocket == "" {
			return errors.New("--dns-second takes the second name server's public IPv4 address, with --accounts-socket")
		}
		accounts := hostaccounts.NewClient(*accountsSocket)
		checker := dnssecond.New(*dnsSecond, func(ctx context.Context) ([]string, error) {
			list, err := accounts.List(ctx)
			if err != nil {
				return nil, err
			}
			domains := make([]string, len(list))
			for i, a := range list {
				domains[i] = a.Domain
			}
			return domains, nil
		})
		secondNameServer = checker
		secondNameServerAt = api.NameServerAt{Name: *dnsNS2, Address: *dnsSecond}
		checks = append(checks, &alerts.SecondNameServerCheck{Server: checker})
	}
	// AI help that raises PHP limits by itself, on the websites an admin
	// chose. The alerts' timer wakes it. A list that cannot be read leaves it
	// off everywhere, never the panel.
	var aiHelpAuto *api.AIHelpAuto
	if *accountsSocket != "" {
		list, listErr := aiauto.Open(filepath.Join(dir, "ai-help-automatic"), time.Now)
		if listErr != nil {
			fmt.Fprintln(os.Stderr, "AI help by itself: off on every website:", listErr)
		} else {
			aiHelpAuto = api.NewAIHelpAuto(list, sitebackups.LoopbackSite("127.0.0.1:80", "127.0.0.1:443"), func(line string) { fmt.Fprintln(os.Stderr, line) })
			checks = append(checks, aiHelpAuto.Check())
		}
	}
	alertEvaluator := alerts.NewEvaluator(alertStore, checks, alerts.NewSender(), serverName, func(line string) { fmt.Fprintln(os.Stderr, line) })
	// Outgoing email: the admin's account, and alerts by email beside the
	// webhook.
	mailStore, err := outmail.Open(filepath.Join(dir, "outmail"))
	if err != nil {
		return err
	}
	mailer := outmail.NewMailer(mailStore)
	// AI assistants at /mcp: off until an admin turns them on (internal/mcp).
	assistants, err := mcp.Open(filepath.Join(dir, "mcp"))
	if err != nil {
		return err
	}
	// AI help: off until an admin turns it on (internal/aihelp).
	aiHelp, err := aihelp.Open(filepath.Join(dir, "ai-help"))
	if err != nil {
		return err
	}
	aiHelpClient := &aihelp.Client{DeniedPorts: listenPorts(*listen, *sitesListen, *httpsListen, *pmaListen, *pmaUpstream, *whmListen)}
	if *accountsSocket != "" {
		aiHelpClient.SiteUsers = siteUsers(hostaccounts.NewClient(*accountsSocket))
	}
	// The other servers the Servers page shows, with their tokens.
	serverStore, err := otherservers.Open(filepath.Join(dir, "servers"))
	if err != nil {
		return err
	}
	alertMail, err := alerts.OpenEmail(filepath.Join(dir, "alerts"))
	if err != nil {
		return err
	}
	alertEvaluator.UseEmail(alertMail, mailer)
	alertEvaluator.UseLimits(alertLimits)
	// What customers are told of their host in the panel's emails. Only the
	// server's own customers and resellers get these, so the brand they see
	// is the server's. What cannot be read is left out of the message.
	customersContact := func() hostcontact.Contact {
		saved, err := hostContact.Read()
		if err != nil {
			return hostcontact.Contact{}
		}
		over, err := brands.Read(brand.Owner{})
		if err != nil {
			return hostcontact.Contact{}
		}
		return over.Over(saved.Contact)
	}
	// Emails to customers about their websites' disk space: off until an
	// admin turns them on.
	if alertWebsites != nil && alertUsage != nil {
		spaceMail, err = spacemail.Open(spacemail.Config{Dir: filepath.Join(dir, "customer-mail"), Mailer: mailer, Owners: access.WebsiteOwners, Panel: access.PublicAddress,
			Contact: customersContact, Log: func(line string) { fmt.Fprintln(os.Stderr, line) }})
		if err != nil {
			return err
		}
	}
	// Emails to customers about their websites' failed cron jobs: off until
	// an admin turns them on. Beside the disk space ones, in their folder.
	var cronMail *cronmail.Sender
	if tools, ok := hostaccounts.NewClient(*accountsSocket).(cronmail.Broker); ok && *accountsSocket != "" && websiteJobs != nil {
		cronMail, err = cronmail.Open(cronmail.Config{Dir: filepath.Join(dir, "customer-mail"), Mailer: mailer, Broker: tools, Jobs: websiteJobs,
			Owners: access.WebsiteOwners, Panel: access.PublicAddress, Contact: customersContact,
			NoCronPage: func(name string) bool {
				if name == "" || name == "default" {
					return false
				}
				saved, err := namedPlans.Read()
				if err != nil {
					return true // no address that may be refused
				}
				plan, ok := plans.Named(saved.Plans, name)
				return ok && plan.Without(plans.ToolCron)
			}, Log: func(line string) { fmt.Fprintln(os.Stderr, line) }})
		if err != nil {
			return err
		}
	}
	// Links for a customer who forgot its password: off until an admin turns
	// them on. Beside the other emails to customers, in their folder.
	resetMail, err := resetmail.Open(resetmail.Config{Dir: filepath.Join(dir, "customer-mail"), Mailer: mailer, Contact: customersContact, Log: func(line string) { fmt.Fprintln(os.Stderr, line) }})
	if err != nil {
		return err
	}
	access.SetPasswordResetMail(resetMail)
	// The weekly malware scan of every website: off until an admin turns it
	// on. It writes to the addresses that get alerts by email, while those
	// are on, and to each website's customers. A setting that cannot be
	// read leaves it off, never the panel.
	alertAddresses := func() []string {
		saved, err := alertMail.Read()
		if err != nil || !saved.Enabled {
			return nil
		}
		return saved.Addresses()
	}
	var malwareWeekly *malwareweekly.Weekly
	if scanner, ok := hostaccounts.NewClient(*accountsSocket).(malwareweekly.Scanner); ok && *accountsSocket != "" {
		var weeklyErr error
		malwareWeekly, weeklyErr = malwareweekly.Open(malwareweekly.Config{Dir: filepath.Join(dir, "malware-weekly"), Scanner: scanner, Mailer: mailer, Owners: access.WebsiteOwners, Panel: access.PublicAddress,
			Admins: alertAddresses, Log: func(line string) { fmt.Fprintln(os.Stderr, line) }})
		if weeklyErr != nil {
			fmt.Fprintln(os.Stderr, "weekly malware scan: off:", weeklyErr)
			malwareWeekly = nil
		}
	}
	// An email about a customer's request, to the same addresses, and to the
	// customer about the answer.
	requestMail := &customerrequests.Notifier{Store: requests, Mailer: mailer, Admins: alertAddresses, Panel: access.PublicAddress,
		Reader: func(website string, who customerrequests.Customer) (customerrequests.Reader, bool) {
			return api.RequestReader(access, website, who)
		},
		Name: func(username string) string { c, _ := access.CustomerHost(username); return c.Name },
		Log:  func(line string) { fmt.Fprintln(os.Stderr, line) }}
	// An email to a reseller about what its customer asks it for.
	resellerMail := &customerrequests.Resellers{Store: resellerRequests, Mailer: mailer, Panel: access.PublicAddress,
		Reseller: func(host customerrequests.Customer) (customerrequests.Reader, bool) {
			c, found := access.ResellerLogin(host.Username)
			return customerrequests.Reader{Name: c.Name, Address: c.Email, SignsIn: c.SignsIn}, found && c.Since.Equal(host.Since)
		},
		On:   func() bool { _, saved, err := mailer.Account(); return err == nil && saved },
		Name: requestMail.Name, Log: requestMail.Log}
	// CPU and memory use of each account, read from its cgroup by the panel
	// itself. Its history is not worth stopping the panel for.
	var resourceUse *siteuse.Monitor
	if *accountsSocket != "" {
		// An error of its own: this one must not become the panel's on the way
		// out.
		var recordErr error
		resourceUse, recordErr = siteuse.New(siteuse.Config{Dir: filepath.Join(dir, "resource-use"), Accounts: hostaccounts.NewClient(*accountsSocket), Log: func(line string) { fmt.Fprintln(os.Stderr, line) }})
		if recordErr != nil {
			fmt.Fprintln(os.Stderr, "CPU and memory record: the history cannot be kept, so only current use is shown:", recordErr)
		}
	}
	// Each website's disk use and traffic by day and by month. As with the
	// record above, the panel runs without it.
	var usageHistory *usagedays.Recorder
	if *accountsSocket != "" {
		var recordErr error
		usageHistory, recordErr = usagedays.Open(usagedays.Config{Dir: filepath.Join(dir, "usage-days"), Usage: hostaccounts.NewClient(*accountsSocket).(hostaccounts.SiteToolsService), Log: func(line string) { fmt.Fprintln(os.Stderr, line) }})
		if recordErr != nil {
			fmt.Fprintln(os.Stderr, "disk and traffic record: off, a website's page shows only current use:", recordErr)
		}
	}
	// Websites that deploy new commits from Git by themselves. A list that
	// cannot be read leaves them to the page's button, never the panel off.
	var gitDeploys *gitauto.Runner
	if *accountsSocket != "" {
		var listErr error
		gitDeploys, listErr = gitauto.Open(gitauto.Config{Dir: filepath.Join(dir, "git-deploys"), Files: hostaccounts.NewClient(*accountsSocket).(hostaccounts.FilesService), Deployed: api.RecordAutomaticDeploy(activity), Log: func(line string) { fmt.Fprintln(os.Stderr, line) }})
		if listErr != nil {
			fmt.Fprintln(os.Stderr, "automatic Git deploys: off, websites are deployed by hand only:", listErr)
		}
	}
	// Previews of pull requests. A list that cannot be read stops them and
	// leaves the ones there are as they are, never the panel off.
	var gitPreviews *gitpreviews.Runner
	if *accountsSocket != "" {
		previewConfig := gitpreviews.Config{Dir: filepath.Join(dir, "git-previews"), Broker: hostaccounts.NewClient(*accountsSocket).(gitpreviews.Broker), Address: *dnsIP, Log: func(line string) { fmt.Fprintln(os.Stderr, line) }}
		if certificates != nil {
			previewConfig.Certificates = certificates
		}
		var listErr error
		gitPreviews, listErr = gitpreviews.Open(previewConfig)
		if listErr != nil {
			fmt.Fprintln(os.Stderr, "Git previews: off, none is made, updated or removed:", listErr)
		}
		if siteBackups != nil {
			// Also those no list knows any more: what they hold is in Git.
			siteBackups.LeaveOut(func(a hostaccounts.Account) bool {
				return gitpreviews.LooksLike(*dnsIP, a) || gitPreviews != nil && gitPreviews.Is(a.ID)
			})
		}
	}
	// Terminals on websites, for admins: off until one turns them on.
	var terminals *siteterminal.Hub
	if *accountsSocket != "" {
		if terminals, err = siteterminal.Open(siteterminal.Config{Dir: filepath.Join(dir, "terminals"), Terminals: hostaccounts.NewClient(*accountsSocket).(hostaccounts.TerminalService), Live: access.AdminSessionLives, Ended: api.RecordTerminalEnd(activity)}); err != nil {
			return err
		}
	}
	restartPanel, restartAsked := panelRestart(os.Getenv("INVOCATION_ID") != "" && *accountsSocket != "")
	server.Handler = api.New(api.Options{RestartPanel: restartPanel, Started: time.Now(), ResourceUse: resourceUse, UsageHistory: usageHistory, GitAuto: gitDeploys, GitPreviews: gitPreviews, Terminals: terminals, Certificates: siteCertificates, OwnCertificates: ownCertificates, MalwareWeekly: malwareWeekly, PanelHosts: splitHosts(*panelHosts), MailHost: *mailHost, Webmail: *webmail, ServerAddress: *dnsIP, DNSNameservers: zoneNameservers(given, *dnsNS1, *dnsNS2), SecondNameServer: secondNameServer, SecondNameServerAt: secondNameServerAt, Report: compat.Evaluate(b, obligations), Trail: t, Budget: costs, UI: uiFS, Server: monitor, Sites: websiteStore, Operator: access, Accounts: hostaccounts.NewClient(*accountsSocket), WebPreview: hostaccounts.NewWebPreviewClient(*accountsSocket), SitePreviewPort: &previewPort, BackupSchedulerEnabled: *backupScheduler, WHM: whmHandler, Wizard: websiteJobs, Databases: siteDatabases, PhpMyAdmin: sitePhpMyAdmin, Backups: siteBackups, AllowedOrigins: []string{"http://127.0.0.1:" + port, "http://localhost:" + port, "http://[::1]:" + port, "http://127.0.0.1:5173", "http://localhost:5173"}, Migrations: siteMigrations, MailCopies: mailCopies, MigrationLogins: migrationLogins, Releases: updates.New(feed, nil), HostContact: hostContact, Brands: brands, CustomerNotice: customerNotice, Requests: requests, ResellerRequests: resellerRequests, StatusPage: statusPage, SecurityAdvice: securityAdvice, Plans: namedPlans, PHPLimits: phpLimits, Alerts: alertEvaluator, Webhooks: eventHooks, Servers: serverStore, Outmail: mailer, SpaceMail: spaceMail, CronMail: cronMail, ResetMail: resetMail, Assistants: assistants, AIHelp: aiHelp, AIHelpClient: aiHelpClient, AIHelpAuto: aiHelpAuto, SuspendNotes: suspendNotes, Notes: notes, Activity: activity, SignIns: signIns, PanelAddress: &panelAddress})
	if remoteServer != nil {
		// The same API, behind operator.Remote: only the panel's host names,
		// only TLS, and only admin sessions.
		remoteServer.Handler = operator.Remote(server.Handler, remoteHosts)
		servers = append(servers, remoteServer)
		listeners = append(listeners, remoteListener)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	if *backupScheduler {
		workerDone := make(chan struct{})
		go func() { defer close(workerDone); websiteStore.RunBackupScheduler(ctx) }()
		// Runs before the earlier Store.Close defer, including Serve failures.
		defer func() { stop(); <-workerDone }()
	} else {
		defer stop()
	}
	// The first of these to start is the last to end: what the others still
	// tell of while the panel stops is written down too.
	hooksDone := make(chan struct{})
	go func() { defer close(hooksDone); eventHooks.Run(ctx) }()
	defer func() { stop(); <-hooksDone; eventHooks.Close() }()
	if certificates != nil {
		renewDone := make(chan struct{})
		go func() { defer close(renewDone); certificates.Run(ctx) }()
		defer func() { stop(); <-renewDone }()
	}
	if mailCertificates != nil {
		mailDone := make(chan struct{})
		go func() { defer close(mailDone); mailCertificates.Run(ctx) }()
		defer func() { stop(); <-mailDone }()
	}
	if panelCertificates != nil {
		// The panel's own certificate: asked for now if it has none (or
		// one with 30 days or less left), then renewed by its own loop.
		obtainDone, panelRenewDone := make(chan struct{}), make(chan struct{})
		go func() { defer close(obtainDone); panelIssued.Obtain(ctx, panelCertificates, os.Stderr) }()
		go func() { defer close(panelRenewDone); panelCertificates.Run(ctx) }()
		defer func() { stop(); <-obtainDone; <-panelRenewDone }()
	}
	if dbSvc != nil {
		// A panel stopped in the middle of a database's download left its
		// temporary user behind. Each download looks again.
		go func() {
			c, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			if err := dbSvc.SweepDumpUsers(c); err != nil {
				fmt.Fprintln(os.Stderr, "database downloads: temporary users:", err)
			}
		}()
	}
	if pma != nil {
		// The sweeper drops expired temporary users now and every minute;
		// the socket hands out each login once.
		sweepDone, redeemDone := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(sweepDone)
			pma.Run(ctx, func(err error) { fmt.Fprintln(os.Stderr, "phpMyAdmin sign-ins:", err) })
		}()
		go func() {
			defer close(redeemDone)
			if err := pma.ServeRedeem(ctx, pmaListener, *pmaUID); err != nil {
				fmt.Fprintln(os.Stderr, "phpMyAdmin's sign-in socket stopped:", err)
			}
		}()
		defer func() { stop(); <-sweepDone; <-redeemDone }()
	}
	if mailCopies != nil {
		copiesDone := make(chan struct{})
		go func() { defer close(copiesDone); mailCopies.Run(ctx) }()
		defer func() { stop(); <-copiesDone }()
	}
	if siteBackups != nil {
		backupsDone := make(chan struct{})
		go func() { defer close(backupsDone); siteBackups.Run(ctx) }()
		defer func() { stop(); <-backupsDone }()
	}
	if dbSvc != nil {
		limitsDone := make(chan struct{})
		go func() {
			defer close(limitsDone)
			capDatabaseUsers(ctx, dbSvc.CapExistingUsers, databaseLimitRetry, os.Stderr)
		}()
		defer func() { stop(); <-limitsDone }()
	}
	if gitDeploys != nil {
		deploysDone := make(chan struct{})
		go func() { defer close(deploysDone); gitDeploys.Run(ctx) }()
		defer func() { stop(); <-deploysDone }()
	}
	if gitPreviews != nil {
		previewsDone := make(chan struct{})
		go func() { defer close(previewsDone); gitPreviews.Run(ctx) }()
		defer func() { stop(); <-previewsDone }()
	}
	if aiHelpAuto != nil {
		// A change on its way when the panel stops is written down; the next
		// start finds out what became of it.
		autoDone := make(chan struct{})
		go func() { defer close(autoDone); aiHelpAuto.Run(ctx) }()
		defer func() { stop(); <-autoDone }()
	}
	if usageHistory != nil {
		// Each reading is written down at once, so nothing waits for its end.
		go usageHistory.Run(ctx)
	}
	if resourceUse != nil {
		useDone := make(chan struct{})
		go func() { defer close(useDone); resourceUse.Run(ctx) }()
		// The history is written once more as it stops, but a disk that does
		// not answer never holds the stop up.
		defer func() {
			stop()
			select {
			case <-useDone:
			case <-time.After(2 * time.Second):
				fmt.Fprintln(os.Stderr, "CPU and memory record: the last readings may not have been written before the panel stopped")
			}
		}()
	}
	if spaceMail != nil {
		mailDone := make(chan struct{})
		go func() { defer close(mailDone); spaceMail.Run(ctx) }()
		defer func() { stop(); <-mailDone }()
	}
	if cronMail != nil {
		cronMailDone := make(chan struct{})
		go func() { defer close(cronMailDone); cronMail.Run(ctx) }()
		defer func() { stop(); <-cronMailDone }()
	}
	requestMailDone := make(chan struct{})
	go func() { defer close(requestMailDone); requestMail.Run(ctx) }()
	defer func() { stop(); <-requestMailDone }()
	resellerMailDone := make(chan struct{})
	go func() { defer close(resellerMailDone); resellerMail.Run(ctx) }()
	defer func() { stop(); <-resellerMailDone }()
	if malwareWeekly != nil {
		weeklyDone := make(chan struct{})
		go func() { defer close(weeklyDone); malwareWeekly.Run(ctx) }()
		defer func() { stop(); <-weeklyDone }()
	}
	alertsDone := make(chan struct{})
	go func() { defer close(alertsDone); alertEvaluator.Run(ctx) }()
	defer func() { stop(); <-alertsDone }()
	statusPageDone := make(chan struct{})
	go func() { defer close(statusPageDone); statusPage.Run(ctx) }()
	defer func() { stop(); <-statusPageDone }()
	done := make(chan error, len(servers))
	for i, running := range servers {
		go func(s *http.Server, l net.Listener) { done <- s.Serve(l) }(running, listeners[i])
	}
	fmt.Printf("Sifruno panel http://%s\n", *listen)
	if *sitesListen != "" {
		fmt.Printf("Local static website listener http://%s\n", *sitesListen)
	}
	fmt.Print(httpsNote)
	if pma != nil {
		fmt.Printf("phpMyAdmin on its own origin, HTTPS on %s for %s (OpenLiteSpeed listener %s, sign-ins last %s)\n", *pmaListen, strings.Join(remoteHosts, ", "), *pmaUpstream, pma.LoginTTL())
	}
	select {
	case err = <-done:
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
	case <-ctx.Done():
	case <-restartAsked:
		// The unit restarts a panel that failed (Restart=on-failure), and
		// Wants= starts a stopped Panel helper with it.
		err = errRestartAsked
	}
	// First, for a stop waits for its requests, and a terminal's stream is one
	// that would not end by itself.
	if terminals != nil {
		terminals.Stop()
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, running := range servers {
		if e := running.Shutdown(shutdown); e != nil {
			err = errors.Join(err, e)
			_ = running.Close()
		}
	}
	// A new website that is being made is finished first, so that stopping or
	// updating the panel does not leave half of one for an admin to clear up.
	// systemd gives the panel 90 seconds to stop. A second signal ends it now.
	if websiteJobs != nil {
		stop()
		websiteJobs.Settle(settleWait)
	}
	// The record of changes is written by its own goroutine: wait for the
	// entries of the requests just answered, but never hold a stop up for
	// a disk that does not answer.
	written := make(chan struct{})
	go func() { activity.Sync(); signIns.Sync(); close(written) }()
	select {
	case <-written:
	case <-time.After(2 * time.Second):
		fmt.Fprintln(os.Stderr, "activity record: the last changes or sign-ins may not have been written before the panel stopped")
	}
	return err
}

// errRestartAsked ends a panel that an admin restarts from the Updates page.
var errRestartAsked = errors.New("restarting, as an admin asked on the Updates page: systemd starts the panel again, and the Panel helper with it")

// panelRestart is what the API calls to restart the panel, and the channel
// that closes when it did. Without systemd nothing would start the panel
// again, so then there is no such call and the channel never closes.
func panelRestart(underSystemd bool) (func(), <-chan struct{}) {
	if !underSystemd {
		return nil, nil
	}
	asked := make(chan struct{})
	return sync.OnceFunc(func() { close(asked) }), asked
}

// settleWait is how long a panel that is stopped waits for a new website. With
// the five seconds for requests and the two for its records it stays under
// systemd's 90.
const settleWait = 60 * time.Second

// certificateInstaller joins the account broker's certificate operation to
// the panel's acme.Installer; nil (certificates off) when the client has no
// such operation.
func certificateInstaller(service hostaccounts.Service) acme.Installer {
	certs, ok := service.(hostaccounts.CertificateService)
	if !ok {
		return nil
	}
	return brokerInstaller{service, certs}
}

// brokerInstaller installs an issued certificate through the broker's typed
// SetCertificate operation, which validates it again before it goes live.
type brokerInstaller struct {
	accounts hostaccounts.Service
	certs    hostaccounts.CertificateService
}

// Install puts the certificate on the account. An order takes seconds to
// minutes, and someone may change the website meanwhile, such as add a
// second domain: the certificate then goes on the website as it is now, if
// the broker still finds that it fits. A refusal that comes from such a
// change, or that says nothing of the certificate, is for that moment only
// (acme.ErrNotNow).
func (b brokerInstaller) Install(ctx context.Context, accountID string, revision uint64, certPEM, keyPEM []byte) (uint64, time.Time, error) {
	set := func() (hostaccounts.CertificateResult, error) {
		return b.certs.SetCertificate(ctx, accountID, hostaccounts.CertificateInput{
			ExpectedRevision: revision,
			CertPEM:          string(certPEM),
			KeyPEM:           string(keyPEM),
			Reason:           "Let's Encrypt certificate",
		}, "panel certificates")
	}
	res, err := set()
	changed := false
	if errors.Is(err, hostaccounts.ErrConflict) {
		if now := b.revision(ctx, accountID); now != 0 && now != revision {
			changed, revision = true, now
			res, err = set()
		}
	}
	switch {
	case err == nil:
		return res.Account.Revision, time.Unix(res.Certificate.NotAfter, 0), nil
	case changed && errors.Is(err, hostaccounts.ErrCertificateRejected), errors.Is(err, hostaccounts.ErrConflict), errors.Is(err, hostaccounts.ErrUnavailable):
		err = fmt.Errorf("%w: %w", acme.ErrNotNow, err)
	}
	return 0, time.Time{}, err
}

// revision is the account's now, 0 when it is not known.
func (b brokerInstaller) revision(ctx context.Context, accountID string) uint64 {
	accounts, err := b.accounts.List(ctx)
	if err != nil {
		return 0
	}
	for _, a := range accounts {
		if a.ID == accountID {
			return a.Revision
		}
	}
	return 0
}

// brokerSites lists the broker's accounts for the certificate renewal loop,
// each marked when its certificate is its owner's own (own, the panel's
// record; nil: none is).
type brokerSites struct {
	hostaccounts.Service
	own *owncert.Store
}

// Sites answers the list. A record of own certificates that cannot be read
// fails the whole list, so the renewal check asks for nothing until it can
// tell an owner's certificate from the panel's: renewals start 30 days
// before a certificate ends, so a short outage costs none.
func (b brokerSites) Sites(ctx context.Context) ([]acme.Site, error) {
	accounts, err := b.List(ctx)
	if err != nil {
		return nil, err
	}
	var own map[string][]owncert.Record
	if b.own != nil {
		if own, err = b.own.All(); err != nil {
			return nil, fmt.Errorf("%w; fix or move aside %s", err, b.own.Path())
		}
	}
	sites := make([]acme.Site, 0, len(accounts))
	for _, a := range accounts {
		s := certificateSite(a)
		if r, ok := owncert.Find(own[a.ID], a.Certificate.Fingerprint); ok {
			s.Own, s.Replace = r.FreeAskedAt.IsZero(), !r.FreeAskedAt.IsZero()
		}
		sites = append(sites, s)
	}
	return sites, nil
}

// certificateSite is a broker account as the certificate manager sees it:
// its domain, its aliases, the domains its certificate names, and whether
// it is live: the broker installs a certificate only on an active account
// whose PHP is on and whose site folder is as it recorded it.
func certificateSite(a hostaccounts.Account) acme.Site {
	active := a.State == "active"
	site := acme.Site{AccountID: a.ID, Domain: a.Domain, Revision: a.Revision, Active: active, Live: active && a.Web.PHPVersion != "" && !a.SiteFolderChanged}
	if a.SiteDomains != nil {
		site.Aliases = slices.Clone(a.SiteDomains.Aliases)
	}
	if a.Certificate.NotAfter > 0 {
		site.NotAfter = time.Unix(a.Certificate.NotAfter, 0)
	}
	if a.Certificate.Names != "" {
		site.Covered = strings.Split(a.Certificate.Names, ",")
	}
	return site
}

// publicAddress is the https:// address of the HTTPS listener at a panel
// host name, with the listener's port unless it is 443.
func publicAddress(host, listen string) string {
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if _, port, err := net.SplitHostPort(listen); err == nil && port != "443" && port != "" {
		return "https://" + host + ":" + port
	}
	return "https://" + host
}

// passkeyOrigins are the HTTPS listener's addresses passkeys work at: the
// --panel-host names (an IP address cannot hold a passkey, and the operator
// package leaves one out), or, when the panel asks Let's Encrypt for some
// of them, those, because only they get a certificate browsers trust.
func passkeyOrigins(hosts, letsEncrypt []string, selfSigned bool, listen string) []string {
	names := hosts
	if selfSigned && len(letsEncrypt) > 0 {
		names = letsEncrypt
	}
	origins := make([]string, 0, len(names))
	for _, name := range names {
		origins = append(origins, publicAddress(name, listen))
	}
	return origins
}

// passkeyCertificateTrusted reports whether browsers trust the listener's
// certificate for the passkey names now: always with the operator's own,
// and with the self-signed one only once Let's Encrypt's is in place and
// unexpired.
func passkeyCertificateTrusted(selfSigned bool, issued *panelcert.Issued) func() bool {
	return func() bool {
		if !selfSigned {
			return true
		}
		return issued != nil && time.Now().Before(issued.NotAfter())
	}
}

// zoneNameservers are the name servers a website's DNS zone may name:
// --dns-ns1 and --dns-ns2, when both were given. Their defaults are for the
// WHM API's zones and are someone else's servers, so a panel left on them
// hosts no zone and says which options to set.
func zoneNameservers(given map[string]bool, ns1, ns2 string) []string {
	if !given["dns-ns1"] || !given["dns-ns2"] {
		return []string{}
	}
	return []string{ns1, ns2}
}

// splitHosts reads --panel-host: comma-separated, lower-cased, de-duplicated.
func splitHosts(value string) []string {
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.Split(value, ",") {
		h := strings.ToLower(strings.TrimSpace(part))
		if h != "" && !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	return out
}

// panelLetsEncryptWhy answers the --panel-host names the panel asks Let's
// Encrypt for, or, when it asks for none, why it keeps its self-signed
// certificate: one of the api.PanelNo... codes, which the Panel address
// page puts into words and panelWhyNotLine into the startup line's.
// --tls-cert and --tls-key win: with them it answers neither. websites says
// the website certificate manager runs: the panel's shares its account,
// and the broker it talks to serves the panel's names on port 80 for the
// challenge.
func panelLetsEncryptWhy(hosts []string, selfSigned bool, acmeEmail string, websites bool) ([]string, string) {
	if !selfSigned {
		return nil, ""
	}
	names := panelcert.PublicNames(hosts)
	switch {
	case len(names) == 0:
		return nil, api.PanelNoPublicName
	case acmeEmail == "":
		return nil, api.PanelNoContactEmail
	case !websites:
		return nil, api.PanelNoWebsiteCertificates
	}
	return names, ""
}

// panelWhyNotLine is each reason in the startup line's words.
var panelWhyNotLine = map[string]string{
	api.PanelNoPublicName:          "no --panel-host name is a public domain name, and Let's Encrypt issues this panel none for an IP address or a name like panel.test; browsers warn until you add --tls-cert",
	api.PanelNoContactEmail:        "Let's Encrypt needs a contact address: install again with --acme-email, or give --tls-cert",
	api.PanelNoWebsiteCertificates: "Let's Encrypt checks the name on port 80, which the account broker serves, and --accounts-socket is not set; give --tls-cert",
}

// panelAddressOf is what the Settings page Panel address shows: the
// loopback address, and with an HTTPS listener its names, the address at
// each, the listener's certificate (never its key or its files' paths),
// and the panel's Let's Encrypt certificate, which the page reads live, or
// why the panel asks for none.
func panelAddressOf(listen, httpsListen string, hosts []string, cert panelcert.Result, issued *panelcert.Issued, why string) api.PanelAddress {
	out := api.PanelAddress{Loopback: "http://" + listen}
	if httpsListen == "" {
		return out
	}
	out.HTTPSListen = httpsListen
	out.Names = slices.Clone(hosts)
	for _, host := range hosts {
		out.Addresses = append(out.Addresses, publicAddress(host, httpsListen))
	}
	out.Certificate = api.PanelListenerCertificate{Operator: !cert.SelfSigned, NotAfter: cert.NotAfter, Fingerprint: cert.Fingerprint}
	if issued != nil {
		// Only a non-nil one: a nil *Issued in the interface would not be nil.
		out.LetsEncrypt = issued
	} else {
		out.WhyNotLetsEncrypt = why
	}
	return out
}

// listenPorts are the ports of the panel's own listeners, which AI help does
// not connect to.
func listenPorts(addresses ...string) []int {
	var out []int
	for _, a := range addresses {
		if _, port, err := net.SplitHostPort(a); err == nil {
			if n, err := strconv.Atoi(port); err == nil {
				out = append(out, n)
			}
		}
	}
	return out
}

// siteUsers are the user IDs of the hosting accounts, as the account service
// lists them.
func siteUsers(accounts hostaccounts.Service) func(context.Context) ([]int, error) {
	return func(ctx context.Context) ([]int, error) {
		list, err := accounts.List(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]int, len(list))
		for i, a := range list {
			out[i] = a.UID
		}
		return out, nil
	}
}
