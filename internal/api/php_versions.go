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
)

// Installing a PHP version (hostaccounts README, PHP versions): the site's
// Settings page lists the versions installed on this server and lets an
// admin install another one from the broker's fixed list. The broker runs
// dnf for that version's fixed packages and journals it; this route only
// asks, and says what happened in plain words.

const phpInstallPath = "/api/v1/websites/php-versions"

// phpInstallReason is the broker journal's reason for an install asked
// here.
const phpInstallReason = "PHP version installed on a website's Settings page"

// PHPInstallBody names the version to install.
type PHPInstallBody struct {
	Version string `json:"version" enum:"7.4,8.0,8.1,8.2,8.3,8.4" doc:"The PHP version to install, from the list this server can install."`
}
type phpInstallInput struct{ Body PHPInstallBody }

// PHPInstalled is a finished install: the version, and the versions
// installed and installable now.
type PHPInstalled struct {
	Version     string   `json:"version"`
	Installed   []string `json:"installed" doc:"The PHP versions installed on this server now."`
	Installable []string `json:"installable" doc:"The PHP versions this server can still install."`
}
type phpInstallOutput struct{ Body PHPInstalled }

// PHPVersions is what the New website form reads before anything is made:
// the versions installed, those this server can still install, and the
// version an install is running for.
type PHPVersions struct {
	Installed   []string `json:"installed" doc:"The PHP versions installed on this server now."`
	Installable []string `json:"installable" doc:"The PHP versions this server can still install."`
	Installing  string   `json:"installing" doc:"The PHP version an install is running for; empty when none is, or when the account service did not answer."`
}
type phpVersionsOutput struct{ Body PHPVersions }

// phpStatusWait bounds the account service's answer about a running
// install; the installed versions do not need it.
const phpStatusWait = 5 * time.Second

func registerPHPVersions(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "list-php-versions", Method: http.MethodGet, Path: phpInstallPath, SkipValidateParams: true,
		Summary: "List PHP versions", Description: "The PHP versions installed on this server, those it can still install (7.4 to 8.4), and the one an install is running for. A new website asked for with a version that is not installed gets it installed first."},
		func(ctx context.Context, _ *struct{}) (*phpVersionsOutput, error) {
			out := &phpVersionsOutput{}
			out.Body.Installed = installedPHP()
			if p, _ := requestPrincipal(ctx); p.Restricted() {
				// A reseller chooses among what is installed: what else the
				// server could get, or is getting, is the host's to know.
				out.Body.Installable = []string{}
				return out, nil
			}
			out.Body.Installable = slices.DeleteFunc(slices.Clone(websitePHP), func(v string) bool { return slices.Contains(out.Body.Installed, v) })
			if php, ok := o.Accounts.(hostaccounts.PHPService); ok {
				ctx, cancel := context.WithTimeout(ctx, phpStatusWait)
				defer cancel()
				// Only the list's own versions are passed on; an answer that
				// cannot be read leaves the field empty, as with no install.
				if status, err := php.PHPStatus(ctx); err == nil && slices.Contains(websitePHP, status.Installing) {
					out.Body.Installing = status.Installing
				}
			}
			return out, nil
		})

	op := huma.Operation{OperationID: "install-php-version", Method: http.MethodPost, Path: phpInstallPath, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary: "Install a PHP version", Description: "Installs one PHP version from the list this server can install (7.4 to 8.4), with its fixed packages, through the account service. It takes a few minutes; one install runs at a time."}
	huma.Register(a, op, func(ctx context.Context, in *phpInstallInput) (*phpInstallOutput, error) {
		version := in.Body.Version
		php, ok := o.Accounts.(hostaccounts.PHPService)
		installed := installedPHP()
		switch {
		case !ok:
			return nil, huma.Error503ServiceUnavailable(websitesNotSetUp)
		case !slices.Contains(websitePHP, version):
			return nil, huma.Error422UnprocessableEntity("version must be one of " + strings.Join(websitePHP, ", ") + ": the PHP versions this server can install.")
		case slices.Contains(installed, version):
			return nil, huma.Error409Conflict("PHP " + version + " is already installed on this server, so nothing was installed. Change a website to it under PHP version.")
		}
		if _, admitted := requestPrincipal(ctx); !admitted {
			return nil, huma.Error403Forbidden("The panel could not tell who asked, so nothing was installed. Sign in again, then try again.")
		}
		ctx, cancel := context.WithTimeout(ctx, websiteActionWait-time.Minute)
		defer cancel()
		res, err := php.InstallPHP(ctx, hostaccounts.PHPInstallInput{Version: version, Reason: phpInstallReason}, siteActor(ctx))
		var failed *hostaccounts.PHPInstallError
		switch {
		case errors.As(err, &failed):
			return nil, huma.Error422UnprocessableEntity("PHP "+version+" was not installed: the server's package manager (dnf) failed. Check that this server reaches its package repositories (LiteSpeed's, EPEL and Remi), then try again; Technical details has dnf's own words.", errors.New("dnf: "+failed.Detail))
		case errors.Is(err, hostaccounts.ErrConflict):
			return nil, huma.Error409Conflict("Another PHP version is being installed on this server, and one install runs at a time, so nothing was installed. Wait a few minutes, reload the page, then try again.", errors.New("account service: "+err.Error()))
		case errors.Is(err, hostaccounts.ErrInvalid):
			return nil, huma.Error422UnprocessableEntity("The account service refused to install PHP "+version+", so nothing was installed. Update and restart the account service, then try again.", errors.New("account service: "+err.Error()))
		case err != nil:
			return nil, huma.Error503ServiceUnavailable("The account service did not answer, so the panel cannot tell whether PHP "+version+" was installed. Reload the page in a few minutes to see the installed versions.", errors.New("account service: "+err.Error()))
		}
		out := &phpInstallOutput{}
		out.Body.Version, out.Body.Installed = res.Version, installedPHP()
		out.Body.Installable = []string{}
		for _, v := range websitePHP {
			if !slices.Contains(out.Body.Installed, v) {
				out.Body.Installable = append(out.Body.Installable, v)
			}
		}
		return out, nil
	})
}
