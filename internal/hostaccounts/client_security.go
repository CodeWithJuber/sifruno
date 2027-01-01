package hostaccounts

import "context"

// The panel's side of firewall and sign-in blocking (security.go). Each
// input is checked here before it is sent, and each answer again before it
// is used (validSecurityState). A refusal comes back as a
// *SecurityRefusedError and a failure as a *SecurityFailedError.

func (c *client) SecurityState(ctx context.Context) (SecurityState, error) {
	var out SecurityState
	if err := c.request(ctx, "GET", "/v1/security", nil, &out); err != nil {
		return SecurityState{}, err
	}
	return checkedSecurityState(out, nil)
}

func (c *client) securityChange(ctx context.Context, path string, input any, actor string) (SecurityState, error) {
	var out SecurityState
	err := c.send(ctx, c.slow, "POST", path, struct {
		Input any    `json:"input"`
		Actor string `json:"actor"`
	}{input, actor}, &out, maxResponseBytes)
	return checkedSecurityState(out, err)
}

func checkedSecurityState(out SecurityState, err error) (SecurityState, error) {
	if err != nil {
		return SecurityState{}, err
	}
	if !validSecurityState(out) {
		return SecurityState{}, ErrUnavailable
	}
	return out, nil
}

// InstallSecurity starts the install and answers at once, with the
// install's state "running"; read SecurityState until it ends.
func (c *client) InstallSecurity(ctx context.Context, actor string) (SecurityState, error) {
	if !validText(actor, 120) {
		return SecurityState{}, ErrInvalid
	}
	return c.securityChange(ctx, "/v1/security/install", struct{}{}, actor)
}

func (c *client) SetSigninBlocking(ctx context.Context, in SigninBlockingInput, actor string) (SecurityState, error) {
	if !validSigninBlocking(in, actor) {
		return SecurityState{}, ErrInvalid
	}
	return c.securityChange(ctx, "/v1/security/signin-blocking", in, actor)
}

// Unblock unblocks one address; one the jail does not block is ErrNotFound.
func (c *client) Unblock(ctx context.Context, in UnblockInput, actor string) (SecurityState, error) {
	if !validUnblock(in, actor) {
		return SecurityState{}, ErrInvalid
	}
	return c.securityChange(ctx, "/v1/security/unblock", in, actor)
}

func (c *client) SetNeverBlock(ctx context.Context, in NeverBlockInput, actor string) (SecurityState, error) {
	if !validNeverBlock(in, actor) {
		return SecurityState{}, ErrInvalid
	}
	return c.securityChange(ctx, "/v1/security/never-block", in, actor)
}

func (c *client) StartFirewall(ctx context.Context, actor string) (SecurityState, error) {
	if !validText(actor, 120) {
		return SecurityState{}, ErrInvalid
	}
	return c.securityChange(ctx, "/v1/security/firewall/start", struct{}{}, actor)
}

var _ SecurityService = (*client)(nil)
