package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/hostwebpreview"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && (args[0] == "--check-state" || args[0] == "--rebind-state") {
		return restoredState(args, stdout, stderr, hostaccounts.CheckRestoredState)
	}
	if len(args) > 0 && (args[0] == "--list-server-copies" || args[0] == "--fetch-server-copy") {
		return serverCopies(args, stdout, stderr, hostaccounts.ListServerCopies, hostaccounts.FetchServerCopy)
	}
	return runWithPreviewServices(args, stdout, stderr, hostaccounts.CheckHostPolicy, hostaccounts.CheckBrokerAdmission, serveBroker)
}

// serverCopies is the first step of putting a lost server's settings on a
// new one (docs/installation.md, "Rebuild on a new server"), with no broker
// running on the state folder: --list-server-copies --state DIR lists the
// copies in the backup storage that folder is set up with, newest first;
// --fetch-server-copy ID --to DIR --state DIR restores one into a new
// folder and changes nothing else. It answers 0 when it did, 1 when it could
// not, and 2 to arguments it does not know.
func serverCopies(args []string, stdout, stderr io.Writer, list func(context.Context, string) ([]hostaccounts.ServerCopy, error), fetch func(ctx context.Context, state, id, to string) error) int {
	var err error
	ctx := context.Background()
	switch {
	case len(args) == 3 && args[0] == "--list-server-copies" && args[1] == "--state":
		var copies []hostaccounts.ServerCopy
		if copies, err = list(ctx, args[2]); err != nil {
			break
		}
		if len(copies) == 0 {
			fmt.Fprintln(stderr, "The backup storage holds no copy of a server's own settings.")
		}
		for _, c := range copies {
			from := "another server"
			if c.ThisServer {
				from = "this server"
			}
			fmt.Fprintf(stdout, "%s  %s  %d bytes  %s\n", c.ID, c.Time.Format(time.RFC3339), c.Bytes, from)
		}
		return 0
	case len(args) == 6 && args[0] == "--fetch-server-copy" && args[2] == "--to" && args[4] == "--state":
		if err = fetch(ctx, args[5], args[1], args[3]); err == nil {
			fmt.Fprintln(stdout, "The copy is in "+args[3]+".")
			return 0
		}
	default:
		fmt.Fprintln(stderr, "Invalid native broker configuration")
		return 2
	}
	var failed *hostaccounts.BackupError
	switch {
	case errors.As(err, &failed):
		fmt.Fprintln(stderr, "The backup storage could not be read. "+failed.Step+": "+failed.Detail)
	case errors.Is(err, hostaccounts.ErrConflict):
		fmt.Fprintln(stderr, "The broker is running. Stop it first: systemctl stop sifruno sifruno-broker")
	case errors.Is(err, hostaccounts.ErrNotFound):
		fmt.Fprintln(stderr, "The backup storage holds no copy with that ID. --list-server-copies shows the ones it holds.")
	case errors.Is(err, hostaccounts.ErrInvalid):
		fmt.Fprintln(stderr, "Give the copy's whole ID, and a folder that does not exist yet, inside one that only root can change (such as /root/old-server).")
	default:
		fmt.Fprintln(stderr, "The broker's state in the --state folder could not be read, or restic is missing: "+err.Error())
	}
	return 1
}

// restoredState serves sifruno-rollback --restore-state, with no broker
// running on the folder: --check-state DIR --homes DIR says whether a copy of
// the broker's state fits this server's accounts and changes nothing;
// --rebind-state also makes the copy ready to serve them. It answers 0 when
// it fits, 3 with one line an account when it does not, 1 when it cannot
// tell. A hostbroker from before these options answers 2 to them, as this one
// does to anything it does not know.
func restoredState(args []string, stdout, stderr io.Writer, check func(dir, homes string, rebind bool) ([]string, error)) int {
	if len(args) != 4 || args[2] != "--homes" {
		fmt.Fprintln(stderr, "Invalid native broker configuration")
		return 2
	}
	problems, err := check(args[1], args[3], args[0] == "--rebind-state")
	if err != nil {
		fmt.Fprintln(stderr, "The saved broker state could not be read or changed: "+err.Error())
		return 1
	}
	if len(problems) != 0 {
		for _, line := range problems {
			fmt.Fprintln(stdout, line)
		}
		return 3
	}
	return 0
}

// features are the opt-ins that are not part of the pinned broker options.
type features struct {
	webPreview bool
	// second is the second name server (--dns-second), zero without one.
	second hostaccounts.DNSSecond
	// web enables the web operation (--web-user names the user
	// OpenLiteSpeed's workers run as).
	web *hostaccounts.WebOptions
}

func serveBroker(ctx context.Context, opts hostaccounts.BrokerOptions, on features) error {
	var factory hostaccounts.WebPreviewFactory
	if on.webPreview {
		factory = func(provider hostaccounts.SnapshotProvider) hostaccounts.WebPreviewService {
			return hostwebpreview.New(hostwebpreview.BrokerProfile(opts), provider)
		}
	}
	return hostaccounts.RunBrokerWithDNSSecond(ctx, opts, factory, on.web, on.second)
}

func runWithServices(args []string, stdout, stderr io.Writer, probe func(context.Context) hostaccounts.HostPolicyReport, serve func(context.Context, hostaccounts.BrokerOptions) error) int {
	return runWithAllServices(args, stdout, stderr, probe, hostaccounts.CheckBrokerAdmission, serve)
}

func runWithAllServices(args []string, stdout, stderr io.Writer, probe func(context.Context) hostaccounts.HostPolicyReport, admission func(context.Context, hostaccounts.BrokerOptions) hostaccounts.BrokerAdmissionReport, serve func(context.Context, hostaccounts.BrokerOptions) error) int {
	return runWithPreviewServices(args, stdout, stderr, probe, admission, func(ctx context.Context, opts hostaccounts.BrokerOptions, _ features) error { return serve(ctx, opts) })
}

func runWithPreviewServices(args []string, stdout, stderr io.Writer, probe func(context.Context) hostaccounts.HostPolicyReport, admission func(context.Context, hostaccounts.BrokerOptions) hostaccounts.BrokerAdmissionReport, serve func(context.Context, hostaccounts.BrokerOptions, features) error) int {
	if len(args) > 0 && args[0] == "--check-startup" {
		opts, ok := startupOptions(args[1:])
		if !ok {
			fmt.Fprintln(stderr, "Invalid native broker configuration")
			return 2
		}
		// The deadline is cooperative: synchronous metadata probes are not
		// preempted. Cancellation causes the report to discard partial checks.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		report := admission(ctx, opts)
		if json.NewEncoder(stdout).Encode(report) != nil {
			fmt.Fprintln(stderr, "Unable to write native broker startup admission report")
			return 1
		}
		if !report.Supported {
			return 1
		}
		return 0
	}
	// This diagnostic is standalone. Reject diagnostic tokens before flag.Parse
	// can consume one as the value of a serving option.
	if len(args) == 1 && args[0] == "--check-host" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		report := probe(ctx)
		if json.NewEncoder(stdout).Encode(report) != nil {
			fmt.Fprintln(stderr, "Unable to write native host policy report")
			return 1
		}
		if !report.Supported {
			return 1
		}
		return 0
	}
	for _, arg := range args {
		key, _, _ := strings.Cut(arg, "=")
		if key == "--check-host" || key == "-check-host" || key == "--check-startup" || key == "-check-startup" {
			fmt.Fprintln(stderr, "Invalid native broker configuration")
			return 2
		}
	}
	f := flag.NewFlagSet("hostbroker", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	opts := hostaccounts.BrokerOptions{}
	var webPreview bool
	var webUser string
	f.BoolVar(&webPreview, "web-preview", false, "Opt in to named native web configuration preview; no activation")
	f.StringVar(&webUser, "web-user", "", "Enable the web operation; the user OpenLiteSpeed's workers run as, which reads public_html (`workerUser` in httpd_config.conf, or `user` without it)")
	panelHost := f.String("panel-host", "", "The panel's --panel-host value; with --web-user, port 80 serves its DNS names for the panel's certificate challenges only")
	containers := f.Bool("containers", false, "With --web-user, an admin may set up an app in a container (rootless Podman) on a website")
	firewall := f.Bool("waf", false, "With --web-user, an admin may turn on the web application firewall the installer's --waf put on the server (off until then)")
	webmailHost := f.String("webmail-host", "", "The mail server's own name, where webmail runs; with --web-user, ports 80 and 443 serve the installer's webmail vhost there")
	var second hostaccounts.DNSSecond
	f.StringVar(&second.Address, "dns-second", "", "The second name server's public IPv4 address; the zones are then listed for it in a catalog zone")
	f.StringVar(&second.Name, "dns-second-name", "", "With --dns-second, the name server name that is the second server's own")
	f.StringVar(&opts.StateDir, "state", "", "New dedicated root-only broker state")
	f.StringVar(&opts.SocketPath, "socket", "", "Exclusive absolute Unix socket")
	f.StringVar(&opts.HomesDir, "homes", "", "Dedicated managed home parent")
	uid := f.Uint("controller-uid", 0, "Existing non-root controller UID")
	f.BoolVar(&opts.ProtectSignins, "protect-signins", false, "Turn sign-in blocking (fail2ban) on at the first start where no admin has chosen; the installer's --protect-signins")
	f.BoolVar(&opts.PanelPublic, "panel-public", false, "The panel's HTTPS port (8443) is open to other computers, so sign-in blocking covers it and turning the firewall on opens it; the installer passes it with every --panel-host")
	if f.Parse(args) != nil || f.NArg() != 0 || *uid == 0 || uint64(*uid) > uint64(^uint32(0)) {
		fmt.Fprintln(stderr, "Invalid native broker configuration")
		return 2
	}
	opts.ControllerUID = uint32(*uid)
	if !second.Valid() {
		fmt.Fprintln(stderr, "Invalid native broker configuration")
		return 2
	}
	on := features{webPreview: webPreview, second: second}
	panelHosts := panelDNSNames(*panelHost)
	if ((*panelHost != "" || *webmailHost != "" || *containers || *firewall) && webUser == "") || !hostaccounts.ValidPanelHosts(panelHosts) || !hostaccounts.ValidWebmailHost(*webmailHost) {
		fmt.Fprintln(stderr, "Invalid native broker configuration")
		return 2
	}
	if webUser != "" {
		on.web = &hostaccounts.WebOptions{ServerUser: webUser, PanelHosts: panelHosts, WebmailHost: *webmailHost, Containers: *containers, Firewall: *firewall}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if serve(ctx, opts, on) != nil {
		fmt.Fprintln(stderr, "Native broker unavailable or recovery required")
		return 1
	}
	return 0
}

// panelDNSNames reads the panel's --panel-host value as the panel does
// (comma-separated, trimmed, lower-cased) and keeps its DNS names once each,
// counting a www. form as its name, as OpenLiteSpeed maps them. An IP
// address is left out: no vhost maps it. What is kept is checked by the
// caller, so anything that is not a plain name refuses the configuration.
func panelDNSNames(value string) []string {
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.Split(value, ",") {
		h := strings.ToLower(strings.TrimSpace(part))
		if h == "" || net.ParseIP(h) != nil {
			continue
		}
		key := strings.TrimPrefix(h, "www.")
		if !seen[key] {
			seen[key] = true
			out = append(out, h)
		}
	}
	return out
}

func startupOptions(args []string) (hostaccounts.BrokerOptions, bool) {
	opts := hostaccounts.BrokerOptions{}
	if len(args) != 8 {
		return opts, false
	}
	seen := map[string]bool{}
	for i := 0; i < len(args); i += 2 {
		key, value := args[i], args[i+1]
		if seen[key] || value == "" || strings.HasPrefix(value, "-") {
			return opts, false
		}
		seen[key] = true
		switch key {
		case "--state":
			opts.StateDir = value
		case "--socket":
			opts.SocketPath = value
		case "--homes":
			opts.HomesDir = value
		case "--controller-uid":
			for _, c := range value {
				if c < '0' || c > '9' {
					return opts, false
				}
			}
			uid, e := strconv.ParseUint(value, 10, 32)
			if e != nil || uid == 0 {
				return opts, false
			}
			opts.ControllerUID = uint32(uid)
		default:
			return opts, false
		}
	}
	return opts, true
}
