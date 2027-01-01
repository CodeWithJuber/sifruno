package hostaccounts

import "context"

// Firewall reads the server's firewall setting. What comes back is checked
// again here, as for every answer.
func (c *client) Firewall(ctx context.Context) (Firewall, error) {
	var out Firewall
	if err := c.request(ctx, "GET", "/v1/firewall", nil, &out); err != nil {
		return Firewall{}, err
	}
	if !validFirewall(out) {
		return Firewall{}, ErrUnavailable
	}
	return out, nil
}

// SetFirewall turns the firewall on or off for the server or changes its
// mode. A server not set up with it answers ErrFirewallOff, and turning it
// on without its files ErrFirewallMissing; a config the web server's test
// refuses ErrWebRejected, with nothing changed.
func (c *client) SetFirewall(ctx context.Context, in FirewallInput, actor string) (Firewall, error) {
	if !validFirewallInput(in, actor) {
		return Firewall{}, ErrInvalid
	}
	var out Firewall
	err := c.exchange(ctx, c.slow, "POST", "/v1/firewall", struct {
		Input FirewallInput `json:"input"`
		Actor string        `json:"actor"`
	}{in, actor}, maxFirewallRequestBytes, &out, maxResponseBytes)
	if err != nil {
		return Firewall{}, err
	}
	if !validFirewall(out) {
		return Firewall{}, ErrUnavailable
	}
	return out, nil
}

// FirewallEvents reads the requests the firewall last matched on every
// website, newest first.
func (c *client) FirewallEvents(ctx context.Context) (FirewallEvents, error) {
	return c.firewallEvents(ctx, "/v1/firewall/events")
}

// SiteFirewall reads one website's firewall setting.
func (c *client) SiteFirewall(ctx context.Context, id string) (SiteFirewall, error) {
	if !idPattern.MatchString(id) {
		return SiteFirewall{}, ErrInvalid
	}
	var out SiteFirewall
	if err := c.request(ctx, "GET", "/v1/accounts/"+id+"/firewall", nil, &out); err != nil {
		return SiteFirewall{}, err
	}
	if !validSiteFirewall(out) {
		return SiteFirewall{}, ErrUnavailable
	}
	return out, nil
}

// SetSiteFirewall changes one website's firewall setting.
func (c *client) SetSiteFirewall(ctx context.Context, id string, in SiteFirewallInput, actor string) (SiteFirewall, error) {
	if !idPattern.MatchString(id) || !validSiteFirewallInput(in, actor) {
		return SiteFirewall{}, ErrInvalid
	}
	var out SiteFirewall
	err := c.send(ctx, c.slow, "POST", "/v1/accounts/"+id+"/firewall", struct {
		Input SiteFirewallInput `json:"input"`
		Actor string            `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	if err != nil {
		return SiteFirewall{}, err
	}
	if !validSiteFirewall(out) {
		return SiteFirewall{}, ErrUnavailable
	}
	return out, nil
}

// SiteFirewallEvents reads the requests the firewall last matched on one
// website, by the host names it answers to.
func (c *client) SiteFirewallEvents(ctx context.Context, id string) (FirewallEvents, error) {
	if !idPattern.MatchString(id) {
		return FirewallEvents{}, ErrInvalid
	}
	return c.firewallEvents(ctx, "/v1/accounts/"+id+"/firewall/events")
}

func (c *client) firewallEvents(ctx context.Context, path string) (FirewallEvents, error) {
	var out FirewallEvents
	if err := c.requestBounded(ctx, "GET", path, nil, &out, maxFirewallAnswer); err != nil {
		return FirewallEvents{}, err
	}
	if !validFirewallEvents(out) {
		return FirewallEvents{}, ErrUnavailable
	}
	return out, nil
}

var _ FirewallService = (*client)(nil)
