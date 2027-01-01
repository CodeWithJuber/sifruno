package hostaccounts

import "context"

// maxServiceLogAnswer bounds a log's answer: every line at its longest, each
// byte written as JSON's longest escape, and the rest of the line's row.
const maxServiceLogAnswer = maxServiceLogLines * (6*(maxServiceLogText+96) + 256)

// HostServices reads what the services websites run on do now. What comes
// back is checked again here (validHostServices).
func (c *client) HostServices(ctx context.Context) (HostServices, error) {
	var out HostServices
	if err := c.request(ctx, "GET", "/v1/services", nil, &out); err != nil {
		return HostServices{}, err
	}
	if !validHostServices(out) {
		return HostServices{}, ErrUnavailable
	}
	return out, nil
}

// RestartService starts one service again and answers what every service
// does once it runs. One not made because of other work comes back as a
// *ServiceBusyError, and one that failed as a *ServiceRestartError; a
// service this server does not have is ErrNotFound.
func (c *client) RestartService(ctx context.Context, in RestartServiceInput, actor string) (HostServices, error) {
	if !validRestartService(in, actor) {
		return HostServices{}, ErrInvalid
	}
	var out HostServices
	err := c.send(ctx, c.slow, "POST", "/v1/services/restart", struct {
		Input RestartServiceInput `json:"input"`
		Actor string              `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	if err != nil {
		return HostServices{}, err
	}
	if !validHostServices(out) {
		return HostServices{}, ErrUnavailable
	}
	return out, nil
}

// ServiceLog reads the end of one service's log, or with problems its last
// warnings and errors.
func (c *client) ServiceLog(ctx context.Context, service string, problems bool) (ServiceLog, error) {
	if !validServiceLog(service, problems) {
		return ServiceLog{}, ErrInvalid
	}
	what := "/log"
	if problems {
		what = "/problems"
	}
	var out ServiceLog
	if err := c.requestBounded(ctx, "GET", "/v1/services/"+service+what, nil, &out, maxServiceLogAnswer); err != nil {
		return ServiceLog{}, err
	}
	if !validServiceLogAnswer(out, service, problems) {
		return ServiceLog{}, ErrUnavailable
	}
	return out, nil
}

var _ HostServicesService = (*client)(nil)
