package api

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/wizard"
)

const appSitesPath = "/api/v1/websites/apps"

// AppSiteCreateBody is the wizard's request for a website running one of the
// listed apps.
type AppSiteCreateBody struct {
	Domain        string `json:"domain" maxLength:"253" doc:"Lowercase domain name, such as example.com."`
	App           string `json:"app" enum:"joomla,nextcloud" doc:"An app from GET /api/v1/websites/apps."`
	Title         string `json:"title" maxLength:"200" doc:"The website's name, 1 to 200 bytes, for an app whose site_name is true; empty otherwise."`
	AdminUser     string `json:"admin_user" pattern:"^[A-Za-z0-9_@][A-Za-z0-9_.@-]{0,59}$" doc:"The app's admin username, of a length the app takes: admin_user_min to admin_user_max."`
	AdminEmail    string `json:"admin_email" maxLength:"100" doc:"The app's admin email, a plain address."`
	AdminPassword string `json:"admin_password" minLength:"12" maxLength:"128" format:"password" writeOnly:"true" doc:"The app's admin password. Held only in memory, never stored or returned."`
	PHPVersion    string `json:"php_version" enum:"8.1,8.2,8.3,8.4" doc:"PHP version for the site: one the app lists."`
	QuotaMiB      int    `json:"quota_mib,omitempty" minimum:"1024" maximum:"1048576" doc:"Initial disk limit in MiB. Omit for what the app needs at least, or to take the plan's."`
	Plan          string `json:"plan,omitempty" doc:"The ID or name of the plan the website is put on. It must give the disk and memory the app needs. Leave quota_mib out with it. A reseller always gives one of its own, by ID."`
	Customer      string `json:"customer,omitempty" doc:"For a reseller: the username of its customer the website is for. Left out: the website is on the reseller's own list alone. An admin leaves it out."`
}

type appSiteCreateInput struct{ Body AppSiteCreateBody }

// ListedApp is an app New website can install.
type ListedApp struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Maker        string   `json:"maker" doc:"Who publishes the app. The host does not."`
	About        string   `json:"about"`
	Version      string   `json:"version"`
	PHPVersions  []string `json:"php_versions" doc:"The PHP versions the app runs on here."`
	MinDiskMiB   int      `json:"min_disk_mib"`
	MinMemoryMiB int      `json:"min_memory_mib"`
	AdminUserMin int      `json:"admin_user_min"`
	AdminUserMax int      `json:"admin_user_max"`
	SiteName     bool     `json:"site_name" doc:"True when the app asks for the website's name (title)."`
}

type websiteAppsOutput struct {
	Body struct {
		Apps []ListedApp `json:"apps"`
	}
}

// WebsiteApp is the app a website of kind app was made with.
type WebsiteApp struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version" doc:"The version installed. The app updates itself from its own admin pages, so it may be older than what runs."`
}

func websiteApp(j wizard.Job) *WebsiteApp {
	if j.Kind != wizard.KindApp || j.App == nil {
		return nil
	}
	return &WebsiteApp{ID: j.App.ID, Name: j.App.Name, Version: j.App.Version}
}

// appRunsOn reports whether a website may be put on PHP version: any for one
// that is not an app's, or whose app this release no longer lists.
func appRunsOn(a *WebsiteApp, version string) bool {
	if a == nil {
		return true
	}
	app, ok := hostaccounts.AppByID(a.ID)
	return !ok || slices.Contains(app.PHP, version)
}

func appPHPRefused(a *WebsiteApp, version string) string {
	app, _ := hostaccounts.AppByID(a.ID)
	return app.Name + " needs PHP " + strings.Join(app.PHP, " or ") + " and would stop working on PHP " + version + ", so the version was not changed."
}

func registerWebsiteApps(a huma.API, o Options, op func(id, method, path string, status int) huma.Operation) {
	huma.Register(a, op("list-website-apps", http.MethodGet, appSitesPath, http.StatusOK), func(context.Context, *struct{}) (*websiteAppsOutput, error) {
		out := &websiteAppsOutput{}
		for _, app := range hostaccounts.Apps() {
			out.Body.Apps = append(out.Body.Apps, ListedApp{ID: app.ID, Name: app.Name, Maker: app.Maker, About: app.About, Version: app.Version,
				PHPVersions: app.PHP, MinDiskMiB: app.MinDiskMiB, MinMemoryMiB: app.MinMemoryMiB, AdminUserMin: app.AdminUserMin, AdminUserMax: app.AdminUserMax, SiteName: app.SiteName})
		}
		return out, nil
	})
	huma.Register(a, op("create-app-website", http.MethodPost, appSitesPath, http.StatusAccepted), func(ctx context.Context, in *appSiteCreateInput) (*websiteJobOutput, error) {
		// As for WordPress: the handler drops its references to the password
		// when it returns, the job after the install step or its undo.
		defer func() { in.Body.AdminPassword = "" }()
		if o.Wizard == nil {
			return nil, huma.Error503ServiceUnavailable(wizardUnavailable)
		}
		b := in.Body
		out, err := startWebsite(ctx, o, wizard.Input{Kind: wizard.KindApp, App: b.App, Domain: b.Domain, Title: b.Title, AdminUser: b.AdminUser, AdminEmail: b.AdminEmail, AdminPassword: b.AdminPassword, PHPVersion: b.PHPVersion, QuotaMiB: b.QuotaMiB}, b.Plan, b.Customer)
		b.AdminPassword = ""
		if err != nil {
			return nil, err
		}
		noteActivityID(ctx, "domain", out.Body.Job.Domain)
		return out, nil
	})
}
