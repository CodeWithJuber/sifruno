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

func registerPHPVersions(a huma.API, o Options) {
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
