package api

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
)

// Security, Firewall and sign-in blocking (docs/installation.md, The
// firewall): an admin sees whether firewalld runs and what it lets in,
// installs fail2ban and firewalld, turns sign-in blocking on or off, lists
// and unblocks blocked addresses, keeps the never-block list, and turns the
// firewall on. The Panel helper does it (hostaccounts README, Firewall and
// sign-in blocking). These are for an admin's own session only: a
// customer's session is refused by the customer table (adminOnly), a token
// because the address is in no area of tokenAreas.

const securityPath = "/api/v1/security"

const (
	// securityWait bounds a read, securityChangeWait a change: the Panel
	// helper gives one two minutes.
	securityWait       = 30 * time.Second
	securityChangeWait = 3 * time.Minute
)

// SecurityReport is what the page shows.
type SecurityReport struct {
	Firewall        SecurityFirewall  `json:"firewall"`
	Blocking        SecurityBlocking  `json:"blocking"`
	Blocked         []SecurityBlocked `json:"blocked" doc:"The addresses blocked now, soonest end first: at most the first 500 of blocked_total."`
	BlockedTotal    int               `json:"blocked_total" doc:"How many addresses are blocked now, shown or not. The never-block list unblocks every one it covers."`
	NeverBlock      []string          `json:"never_block" doc:"The admin's list of IPv4 addresses and networks that are never blocked."`
	ServerAddresses []string          `json:"server_addresses" doc:"This server's own IPv4 addresses, which are never blocked either."`
	SSHPorts        []int             `json:"ssh_ports" doc:"The ports sshd listens on: those sshd_config names, and those the running sshd listens on. Empty when either could not be read: then the firewall is not turned on."`
	Opens           []string          `json:"opens" doc:"What turning the firewall on lets in, in firewalld's words (a service such as http, or a port such as 8443/tcp)."`
	Install         SecurityInstall   `json:"install"`
	YourAddress     string            `json:"your_address" doc:"The address this request came from, as the panel sees it."`
	YourAddressSafe bool              `json:"your_address_safe" doc:"That address is never blocked: it is loopback, one of this server's, or on the never-block list."`
}

type SecurityFirewall struct {
	Installed bool           `json:"installed"`
	Running   bool           `json:"running"`
	Zone      string         `json:"zone,omitempty" doc:"The default zone, while firewalld runs."`
	Services  []string       `json:"services" doc:"The services the default zone lets in, while firewalld runs."`
	Ports     []string       `json:"ports" doc:"The ports the default zone lets in, while firewalld runs."`
	Zones     []SecurityZone `json:"zones" doc:"Every zone traffic can reach while firewalld runs, the default zone first: the default, and each one firewalld calls active or that an interface or a source is bound to."`
}

type SecurityZone struct {
	Name     string   `json:"name"`
	Default  bool     `json:"default"`
	Services []string `json:"services"`
	Ports    []string `json:"ports"`
}

type SecurityBlocking struct {
	Installed       bool     `json:"installed" doc:"fail2ban is installed."`
	Running         bool     `json:"running" doc:"fail2ban runs."`
	On              bool     `json:"on" doc:"The admin turned sign-in blocking on."`
	Jails           []string `json:"jails" doc:"Sifruno's jails fail2ban runs now."`
	Services        []string `json:"services" doc:"What blocking covers on this server: ssh (and SFTP with it), and panel when it listens on port 8443."`
	MaxRetry        int      `json:"max_retry"`
	FindTimeMinutes int      `json:"find_time_minutes"`
	BanTimeMinutes  int      `json:"ban_time_minutes"`
}

type SecurityBlocked struct {
	Address string    `json:"address"`
	Service string    `json:"service" enum:"ssh,panel"`
	Jail    string    `json:"jail" doc:"fail2ban's jail, for Technical details."`
	Since   time.Time `json:"since"`
	Until   time.Time `json:"until"`
}

type SecurityInstall struct {
	State     string    `json:"state" enum:",running,installed,failed,interrupted"`
	StartedAt time.Time `json:"started_at,omitzero"`
	EndedAt   time.Time `json:"ended_at,omitzero"`
	Detail    string    `json:"detail,omitempty" doc:"The end of dnf's output, when the install failed."`
}

type securityOutput struct{ Body SecurityReport }

type securityEmptyInput struct{ Body struct{} }

// SecuritySigninBody turns sign-in blocking on or off.
type SecuritySigninBody struct {
	On bool `json:"on" doc:"Turn it on: the address this request comes from joins the never-block list."`
}
type securitySigninInput struct{ Body SecuritySigninBody }

// SecurityUnblockBody unblocks one address in one service's jail.
type SecurityUnblockBody struct {
	Address string `json:"address" doc:"One IPv4 address."`
	Service string `json:"service" enum:"ssh,panel"`
}
type securityUnblockInput struct{ Body SecurityUnblockBody }

// SecurityNeverBlockBody is the whole never-block list.
type SecurityNeverBlockBody struct {
	Addresses []string `json:"addresses" doc:"IPv4 addresses and networks (CIDR, /8 or narrower), at most 64. IPv6 is refused."`
}
type securityNeverBlockInput struct{ Body SecurityNeverBlockBody }

func isSecurityPath(p string) bool {
	return p == securityPath || strings.HasPrefix(p, securityPath+"/")
}

// securityFields are the fields each change takes, and no other.
var securityFields = map[string][]wizardField{
	securityPath + "/install":         {},
	securityPath + "/firewall/start":  {},
	securityPath + "/signin-blocking": {{name: "on", flag: true}},
	securityPath + "/unblock":         {{name: "address"}, {name: "service"}},
	securityPath + "/never-block":     {{name: "addresses", texts: true}},
	securityAdviceDismissPath:         {{name: "check"}, {name: "reason"}, {name: "expected_revision", whole: true}},
	securityAdviceBringBackPath:       {{name: "check"}, {name: "expected_revision", whole: true}},
}

func allowedSecurityMutation(r *http.Request) bool {
	_, ok := securityFields[r.URL.Path]
	return r.Method == http.MethodPost && ok
}

const (
	securityOff     = "The panel does not run with the Panel helper here, so it cannot show or change the firewall."
	securitySilent  = "The Panel helper did not answer. Wait a minute, then try again. If it keeps failing, check the sifruno-broker service on the server."
	securityNotSure = "The Panel helper did not answer, so the panel cannot tell whether the change was made. Reload this page in a minute to see how things are."
	securityAdmin   = "Only an admin of this server can change the firewall, so nothing was done. Sign in as an admin, then try again."
)

func securityService(ctx context.Context, o Options) hostaccounts.SecurityService {
	if o.Accounts == nil || brokerNotConfigured(ctx, o.Accounts) {
		return nil
	}
	service, _ := o.Accounts.(hostaccounts.SecurityService)
	return service
}

// yourAddress is the address the request came from, as an address.
func yourAddress(ctx context.Context) string {
	h, _ := ctx.Value(requestHostKey{}).(requestHost)
	a, err := netip.ParseAddr(h.from)
	if err != nil {
		return ""
	}
	return a.Unmap().String()
}

func registerSecurity(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "get-security", Method: http.MethodGet, Path: securityPath,
		Summary:     "The firewall and sign-in blocking",
		Description: "An admin's own session only (a customer's: 403; an API token: 403). Whether firewalld runs and what its default zone lets in, whether sign-in blocking is on, every blocked address, and the never-block list."},
		func(ctx context.Context, _ *struct{}) (*securityOutput, error) {
			service := securityService(ctx, o)
			if service == nil {
				return nil, huma.Error503ServiceUnavailable(securityOff)
			}
			if p, admitted := requestPrincipal(ctx); !admitted || p.Restricted() {
				return nil, huma.Error403Forbidden("Only an admin of this server can see the firewall. Sign in as an admin, then try again.")
			}
			read, cancel := context.WithTimeout(ctx, securityWait)
			defer cancel()
			st, err := service.SecurityState(read)
			if err != nil {
				return nil, huma.Error503ServiceUnavailable(securitySilent, technicalError(err))
			}
			return &securityOutput{Body: securityReport(ctx, st)}, nil
		})

	huma.Register(a, huma.Operation{OperationID: "install-security", Method: http.MethodPost, Path: securityPath + "/install", MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true,
		Summary:     "Install fail2ban and firewalld",
		Description: "An admin's own session, with Origin and the CSRF header. Starts dnf in the background and answers at once; read GET /api/v1/security until install.state is no longer running. 409 while an install runs."},
		func(ctx context.Context, _ *securityEmptyInput) (*securityOutput, error) {
			return securityChange(ctx, o, func(work context.Context, service hostaccounts.SecurityService, actor string) (hostaccounts.SecurityState, error) {
				return service.InstallSecurity(work, actor)
			})
		})

	huma.Register(a, huma.Operation{OperationID: "set-signin-blocking", Method: http.MethodPost, Path: securityPath + "/signin-blocking", MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true,
		Summary:     "Turn sign-in blocking on or off",
		Description: "An admin's own session, with Origin and the CSRF header. On needs fail2ban installed and the firewall running (409), and adds the address this request comes from to the never-block list. Off removes Sifruno's jails; fail2ban stays installed."},
		func(ctx context.Context, in *securitySigninInput) (*securityOutput, error) {
			return securityChange(ctx, o, func(work context.Context, service hostaccounts.SecurityService, actor string) (hostaccounts.SecurityState, error) {
				return service.SetSigninBlocking(work, hostaccounts.SigninBlockingInput{On: in.Body.On, AdminAddress: yourAddress(ctx)}, actor)
			})
		})

	huma.Register(a, huma.Operation{OperationID: "unblock-address", Method: http.MethodPost, Path: securityPath + "/unblock", MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true,
		Summary:     "Unblock one address",
		Description: "An admin's own session, with Origin and the CSRF header. 404 when that service's jail does not block the address."},
		func(ctx context.Context, in *securityUnblockInput) (*securityOutput, error) {
			return securityChange(ctx, o, func(work context.Context, service hostaccounts.SecurityService, actor string) (hostaccounts.SecurityState, error) {
				return service.Unblock(work, hostaccounts.UnblockInput{Address: in.Body.Address, Service: in.Body.Service}, actor)
			})
		})

	huma.Register(a, huma.Operation{OperationID: "set-never-block", Method: http.MethodPost, Path: securityPath + "/never-block", MaxBodyBytes: 8192, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true,
		Summary:     "Set the addresses that are never blocked",
		Description: "An admin's own session, with Origin and the CSRF header. The whole list, IPv4 only. With blocking on, every blocked address it covers is unblocked."},
		func(ctx context.Context, in *securityNeverBlockInput) (*securityOutput, error) {
			return securityChange(ctx, o, func(work context.Context, service hostaccounts.SecurityService, actor string) (hostaccounts.SecurityState, error) {
				return service.SetNeverBlock(work, hostaccounts.NeverBlockInput{Addresses: in.Body.Addresses}, actor)
			})
		})

	huma.Register(a, huma.Operation{OperationID: "start-firewall", Method: http.MethodPost, Path: securityPath + "/firewall/start", MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true,
		Summary:     "Turn the firewall on",
		Description: "An admin's own session, with Origin and the CSRF header. Opens http, https, the panel's port, DNS and mail where this server has them, and always the SSH ports, then starts firewalld. 409 when the SSH ports cannot be read, or firewalld runs already."},
		func(ctx context.Context, _ *securityEmptyInput) (*securityOutput, error) {
			return securityChange(ctx, o, func(work context.Context, service hostaccounts.SecurityService, actor string) (hostaccounts.SecurityState, error) {
				return service.StartFirewall(work, actor)
			})
		})
}

// securityChange is one change: the Panel helper, the second lock, the
// change's own limit, and its answer in words.
func securityChange(ctx context.Context, o Options, run func(context.Context, hostaccounts.SecurityService, string) (hostaccounts.SecurityState, error)) (*securityOutput, error) {
	service := securityService(ctx, o)
	if service == nil {
		return nil, huma.Error503ServiceUnavailable(securityOff)
	}
	// The second lock: the gate and the customer table already refused
	// anyone but an admin's own session.
	if p, admitted := requestPrincipal(ctx); !admitted || p.Restricted() {
		return nil, huma.Error403Forbidden(securityAdmin)
	}
	work, cancel := context.WithTimeout(ctx, securityChangeWait)
	defer cancel()
	st, err := run(work, service, siteActor(ctx))
	if err != nil {
		return nil, securityProblem(err)
	}
	return &securityOutput{Body: securityReport(ctx, st)}, nil
}

// securityProblem is a change that was refused or failed, in words.
func securityProblem(err error) error {
	var refused *hostaccounts.SecurityRefusedError
	var failed *hostaccounts.SecurityFailedError
	problem := func(status int, code, detail string, technical ...error) error {
		model := huma.ErrorModel{Title: http.StatusText(status), Status: status, Detail: detail}
		for _, e := range technical {
			model.Errors = append(model.Errors, &huma.ErrorDetail{Message: e.Error()})
		}
		return &siteProblem{ErrorModel: model, Code: code}
	}
	switch {
	case errors.As(err, &refused) && refused.Reason == "not_installed":
		return problem(409, "security_not_installed", "fail2ban and firewalld are not installed on this server, so nothing was changed. Install them on this page first.")
	case errors.As(err, &refused) && refused.Reason == "firewall_off":
		return problem(409, "firewall_off", "The firewall is off, and sign-in blocking works through it, so blocking was not turned on. Turn the firewall on first.")
	case errors.As(err, &refused) && refused.Reason == "firewall_on":
		return problem(409, "firewall_on", "The firewall is already on, so nothing was changed. Reload this page to see what it lets in.")
	case errors.As(err, &refused) && refused.Reason == "ssh_port_unknown":
		return problem(409, "ssh_port_unknown", "The panel could not read which ports SSH uses, from /etc/ssh/sshd_config and the files it includes or from the running sshd, so nothing was changed: turning the firewall on could lock you out of SSH. Check that those files are there and that only root can change them, then try again.")
	case errors.As(err, &refused) && refused.Reason == "busy":
		return problem(409, "security_busy", "fail2ban and firewalld are being installed now, so nothing more was started. Wait until the install is over; this page shows when.")
	case errors.As(err, &failed) && failed.Step == "rollback":
		return problem(500, "firewall_left_running", "The firewall had to be stopped again because it could shut SSH out, and the panel could not stop it. It may still be running. Keep any SSH session you have open, and on the server run systemctl disable --now firewalld.service, then reload this page.", errors.New(failed.Detail))
	case errors.As(err, &failed) && failed.Step == "firewall":
		return problem(422, "firewall_not_started", "firewalld could not start, so the panel stopped it again and the server is as it was. Technical details has what systemctl said: check firewalld's log on the server, then try again.", errors.New(failed.Detail))
	case errors.As(err, &failed) && failed.Step == "verify":
		return problem(422, "firewall_stopped", "The firewall started without letting SSH in, so the panel stopped it again at once. The server is as it was. Check the firewall's settings on the server, then try again.", errors.New(failed.Detail))
	case errors.As(err, &failed) && failed.Step == "open":
		return problem(422, "firewall_not_started", "The panel could not open the ports the firewall must let in, so it did not turn the firewall on. The server is as it was. Technical details has what firewalld said.", errors.New(failed.Detail))
	case errors.As(err, &failed) && failed.Step == "unblock":
		return problem(422, "unblock_failed", "fail2ban could not unblock the address, so it stays blocked. Technical details has what fail2ban said; try again in a minute.", errors.New(failed.Detail))
	case errors.As(err, &failed):
		return problem(422, "signin_blocking_failed", "fail2ban could not load Sifruno's settings, so sign-in blocking stays as it was. Technical details has what it said: check fail2ban's log on the server, then try again.", errors.New(failed.Step+": "+failed.Detail))
	case errors.Is(err, hostaccounts.ErrNotFound):
		return problem(404, "not_blocked", "That address is not blocked now, so nothing was changed. Reload this page to see the blocked addresses.")
	case errors.Is(err, hostaccounts.ErrInvalid):
		return problem(422, "invalid_address", "An address is not one the panel can use, so nothing was changed. Use IPv4 addresses such as 203.0.113.5, or networks such as 203.0.113.0/24 (/8 or narrower); IPv6 is not supported yet.")
	}
	return huma.Error503ServiceUnavailable(securityNotSure, technicalError(err))
}

// securityReport puts the Panel helper's answer into the page's.
func securityReport(ctx context.Context, st hostaccounts.SecurityState) SecurityReport {
	out := SecurityReport{
		Firewall: SecurityFirewall{Installed: st.Firewall.Installed, Running: st.Firewall.Running, Zone: st.Firewall.Zone, Services: st.Firewall.Services, Ports: st.Firewall.Ports,
			Zones: make([]SecurityZone, len(st.Firewall.Zones))},
		Blocking: SecurityBlocking(st.Blocking),
		Blocked:  make([]SecurityBlocked, len(st.Blocked)), BlockedTotal: st.BlockedTotal, NeverBlock: st.NeverBlock, ServerAddresses: st.ServerAddresses,
		SSHPorts: st.SSHPorts, Opens: st.Opens,
		Install:     SecurityInstall{State: st.Install.State, StartedAt: st.Install.StartedAt, EndedAt: st.Install.EndedAt, Detail: st.Install.Detail},
		YourAddress: yourAddress(ctx),
	}
	for i, b := range st.Blocked {
		out.Blocked[i] = SecurityBlocked(b)
	}
	for i, z := range st.Firewall.Zones {
		out.Firewall.Zones[i] = SecurityZone(z)
	}
	if a, err := netip.ParseAddr(out.YourAddress); err == nil {
		out.YourAddressSafe = a.IsLoopback() || slices.Contains(st.ServerAddresses, out.YourAddress)
		for _, entry := range st.NeverBlock {
			if p, err := netip.ParsePrefix(entry); err == nil && p.Contains(a) || entry == out.YourAddress {
				out.YourAddressSafe = true
			}
		}
	}
	return out
}
