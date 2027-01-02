package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/olsweb"
)

// The web application firewall (docs/architecture.md, Security): an admin
// turns it on for the server and chooses Detect only or Block, and sees the
// requests it last matched on every website; on a website's page the admin
// and the website's customer turn it off for that website, leave rules out,
// and see that website's matched requests. The Panel helper keeps the
// settings and renders them (hostaccounts README, Web application
// firewall). The server's routes are adminOnly in the customer table, the
// website's ownWebsite.

const (
	firewallPath       = "/api/v1/websites/firewall"
	firewallEventsPath = firewallPath + "/events"
	siteFirewallRoute  = "/api/v1/websites/sites/{account_id}/firewall"
)

const (
	firewallOff       = "The web application firewall is not set up on this server, so nothing was changed. Whoever runs the server can add it by running the installer again with --waf."
	firewallMissing   = "The firewall's module or rule set is missing from the server, so the firewall stayed off. Run the installer again with --waf, then try again."
	firewallSilent    = "The Panel helper did not answer, so the firewall could not be read. Wait a minute, then try again. If it keeps failing, check the sifruno-broker service on the server."
	firewallRejected  = "The web server's configuration test failed with this firewall setting, so nothing changed. Ask whoever runs this server to check the web server's error log."
	firewallStale     = "The firewall setting changed after the page loaded it, so nothing changed. Reload the page, check the setting, then try again."
	firewallRulesForm = "Rule IDs are numbers from the rule set's attack and response rules (911000 to 944999 and 950000 to 956999), each once, at most 50. Nothing was changed."
	firewallModeForm  = "Choose detect (only log what the firewall matches) or block (refuse it). Nothing was changed."
	firewallLocked    = "Only an admin of this server can change the firewall on a website now, so nothing was changed. Ask your host to make the change for you."
	firewallReason    = "Changed on the panel's Security page"
	siteFirewallWhy   = "Changed on the website's Security section"
)

// FirewallReport is the server's setting.
type FirewallReport struct {
	Offered            bool   `json:"offered" doc:"The server was set up with the firewall (the installer's --waf). Without it nothing here can change."`
	Ready              bool   `json:"ready" doc:"The firewall's module and rule set are on the server."`
	Enabled            bool   `json:"enabled" doc:"On for the server. Off until an admin turns it on."`
	Mode               string `json:"mode" enum:"detect,block" doc:"detect: requests the rules match are logged and let through. block: they are refused with 403 and logged."`
	RuleSet            string `json:"rule_set" doc:"The rule set, at paranoia level 1."`
	CustomersMayChange bool   `json:"customers_may_change" doc:"Customers and resellers may change the firewall on their own websites. On until an admin turns it off; while it is off their changes are refused (403) and an admin still can."`
	Revision           uint64 `json:"revision" doc:"Send it back as expected_revision with a change."`
}

// FirewallChangeBody turns the firewall on or off, or changes its mode or
// the customers' setting.
type FirewallChangeBody struct {
	Enabled            bool   `json:"enabled"`
	Mode               string `json:"mode" enum:"detect,block"`
	CustomersMayChange *bool  `json:"customers_may_change,omitempty" doc:"Left out: unchanged."`
	ExpectedRevision   uint64 `json:"expected_revision"`
}

// SiteFirewallReport is one website's setting, with the server's.
type SiteFirewallReport struct {
	Offered       bool   `json:"offered" doc:"The server was set up with the firewall."`
	ServerEnabled bool   `json:"server_enabled" doc:"The firewall is on for the server. While it is off, this website's setting is kept for when it is on."`
	ServerMode    string `json:"server_mode" enum:"detect,block"`
	ServerReady   bool   `json:"server_ready" doc:"The firewall's module and rule set are on the server. While the firewall is on and they are not, it checks no request."`
	CanChange     bool   `json:"can_change" doc:"The session asking may change this setting: an admin always, a customer's or reseller's session while the admin lets customers change the firewall (customers_may_change on the server's setting)."`
	Off           bool   `json:"off" doc:"The firewall is off for this website."`
	RulesOff      []int  `json:"rules_off" doc:"Rules of the rule set left out for this website, by ID."`
	WordPress     bool   `json:"wordpress" doc:"The rule set's WordPress exclusions are on for this website, so WordPress's own admin and editor are not refused. On by default for a WordPress website."`
	Revision      uint64 `json:"revision" doc:"The setting's own revision (not the website's). Send it back as expected_revision."`
}

// SiteFirewallChangeBody changes one website's setting.
type SiteFirewallChangeBody struct {
	Off              bool   `json:"off"`
	RulesOff         []int  `json:"rules_off" maxItems:"50"`
	WordPress        *bool  `json:"wordpress,omitempty" doc:"Left out: unchanged."`
	ExpectedRevision uint64 `json:"expected_revision"`
}

// FirewallEventReport is one request the firewall matched.
type FirewallEventReport struct {
	At        time.Time           `json:"at"`
	AccountID string              `json:"account_id,omitempty" doc:"The website it was for; left out when its host name is no website's."`
	Website   string              `json:"website,omitempty" doc:"That website's main domain."`
	Host      string              `json:"host" doc:"The host name the visitor asked for."`
	Address   string              `json:"address" doc:"The visitor's address."`
	Method    string              `json:"method" doc:"Empty where the log does not have it."`
	Path      string              `json:"path" doc:"The address on the website, query included, cut short; the value of a query argument whose name says it holds a secret is [hidden]. Empty where the log does not have it."`
	Status    int                 `json:"status" doc:"0 where the log does not have it."`
	Blocked   bool                `json:"blocked" doc:"Refused. False where the request went on: in Detect only, or under the rule set's score limit."`
	RuleID    int                 `json:"rule_id" doc:"The rule that matched first, not counting the rule set's score rules. 0 with summary."`
	Message   string              `json:"message" doc:"That rule's message, in the rule set's words. Empty with summary."`
	Rules     []FirewallRuleMatch `json:"rules" doc:"Every rule it matched. Empty with summary."`
	Summary   bool                `json:"summary,omitempty" doc:"The log kept no rule's message for this request: it matched so many rules that their messages could fill the log."`
	ID        string              `json:"id" doc:"The firewall's own ID of the request."`
}

type FirewallRuleMatch struct {
	ID      int    `json:"id"`
	Message string `json:"message"`
	Matched string `json:"matched,omitempty" doc:"The part of the request it matched, cut short. The value of a cookie, of the Cookie, Authorization and Proxy-Authorization headers, and of an argument or header whose name says it holds a secret is [hidden]; the variable's name stays."`
}

type FirewallEventsReport struct {
	Items []FirewallEventReport `json:"items" doc:"The recent matched requests the Panel helper keeps, newest first: at most 100 for the server, 50 for one website."`
	More  bool                  `json:"more" doc:"Older matched requests are in the firewall's log on the server, or some could not be read."`
}

type firewallOutput struct{ Body FirewallReport }
type firewallChangeInput struct{ Body FirewallChangeBody }
type siteFirewallOutput struct{ Body SiteFirewallReport }
type siteFirewallChangeInput struct {
	AccountID string `path:"account_id"`
	Body      SiteFirewallChangeBody
}
type firewallEventsOutput struct{ Body FirewallEventsReport }

// firewallService is the Panel helper's side, or nil for a panel that runs
// without it.
func firewallService(ctx context.Context, o Options) hostaccounts.FirewallService {
	if o.Accounts == nil || brokerNotConfigured(ctx, o.Accounts) {
		return nil
	}
	service, _ := o.Accounts.(hostaccounts.FirewallService)
	return service
}

func firewallError(err error) error {
	technical := errors.New("account service: " + err.Error())
	switch {
	case errors.Is(err, hostaccounts.ErrFirewallOff):
		return huma.Error409Conflict(firewallOff, technical)
	case errors.Is(err, hostaccounts.ErrFirewallMissing):
		return huma.Error409Conflict(firewallMissing, technical)
	case errors.Is(err, hostaccounts.ErrConflict):
		return huma.Error409Conflict(firewallStale, technical)
	case errors.Is(err, hostaccounts.ErrWebRejected):
		return huma.Error422UnprocessableEntity(firewallRejected, technical)
	case errors.Is(err, hostaccounts.ErrNotFound):
		return huma.Error404NotFound(websiteNotFound, technical)
	case errors.Is(err, hostaccounts.ErrBusy):
		return serverBusy(err)
	case errors.Is(err, hostaccounts.ErrRecovery):
		return huma.Error503ServiceUnavailable(websiteRecovery, technical)
	default:
		return huma.Error503ServiceUnavailable(firewallSilent, technical)
	}
}

func firewallReport(f hostaccounts.Firewall) FirewallReport {
	return FirewallReport{Offered: f.Offered, Ready: f.Ready, Enabled: f.Enabled, Mode: f.Mode, RuleSet: f.RuleSet, CustomersMayChange: f.CustomersMayChange, Revision: f.Revision}
}

// firewallHosts names the website each host name is for: its domains, with
// and without www.
func firewallHosts(sites []Website) map[string]Website {
	out := map[string]Website{}
	for _, site := range sites {
		names := []string{site.Domain}
		for _, a := range site.Aliases {
			names = append(names, a.Name)
		}
		for _, d := range names {
			d = strings.TrimPrefix(strings.ToLower(d), "www.")
			out[d], out["www."+d] = site, site
		}
	}
	return out
}

// firewallScoreRules are the rule set's rules that add up the others'
// scores and refuse; the rule that says why is another.
func firewallScoreRule(id int) bool {
	return id >= 949000 && id < 950000 || id >= 959000 && id < 960000 || id >= 980000 && id < 981000
}

func firewallEventsReport(e hostaccounts.FirewallEvents, hosts map[string]Website) FirewallEventsReport {
	out := FirewallEventsReport{Items: []FirewallEventReport{}, More: e.More}
	for _, v := range e.Items {
		item := FirewallEventReport{At: v.At, Host: v.Host, Address: v.Address, Method: v.Method, Path: v.URI, Status: v.Status, Blocked: !v.Detected, Summary: v.Summary, ID: v.ID, Rules: []FirewallRuleMatch{}}
		if site, ok := hosts[v.Host]; ok {
			item.AccountID, item.Website = site.AccountID, site.Domain
		}
		for _, r := range v.Rules {
			item.Rules = append(item.Rules, FirewallRuleMatch{ID: r.ID, Message: r.Message, Matched: r.Data})
			if item.RuleID == 0 && !firewallScoreRule(r.ID) {
				item.RuleID, item.Message = r.ID, r.Message
			}
		}
		if item.RuleID == 0 && len(v.Rules) > 0 {
			item.RuleID, item.Message = v.Rules[0].ID, v.Rules[0].Message
		}
		out.Items = append(out.Items, item)
	}
	return out
}

func registerFirewall(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "get-firewall", Method: http.MethodGet, Path: firewallPath,
		Summary: "The web application firewall's setting for the server", Description: "An admin only (a customer's session: 403)."},
		func(ctx context.Context, _ *struct{}) (*firewallOutput, error) {
			service := firewallService(ctx, o)
			if service == nil {
				return nil, huma.Error503ServiceUnavailable(firewallOff)
			}
			f, err := service.Firewall(ctx)
			if err != nil {
				return nil, firewallError(err)
			}
			return &firewallOutput{Body: firewallReport(f)}, nil
		})
	huma.Register(a, huma.Operation{OperationID: "set-firewall", Method: http.MethodPost, Path: firewallPath, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true,
		Summary: "Turn the web application firewall on or off, or change its mode", Description: "An admin only. Turning it on also turns the rule set's WordPress exclusions on for every WordPress website."},
		func(ctx context.Context, in *firewallChangeInput) (*firewallOutput, error) {
			service := firewallService(ctx, o)
			switch {
			case service == nil:
				return nil, huma.Error503ServiceUnavailable(firewallOff)
			case in.Body.Mode != olsweb.WAFDetect && in.Body.Mode != olsweb.WAFBlock:
				return nil, huma.Error422UnprocessableEntity(firewallModeForm)
			case in.Body.ExpectedRevision == 0:
				return nil, huma.Error422UnprocessableEntity("expected_revision must be the revision the setting had.")
			}
			wordpress := []string{}
			if in.Body.Enabled {
				sites, err := listWebsites(ctx, o)
				if err != nil {
					return nil, err
				}
				for _, site := range sites {
					if site.Kind == "wordpress" && site.State != partlyDeleted {
						wordpress = append(wordpress, site.AccountID)
					}
				}
			}
			changeCtx, cancel := context.WithTimeout(ctx, websiteChangeLimit)
			defer cancel()
			on := in.Body.Enabled
			f, err := service.SetFirewall(changeCtx, hostaccounts.FirewallInput{Enabled: &on, Mode: in.Body.Mode, CustomersMayChange: in.Body.CustomersMayChange, WordPressSites: wordpress, ExpectedRevision: in.Body.ExpectedRevision, Reason: firewallReason}, siteActor(ctx))
			if err != nil {
				return nil, firewallError(err)
			}
			return &firewallOutput{Body: firewallReport(f)}, nil
		})
	huma.Register(a, huma.Operation{OperationID: "get-firewall-events", Method: http.MethodGet, Path: firewallEventsPath,
		Summary: "The requests the web application firewall last matched, on every website", Description: "An admin only. At most the last 100, newest first."},
		func(ctx context.Context, _ *struct{}) (*firewallEventsOutput, error) {
			service := firewallService(ctx, o)
			if service == nil {
				return nil, huma.Error503ServiceUnavailable(firewallOff)
			}
			events, err := service.FirewallEvents(ctx)
			if err != nil {
				return nil, firewallError(err)
			}
			sites, err := listWebsites(ctx, o)
			if err != nil {
				return nil, err
			}
			return &firewallEventsOutput{Body: firewallEventsReport(events, firewallHosts(sites))}, nil
		})

	target := func(ctx context.Context, id string) (hostaccounts.FirewallService, Website, error) {
		site, _, err := findWebsite(ctx, o, id)
		if err != nil {
			return nil, site, err
		}
		service := firewallService(ctx, o)
		switch {
		case site.State == partlyDeleted:
			return nil, site, huma.Error409Conflict(websitePartly)
		case service == nil:
			return nil, site, huma.Error503ServiceUnavailable(firewallOff)
		}
		return service, site, nil
	}
	// customerLocked: the session is a customer's or reseller's (or an
	// admin's viewing the panel as one), and the admin has turned off
	// customers' changes to the firewall. An admin's own session is never
	// locked.
	customerLocked := func(ctx context.Context, server hostaccounts.Firewall) bool {
		p, admitted := requestPrincipal(ctx)
		return (!admitted || p.Restricted()) && !server.CustomersMayChange
	}
	siteReport := func(ctx context.Context, service hostaccounts.FirewallService, f hostaccounts.SiteFirewall) (*siteFirewallOutput, error) {
		server, err := service.Firewall(ctx)
		if err != nil {
			return nil, firewallError(err)
		}
		return &siteFirewallOutput{Body: SiteFirewallReport{Offered: server.Offered, ServerEnabled: server.Enabled, ServerMode: server.Mode, ServerReady: server.Ready, CanChange: !customerLocked(ctx, server), Off: f.Off, RulesOff: slices.Clone(f.RulesOff), WordPress: f.WordPress, Revision: f.Revision}}, nil
	}
	huma.Register(a, huma.Operation{OperationID: "get-website-firewall", Method: http.MethodGet, Path: siteFirewallRoute, SkipValidateParams: true,
		Summary: "The web application firewall's setting for one website"},
		func(ctx context.Context, in *websiteInput) (*siteFirewallOutput, error) {
			service, site, err := target(ctx, in.AccountID)
			if err != nil {
				return nil, err
			}
			f, err := service.SiteFirewall(ctx, site.AccountID)
			if err != nil {
				return nil, firewallError(err)
			}
			return siteReport(ctx, service, f)
		})
	huma.Register(a, huma.Operation{OperationID: "set-website-firewall", Method: http.MethodPost, Path: siteFirewallRoute, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary: "Turn the web application firewall off or on for one website, or leave rules out", Description: "A customer's or reseller's session only while the server's setting has customers_may_change (403 otherwise); an admin always."},
		func(ctx context.Context, in *siteFirewallChangeInput) (*siteFirewallOutput, error) {
			service, site, err := target(ctx, in.AccountID)
			if err != nil {
				return nil, err
			}
			server, err := service.Firewall(ctx)
			if err != nil {
				return nil, firewallError(err)
			}
			if customerLocked(ctx, server) {
				return nil, huma.Error403Forbidden(firewallLocked)
			}
			b := in.Body
			rules := slices.Clone(b.RulesOff)
			if rules == nil {
				rules = []int{}
			}
			seen := map[int]bool{}
			for _, id := range rules {
				if !olsweb.WAFRuleAllowed(id) || seen[id] {
					return nil, huma.Error422UnprocessableEntity(firewallRulesForm, &huma.ErrorDetail{Location: "body.rules_off", Message: "not a rule ID that can be left out"})
				}
				seen[id] = true
			}
			if len(rules) > olsweb.MaxWAFRulesOff {
				return nil, huma.Error422UnprocessableEntity(firewallRulesForm)
			}
			if b.ExpectedRevision == 0 {
				return nil, huma.Error422UnprocessableEntity("expected_revision must be the revision the setting had.")
			}
			now, err := service.SiteFirewall(ctx, site.AccountID)
			if err != nil {
				return nil, firewallError(err)
			}
			wordpress := now.WordPress
			if b.WordPress != nil {
				wordpress = *b.WordPress
			}
			off := b.Off
			changeCtx, cancel := context.WithTimeout(ctx, websiteChangeLimit)
			defer cancel()
			f, err := service.SetSiteFirewall(changeCtx, site.AccountID, hostaccounts.SiteFirewallInput{Off: &off, RulesOff: rules, WordPress: &wordpress, ExpectedRevision: b.ExpectedRevision, Reason: siteFirewallWhy}, siteActor(ctx))
			if err != nil {
				return nil, firewallError(err)
			}
			return siteReport(ctx, service, f)
		})
	huma.Register(a, huma.Operation{OperationID: "get-website-firewall-events", Method: http.MethodGet, Path: siteFirewallRoute + "/events", SkipValidateParams: true,
		Summary: "The requests the web application firewall last matched on one website", Description: "At most the last 50, newest first: those whose host name was one of the website's domains when the Panel helper read them."},
		func(ctx context.Context, in *websiteInput) (*firewallEventsOutput, error) {
			service, site, err := target(ctx, in.AccountID)
			if err != nil {
				return nil, err
			}
			events, err := service.SiteFirewallEvents(ctx, site.AccountID)
			if err != nil {
				return nil, firewallError(err)
			}
			hosts := firewallHosts([]Website{site})
			return &firewallEventsOutput{Body: firewallEventsReport(events, hosts)}, nil
		})
}
