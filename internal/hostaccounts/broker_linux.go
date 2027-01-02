//go:build linux

package hostaccounts

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func peer(conn *net.UnixConn) (*unix.Ucred, error) {
	raw, e := conn.SyscallConn()
	if e != nil {
		return nil, ErrUnavailable
	}
	var cred *unix.Ucred
	var inner error
	e = raw.Control(func(fd uintptr) { cred, inner = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) })
	if e != nil || inner != nil || cred == nil {
		return nil, ErrUnavailable
	}
	return cred, nil
}
func socketAuthority(socket string, uid uint32) error {
	if !validSocketName(socket) || authority(filepath.Dir(socket)) != nil {
		return ErrUnavailable
	}
	info, e := os.Lstat(socket)
	if e != nil || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0600 {
		return ErrUnavailable
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uid || st.Nlink != 1 {
		return ErrUnavailable
	}
	return nil
}
func connectBroker(ctx context.Context, socket string) (net.Conn, error) {
	if ctx == nil || os.Geteuid() == 0 || socketAuthority(socket, uint32(os.Geteuid())) != nil {
		return nil, ErrUnavailable
	}
	conn, e := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", socket)
	if e != nil {
		return nil, ErrUnavailable
	}
	u, ok := conn.(*net.UnixConn)
	if !ok {
		conn.Close()
		return nil, ErrUnavailable
	}
	cred, e := peer(u)
	if e != nil || cred.Uid != 0 || socketAuthority(socket, uint32(os.Geteuid())) != nil {
		conn.Close()
		return nil, ErrUnavailable
	}
	return conn, nil
}

type admittedListener struct {
	*net.UnixListener
	uid uint32
}

func (l admittedListener) Accept() (net.Conn, error) {
	for {
		conn, e := l.AcceptUnix()
		if e != nil {
			return nil, e
		}
		cred, e := peer(conn)
		if e != nil || cred.Uid == 0 || cred.Uid != l.uid {
			conn.Close()
			continue
		}
		return conn, nil
	}
}

// validBrokerPaths also keeps the controller out of the account range
// (firstAccountID to lastAccountID): the broker never gives the controller's
// UID to an account, and the installer's pam_limits line and each UID's
// slice limits are meant for accounts only.
func validBrokerPaths(opts BrokerOptions) bool {
	if opts.ControllerUID == 0 || (opts.ControllerUID >= firstAccountID && opts.ControllerUID <= lastAccountID) || !validSocketName(opts.SocketPath) {
		return false
	}
	for _, p := range []string{opts.StateDir, opts.HomesDir, filepath.Dir(opts.SocketPath)} {
		if !filepath.IsAbs(p) || filepath.Clean(p) != p || p == "/" || len(p) > 2048 || strings.ContainsAny(p, "\x00\r\n") {
			return false
		}
	}
	for _, pair := range [][2]string{{opts.StateDir, opts.HomesDir}, {opts.StateDir, filepath.Dir(opts.SocketPath)}, {opts.HomesDir, filepath.Dir(opts.SocketPath)}} {
		a, b := pair[0], pair[1]
		if a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/") {
			return false
		}
	}
	return true
}
func declaredDir(p string, mode os.FileMode) error {
	if authority(filepath.Dir(p)) != nil {
		return ErrUnavailable
	}
	if e := os.Mkdir(p, mode); e != nil && !errors.Is(e, os.ErrExist) {
		return ErrUnavailable
	}
	if authority(p) != nil {
		return ErrUnavailable
	}
	info, e := os.Lstat(p)
	if e != nil || info.Mode() != os.ModeDir|mode {
		return ErrUnavailable
	}
	return nil
}
func RunBroker(ctx context.Context, opts BrokerOptions) error {
	return RunBrokerWithWebPreview(ctx, opts, nil)
}

func RunBrokerWithWebPreview(ctx context.Context, opts BrokerOptions, factory WebPreviewFactory) error {
	return RunBrokerWithWeb(ctx, opts, factory, nil)
}

// RunBrokerWithWeb also enables the web operation when web is non-nil. Web
// is not part of the pinned BrokerOptions: it can be turned on for a broker
// whose state already exists.
func RunBrokerWithWeb(ctx context.Context, opts BrokerOptions, factory WebPreviewFactory, web *WebOptions) error {
	return RunBrokerWithDNSSecond(ctx, opts, factory, web, DNSSecond{})
}

// RunBrokerWithDNSSecond also keeps the zones listed for a second name
// server when second names one (dns_second.go).
func RunBrokerWithDNSSecond(ctx context.Context, opts BrokerOptions, factory WebPreviewFactory, web *WebOptions, second DNSSecond) error {
	if ctx == nil || !validBrokerPaths(opts) || !second.Valid() {
		return ErrInvalid
	}
	if ctx.Err() != nil {
		return ErrUnavailable
	}
	if os.Geteuid() != 0 {
		return ErrUnavailable
	}
	users, e := systemUsers()
	if e != nil {
		return ErrUnavailable
	}
	controllerCount := 0
	for _, u := range users {
		if u.UID == int(opts.ControllerUID) {
			controllerCount++
		}
	}
	if controllerCount != 1 {
		return ErrInvalid
	}
	system, e := newLinuxSystem(opts, web)
	if e != nil {
		return e
	}
	if e = admitBrokerPaths(opts); e != nil {
		return e
	}
	if ctx.Err() != nil {
		return ErrUnavailable
	}
	for _, d := range []struct {
		path string
		mode os.FileMode
	}{{opts.StateDir, 0700}, {opts.HomesDir, 0755}, {filepath.Dir(opts.SocketPath), 0755}} {
		if declaredDir(d.path, d.mode) != nil {
			return ErrUnavailable
		}
	}
	if _, e = os.Lstat(opts.SocketPath); !errors.Is(e, os.ErrNotExist) {
		return ErrConflict
	}
	opening, cancelOpening := context.WithTimeout(ctx, 45*time.Second)
	s, e := openStore(opening, opts, system)
	cancelOpening()
	if e != nil {
		return e
	}
	defer s.close()
	s.web = web
	// PHP versions: dnf installs one from the fixed list (php.go), and a
	// web change to a version not installed is refused. An install the
	// broker stopped in the middle of is marked interrupted; nothing waits
	// on it.
	s.php = newLinuxPHP(s.opts.StateDir)
	if s.reconcilePHPInstalls() != nil {
		fmt.Fprintln(os.Stderr, "sifruno broker: the PHP install journal could not be read or written at start; PHP installs answer unavailable until it can")
	}
	// The file the cron jobs' lines read to keep how each run ended.
	system.installCronRunAtStart()
	// Updates: the broker starts the installer's updater for one release in
	// a transient unit and reads its state (update.go); it waits on nothing.
	s.update = newLinuxUpdater()
	// The services websites run on (services.go): each restart and each look
	// at a log is one command of its own, so it waits on nothing either.
	s.services = newLinuxServices()
	// Firewall and sign-in blocking (security.go): the jail files are made
	// to match the store again, in the background, since fail2ban may still
	// be starting with the server.
	s.security, s.panelPublic = newLinuxSecurity(), opts.PanelPublic
	go func() {
		if e := s.securityAtStart(ctx, opts.ProtectSignins); e != nil {
			fmt.Fprintln(os.Stderr, "sifruno broker: the firewall and sign-in blocking settings could not all be applied at start; the next change on the Security page tries again")
		}
	}()
	// Malware scanning (malware.go): ClamAV is installed on request, scans
	// run one at a time from a queue, and the keeper deletes what has been
	// in quarantine for 30 days and finishes a move or restore the broker
	// stopped in the middle of. An install or scan it stopped in the middle
	// of is marked interrupted; the scans that waited wait again.
	s.malware = newLinuxMalware(system)
	s.scans.wake = make(chan struct{}, 1)
	if s.reconcileMalware() != nil {
		fmt.Fprintln(os.Stderr, "sifruno broker: the malware scan records could not be read or written at start; scans answer unavailable until they can")
	}
	go s.runScans(ctx)
	go s.keepQuarantine(ctx, time.Hour)
	// DNS zones: PowerDNS's API on loopback, with the installer's key
	// (dns.go); without --dns there is no key and zones answer off.
	s.dns = newLinuxDNS()
	if s.second = second; second.Address != "" {
		go s.keepSecond(ctx)
	}
	// Email: Stalwart's management API on loopback, with the installer's
	// client certificate and key (email_store.go); without --email there is
	// no key and email answers off.
	stalwart := newLinuxEmail()
	s.mail = stalwart
	s.moveFiles = mailMoveDir{state: s.opts.StateDir, owner: 0}
	// The mail host's certificate is a file Stalwart reads again when told.
	s.mailTLS.system = linuxMailTLS{dir: mailTLSDir, gid: stalwartGID, reload: stalwart.ReloadCertificates}
	// Webmail runs at the mail host's name when the installer said so.
	if web != nil && web.WebmailHost != "" {
		s.webmail = newLinuxWebmail()
	}
	// Old mail is copied by a program in a transient unit of its own
	// (store_mailcopy.go). What an earlier broker left running of that
	// ends now, before the next copy or a delete.
	s.copies.files, s.copies.runner, s.copies.address, s.copies.time = mailMoveDir{state: s.opts.StateDir, owner: 0}, unitMailCopy{}, mailCopyAddress, MailCopyTime
	ending, cancelEnding := context.WithTimeout(ctx, 30*time.Second)
	if s.mailCopiesAtStart(ending) != nil {
		fmt.Fprintln(os.Stderr, "sifruno broker: what an interrupted copy of old mail left could not all be cleaned up at start; the next copy tries again first")
	}
	cancelEnding()
	// Terminals end with the broker that opened them. What one that was
	// killed left running of them ends now, before the socket is there.
	terminating, cancelTerminating := context.WithTimeout(ctx, 30*time.Second)
	if system.StopTerminals(terminating) != nil {
		fmt.Fprintln(os.Stderr, "sifruno broker: what an earlier broker's terminals left running could not be ended at start; it ends by itself after eight hours, or with a suspend of its website")
	}
	cancelTerminating()
	// Mailboxes a suspend or resume did not reach follow their account now,
	// and after each step that failed.
	follower := newEmailFollower()
	s.emailWake = follower.wake
	go follower.run(ctx, s)
	// "Always use HTTPS" stops at a certificate's NotAfter: with the web
	// operation on, the expiry loop renders the config again then
	// (https_expiry.go). Every journaled change wakes it from here on; it
	// starts below, once the config may have been rendered at start.
	var expiry *httpsExpiry
	if web != nil {
		expiry = newHTTPSExpiry(s.httpsExpiresAfter, s.reloadWebServer)
		s.httpsWake = expiry.wake
	}
	// Deleted homes wait in the trash; the remover empties it now, after
	// each delete and every trashRetry while entries remain, outside the
	// store lock, so no delete or other account waits for it.
	remover := newTrashRemover(opts.HomesDir)
	s.trashWake = remover.wake
	go remover.run(ctx)
	// OpenLiteSpeed reads a .htaccess only when it restarts, so with the
	// web operation on, a .htaccess change on the homes filesystem restarts
	// it gracefully, at most once per window, through the store lock as a
	// web change does (htaccess_watch.go). Each restart first checks every
	// live website's .htaccess files for the access rules it applies
	// (access.go); the first, one quiet period after the start, checks the
	// websites made before this release. The watcher closes its fanotify
	// group when the broker returns.
	if web != nil {
		watching, stopWatching := context.WithCancel(ctx)
		defer stopWatching()
		s.htaccessWake = startHtaccessWatch(watching, opts.HomesDir, s.reloadForHtaccess)
	}
	// Backups need no option: each operation checks restic's pin and its
	// tools when it runs, and answers unavailable without them.
	engine := newResticEngine(s.opts.StateDir)
	s.backup = engine
	// What an interrupted restore or drill left (its staging folder holds a
	// temporary MariaDB password) goes before the socket accepts requests.
	// A failure does not stop the broker: each backup operation tries again
	// first.
	cleaning, cancelCleaning := context.WithTimeout(ctx, 30*time.Second)
	if s.cleanBackupLeftoversAtStart(cleaning) != nil {
		fmt.Fprintln(os.Stderr, "sifruno broker: what an interrupted backup restore or drill left could not all be removed at start (MariaDB may not be running yet); the next backup operation tries again first")
	}
	cancelCleaning()
	// Migrations share the backup engine's runner and staging. An expired
	// migration's key, or a folder no record names, goes before the socket
	// accepts requests; each migration operation sweeps again.
	s.migrate = newMigrator(s.opts.StateDir, engine, system.webUID)
	// Expired migrations are ended in the background, now and every 30
	// minutes: removing a key line from an old server may wait on its SSH
	// port, which must not hold up the socket.
	go s.expireMigrations(ctx, 30*time.Minute)
	// Website exports share the backup engine's runner and staging. What a
	// broker stopped mid-export left, and every expired file, goes now and
	// every 30 minutes (store_export.go).
	s.exports.engine = newExporter(s.opts.StateDir, engine, system.tlsDir)
	go s.expireExports(ctx, 30*time.Minute)
	// A test copy of a WordPress shares the backup engine's runner and staging
	// too, and runs WP-CLI as each website's user.
	s.wordPressCopies = newSiteCopier(system, engine, s.opts.HomesDir)
	// A WordPress sign-in's file leaves its website a few minutes after it
	// was made, used or not, and after a broker that stopped meanwhile
	// (store_wordpress_login.go).
	go s.expireWordPressLogins(ctx, time.Minute)
	// The firewall's audit log is read every 10 seconds into each website's
	// recent events, and copied aside once it is 16 MiB (firewall_log.go).
	if s.firewall != nil {
		go s.followFirewallLog(ctx, 10*time.Second)
	}
	// Every account's limits go to its slice drop-in before the socket
	// accepts requests: accounts made before limits were recorded get the
	// defaults, and a deleted account's leftover goes. A failure does not
	// stop the broker or hold up any account: each plan change writes its
	// account's drop-in again.
	syncing, cancelSyncing := context.WithTimeout(ctx, 2*time.Minute)
	if s.syncLimitsAtStart(syncing) != nil {
		fmt.Fprintln(os.Stderr, "sifruno broker: the accounts' process, memory, CPU and disk limits could not all be written to their systemd slices at start; a plan change of an account writes its limits again")
	}
	cancelSyncing()
	// The soft disk limit of earlier releases goes before requests are
	// served (soft_quota.go). A failure does not stop the broker: saving a
	// website's disk limit takes it off that website.
	lifting, cancelLifting := context.WithTimeout(ctx, 30*time.Second)
	if s.removeSoftQuotasAtStart(lifting) != nil {
		fmt.Fprintln(os.Stderr, "sifruno broker: the soft disk limit that an earlier release set could not be taken off every website at start, so one that stays above 90% of its disk limit for seven days may not be able to save a file; saving a website's disk limit takes it off, and each start tries again")
	}
	cancelLifting()
	// Every website is readable for the user OpenLiteSpeed's workers run as
	// now, which an OpenLiteSpeed update or a change of its config can make
	// another one (web_access.go). A failure does not stop the broker: each
	// web change grants its own website again.
	granting, cancelGranting := context.WithTimeout(ctx, 2*time.Minute)
	if s.grantWebAccessAtStart(granting) != nil {
		fmt.Fprintln(os.Stderr, "sifruno broker: not every website could be made readable for the web server's user at start, so some may answer 403; saving a website's PHP version or disk limit grants it again")
	}
	cancelGranting()
	// The panel's own names are served on port 80 for its certificate
	// challenges from the first render; a server with no website yet has
	// had none, and a changed --panel-host is in none. So the web config is
	// rendered and loaded once before the socket accepts requests, as the
	// .htaccess watcher does. A failure does not stop the broker: every web
	// change renders the names again.
	// The web server reads the mail host's certificate for webmail then too;
	// the follower gives webmail the same one, and has each later one read.
	var following *webmailFollower
	var shown string
	if s.webmail != nil {
		following = newWebmailFollower(s.reloadWebServer)
		s.webmailWake = following.wake
		shown = s.webmailStart()
	}
	// Every app in a container is as its record says: what a stopped broker
	// left half done ends, before the socket accepts requests. An app that
	// runs is not touched.
	settling, cancelSettling := context.WithTimeout(ctx, 5*time.Minute)
	if e := s.finishContainersAtStart(settling); e != nil {
		fmt.Fprintln(os.Stderr, "sifruno broker: not every app in a container could be put in order at start; Start or Stop on its website's page tries again")
	}
	cancelSettling()
	// A firewall change a stopped broker left is put in force, or undone
	// (store_firewall.go), before the socket accepts requests.
	finishing, cancelFinishing := context.WithTimeout(ctx, 2*time.Minute)
	if e := s.finishFirewallAtStart(finishing); e != nil {
		fmt.Fprintln(os.Stderr, "sifruno broker: a change of the web application firewall that a stopped broker left could not be put in force at start; the next website change renders it")
	}
	cancelFinishing()
	var rendered time.Time // zero: the config was not rendered at start
	if web != nil && (len(web.PanelHosts) > 0 || web.WebmailHost != "") {
		started := time.Now()
		if e := s.reloadWebServer(ctx); e != nil {
			fmt.Fprintln(os.Stderr, "sifruno broker: the web server config with the panel's own names (for its certificate) could not be loaded at start; the next website change loads it")
		} else {
			rendered = started
			if following != nil {
				following.shown = shown
			}
		}
	}
	// Without a render at start, a certificate that expired while the
	// broker was stopped is rendered away at once.
	if expiry != nil {
		expiring, stopExpiry := context.WithCancel(ctx)
		defer stopExpiry()
		go expiry.run(expiring, rendered)
	}
	if following != nil {
		go following.run(ctx, s)
	}
	listener, e := net.ListenUnix("unix", &net.UnixAddr{Name: opts.SocketPath, Net: "unix"})
	if e != nil {
		return ErrUnavailable
	}
	listener.SetUnlinkOnClose(false)
	defer listener.Close()
	socketInfo, e := os.Lstat(opts.SocketPath)
	if e != nil {
		return ErrUnavailable
	}
	defer func() {
		if info, e := os.Lstat(opts.SocketPath); e == nil && os.SameFile(socketInfo, info) && info.Mode()&os.ModeSocket != 0 {
			_ = os.Remove(opts.SocketPath)
		}
	}()
	if os.Chmod(opts.SocketPath, 0600) != nil || os.Chown(opts.SocketPath, int(opts.ControllerUID), -1) != nil {
		return ErrUnavailable
	}
	if socketAuthority(opts.SocketPath, opts.ControllerUID) != nil {
		return ErrUnavailable
	}
	var preview WebPreviewService
	if factory != nil {
		preview = factory(s.SnapshotProvider())
	}
	server := &http.Server{Handler: handlerWithWebPreview(s, preview), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 45 * time.Second, WriteTimeout: 45 * time.Second, IdleTimeout: time.Second, MaxHeaderBytes: 8 << 10}
	done := make(chan error, 1)
	go func() { done <- server.Serve(admittedListener{listener, opts.ControllerUID}) }()
	select {
	case <-ctx.Done():
	case e = <-done:
		if !errors.Is(e, http.ErrServerClosed) {
			return ErrUnavailable
		}
	}
	// A copy of old mail would hold up the shutdown for as long as it runs.
	s.copies.end("", "", CopyInterrupted)
	// The shutdown does not know of the connections the terminals took over.
	s.terminals.stop()
	stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if server.Shutdown(stop) != nil {
		server.Close()
		return ErrUnavailable
	}
	return nil
}
