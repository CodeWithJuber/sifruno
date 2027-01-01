package wizard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"sifruno/internal/hostaccounts"
	"sifruno/internal/plans"
	"sifruno/internal/securestate"
)

// An app website is one of the broker's listed apps (hostaccounts.Apps):
// Joomla or Nextcloud. Its job runs as a WordPress site's does, with one
// step that installs the app.

// JobApp says which app a KindApp job installed.
type JobApp struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Version  string `json:"version"`
	AdminURL string `json:"admin_url,omitempty"`
}

const (
	KindApp = "app"
	StepApp = "app"

	appReason     = "App website wizard"
	appUndoReason = "App website wizard: removed after a later step failed"

	// appsFile is beside the job file and says which jobs installed an app,
	// by job ID. The job file holds such a job as a PHP website, without its
	// admin address: 0.6.0 and earlier refuse a whole job file that holds a
	// kind or a field they do not know, and would start with no websites.
	// Going back to one of them therefore shows an app website as a PHP
	// website, and coming forward again restores it.
	appsFile = "app-jobs.json"
)

type appsData struct {
	Version int               `json:"version"`
	Jobs    map[string]JobApp `json:"jobs"`
}

func appStepTitles() []stepTitle {
	return []stepTitle{
		{StepAccount, "Create the hosting account"},
		{StepWeb, "Put the site live with PHP"},
		{StepSSL, "Turn on HTTPS"},
		{StepDatabase, "Create the database"},
		{StepApp, "Install the app"},
	}
}

// appInstaller is the broker's operations an app job needs beside a
// WordPress job's, which the broker client that the runner is given has.
type appInstaller interface {
	hostaccounts.AppService
	SetPHPSettings(context.Context, string, hostaccounts.PHPSettingsInput, string) (hostaccounts.Account, error)
	SetCron(context.Context, string, hostaccounts.CronInput, string) (hostaccounts.CronResult, error)
}

// validateApp checks an app website's fields the way the broker will.
func validateApp(in Input) (Input, error) {
	app, ok := hostaccounts.AppByID(in.App)
	if !ok {
		return in, refuseField("app", "must be one of the apps the list offers.")
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.QuotaMiB == 0 {
		in.QuotaMiB = max(quotaMiB, app.MinDiskMiB)
	}
	switch {
	case in.Plan != nil && in.QuotaMiB < app.MinDiskMiB:
		return in, refuseField("plan", fmt.Sprintf("gives %s of disk, and %s needs %s. Choose a larger plan.", plans.SizeText(in.QuotaMiB), app.Name, plans.SizeText(app.MinDiskMiB)))
	case in.Plan != nil && in.Plan.Limits.MemoryMiB < app.MinMemoryMiB:
		return in, refuseField("plan", fmt.Sprintf("gives %s of memory, and %s needs %s. Choose a larger plan.", plans.SizeText(in.Plan.Limits.MemoryMiB), app.Name, plans.SizeText(app.MinMemoryMiB)))
	case in.Plan != nil && in.Plan.Limits.CPUPercent < app.MinCPUPercent:
		return in, refuseField("plan", fmt.Sprintf("gives %d%% of a CPU, and %s needs %d%% to be installed in time. Choose a larger plan.", in.Plan.Limits.CPUPercent, app.Name, app.MinCPUPercent))
	// 0 is a plan from before it had a disk speed: the usual one.
	case in.Plan != nil && in.Plan.Limits.IOMiBPerSecond != 0 && in.Plan.Limits.IOMiBPerSecond < app.MinIOMiB:
		return in, refuseField("plan", fmt.Sprintf("lets the disk do %d MB a second, and %s needs %d to be installed in time. Choose a larger plan.", in.Plan.Limits.IOMiBPerSecond, app.Name, app.MinIOMiB))
	case in.QuotaMiB < app.MinDiskMiB || in.QuotaMiB > 1<<20:
		return in, refuseField("quota_mib", fmt.Sprintf("must be from %s to 1 TB: %s needs that much.", plans.SizeText(max(quotaMiB, app.MinDiskMiB)), app.Name))
	case in.Database || in.DBPassword != "":
		return in, refuse(ErrInvalid, "%s always gets its own database; the panel makes its password.", app.Name)
	case !validDomain(in.Domain):
		return in, refuseField("domain", "must be a lowercase domain name with at least one dot, such as example.com.")
	case app.SiteName && !validTitle(in.Title):
		return in, refuseField("title", "must be 1 to 200 characters, not only spaces, with no control characters. Letters outside English count as 2 to 4.")
	case !app.SiteName && in.Title != "":
		return in, refuseField("title", "is not used by "+app.Name+". Leave it out.")
	case !app.ValidAdminUser(in.AdminUser):
		return in, refuseField("admin_user", fmt.Sprintf("must be %d to %d characters for %s: letters, numbers and . _ @ -, not starting with . or -.", app.AdminUserMin, app.AdminUserMax, app.Name))
	case !validAdminEmail(in.AdminEmail):
		return in, refuseField("admin_email", "must be a plain email address such as me@example.com, at most 100 characters.")
	case !validPassword(in.AdminPassword):
		return in, refuseField("admin_password", "must be 12 to 128 characters, with no control characters and no space at the start or end.")
	case !slices.Contains(app.PHP, in.PHPVersion):
		return in, refuseField("php_version", app.Name+" needs PHP "+strings.Join(app.PHP, " or ")+".")
	}
	return in, nil
}

// app sets the PHP limits the app needs, installs it and adds its scheduled
// job. A failure of any part fails the job, and its undo removes the site.
func (j *run) app(ctx context.Context) (string, *stepError) {
	app, _ := hostaccounts.AppByID(j.in.App)
	broker, ok := j.runner.accounts.(appInstaller)
	if !ok {
		return "", &stepError{why: "The Panel helper cannot install apps.", next: "Update sifruno-broker to the panel's version, then create the website again."}
	}
	account, err := broker.SetPHPSettings(ctx, j.accountID, hostaccounts.PHPSettingsInput{Settings: app.Settings, ExpectedRevision: j.revision, Reason: appReason}, j.actor)
	if err != nil {
		return "", j.brokerFailure(err)
	}
	j.revision = account.Revision
	_, err = broker.InstallApp(ctx, j.accountID, hostaccounts.AppInput{
		ExpectedRevision: j.revision, App: app.ID, HTTPS: j.https, Title: j.in.Title,
		AdminUser: j.in.AdminUser, AdminEmail: j.in.AdminEmail, AdminPassword: j.in.AdminPassword,
		DBName: j.dbName, DBUser: j.dbName, DBPassword: j.dbPassword,
	}, j.actor)
	// The install is the last use of either password.
	j.in.AdminPassword, j.dbPassword = "", ""
	if err != nil {
		var install *hostaccounts.InstallError
		if errors.As(err, &install) {
			return "", &stepError{why: fmt.Sprintf("The %s install stopped at its %q step.", app.Name, redact(install.Step, j.secrets...)), next: "Open Technical details to see where it stopped, fix the cause, then create the website again.", technical: scrub(install.Step+": "+install.Detail, j.secrets...)}
		}
		return "", j.brokerFailure(err)
	}
	if job, ok := hostaccounts.AppCron(app.ID, j.job.Username, j.in.PHPVersion); ok {
		j.refreshRevision(ctx)
		if _, err = broker.SetCron(ctx, j.accountID, hostaccounts.CronInput{Jobs: []hostaccounts.CronJob{job}, ExpectedRevision: j.revision, Reason: appReason}, j.actor); err != nil {
			f := j.brokerFailure(err)
			f.why = app.Name + " was installed, but its scheduled job could not be added. " + f.why
			return "", f
		}
	}
	return "Installed " + app.Name + " " + app.Version + ".", nil
}

// readApps marks the jobs the apps file names. A file that cannot be used is
// set aside: those websites then show as PHP websites.
func (s *Store) readApps() error {
	path := filepath.Join(s.dir, appsFile)
	if err := securestate.CheckPath(path); err != nil {
		return err
	}
	raw, err := readForFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	var data appsData
	if err == nil {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if e := dec.Decode(&data); e != nil || dec.More() || data.Version != storeVersion {
			err = errors.New("it is not a record this release can read")
		}
	}
	if err != nil {
		aside, aerr := setAside(path)
		if aerr != nil {
			return fmt.Errorf("%v, and moving it aside failed: %w", err, aerr)
		}
		fmt.Fprintf(logOutput, "website jobs: %s could not be used (%v); moved it to %s, so the app websites show as PHP websites\n", path, err, aside)
		return nil
	}
	s.appsRaw = raw
	for i := range s.jobs {
		j := &s.jobs[i]
		a, ok := data.Jobs[j.ID]
		if !ok || j.Kind != KindPHP {
			continue
		}
		j.Kind, j.App = KindApp, &a
		if j.Result != nil {
			j.Result.AdminURL = a.AdminURL
		}
	}
	return nil
}

// writeAppsLocked saves which jobs installed an app, when that changed.
// There is no file until an app website is made.
func (s *Store) writeAppsLocked() error {
	data := appsData{Version: storeVersion, Jobs: map[string]JobApp{}}
	for _, j := range s.jobs {
		if j.App != nil {
			a := *j.App
			if j.Result != nil {
				a.AdminURL = j.Result.AdminURL
			}
			data.Jobs[j.ID] = a
		}
	}
	if len(data.Jobs) == 0 && s.appsRaw == nil {
		return nil
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if raw = append(raw, '\n'); bytes.Equal(raw, s.appsRaw) {
		return nil
	}
	path := filepath.Join(s.dir, appsFile)
	if err = securestate.CheckPath(path); err != nil {
		return err
	}
	if err = replaceFile(path, raw); err != nil {
		return err
	}
	s.appsRaw = raw
	return nil
}

// stored is the job as the job file holds it (see appsFile, forFile and
// copyFile).
func stored(j Job) Job {
	j.For, j.CopyOf = nil, nil
	if j.App != nil {
		j.Kind, j.App = KindPHP, nil
		if j.Result != nil {
			r := *j.Result
			r.AdminURL = ""
			j.Result = &r
		}
	}
	return j
}
