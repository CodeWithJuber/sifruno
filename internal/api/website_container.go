package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/operator"
)

// An app in a container, on a PHP website's Settings page: the website's
// domain shows a program from a container image in place of public_html. The
// account service (the root broker) downloads the image, runs it as the
// website's own user and changes the web server; the panel checks the form
// and explains the answer. The routes sit under /api/v1/websites/, so the
// wizard's admission applies. An admin alone changes it. The website's
// customer sees whether it runs, and its log. An API token uses none of them
// (tokenRefusedSiteContainer).

// WebsiteContainer is the app a website shows, as it is now.
type WebsiteContainer struct {
	AccountID    string                 `json:"account_id" doc:"The website's hosting account."`
	Offered      bool                   `json:"offered" doc:"Whether this server takes new apps in containers: install.sh --containers turns that on. An app that is set up can be stopped, started and removed either way."`
	SetUp        bool                   `json:"set_up" doc:"Whether the website shows an app. When false, revision, offered and working are all there is."`
	Editable     bool                   `json:"editable" doc:"Whether this session may change it: an admin's own."`
	Revision     uint64                 `json:"revision" doc:"Goes up with each change of the app; 0 before the first. A change sends it back as expected_revision."`
	Image        string                 `json:"image"`
	ImageID      string                 `json:"image_id" doc:"The downloaded image. A restart runs the same one until newest is asked for."`
	Port         int                    `json:"port" doc:"The port the app listens on inside its container. No port of the server is opened."`
	Command      string                 `json:"command" doc:"What the container runs instead of the image's own command, as it is typed in the form; empty for the image's own. Empty for a customer."`
	EnvNames     []string               `json:"env_names" doc:"The names of the environment variables. Their values are never given back. Empty for a customer."`
	Working      string                 `json:"working" enum:",set,start,stop,newest,remove" doc:"A change that runs now, or empty."`
	WorkingImage string                 `json:"working_image" doc:"The image that change downloads or starts."`
	Unfinished   string                 `json:"unfinished" enum:",set,start,stop,newest,remove" doc:"A change the server could not bring to an end, or empty. Nothing works on it any more: the next change ends it first, so the same one can be tried again."`
	Status       WebsiteContainerStatus `json:"status"`
}

// WebsiteContainerStatus is what the server says of the app now.
type WebsiteContainerStatus struct {
	State      string `json:"state" enum:",running,starting,failing,given_up,stopped,suspended" doc:"failing: it ended by itself and is started again after a few seconds. given_up: that went on for about half an hour, and it is not started again until start is asked for. Empty when no app is set up."`
	Since      string `json:"since" doc:"When it came into that state, RFC 3339 in UTC; empty when not known."`
	Restarts   int    `json:"restarts" doc:"How often it ended by itself since it was started."`
	ExitStatus int    `json:"exit_status" doc:"What it ended with the last time."`
	Listens    bool   `json:"listens" doc:"Whether something in the container listens on the port."`
	Ports      []int  `json:"ports" doc:"Every port something in the container listens on."`
}

// WebsiteContainerLog is what the app wrote last, oldest first.
type WebsiteContainerLog struct {
	Lines []WebsiteContainerLine `json:"lines" maxItems:"200"`
}

// WebsiteContainerLine is one line the app wrote.
type WebsiteContainerLine struct {
	At   string `json:"at" doc:"RFC 3339 in UTC."`
	Text string `json:"text"`
}

// WebsiteContainerBody is the whole of an app's settings.
type WebsiteContainerBody struct {
	Image            string                `json:"image" doc:"From docker.io, ghcr.io or quay.io, with a tag or a digest. node:24-alpine means docker.io/library/node:24-alpine."`
	Port             int                   `json:"port" minimum:"1" maximum:"65535" doc:"The port the app listens on. The app also gets it as the variable PORT."`
	Command          string                `json:"command" doc:"Empty for the image's own command. Words apart by spaces, with quotes around one that holds some; there is no shell."`
	Env              []WebsiteContainerEnv `json:"env" maxItems:"64" doc:"The whole set of environment variables: one left out is removed."`
	ExpectedRevision uint64                `json:"expected_revision" doc:"The revision the app had when it was read; 0 for the first setup."`
}

// WebsiteContainerEnv is one environment variable.
type WebsiteContainerEnv struct {
	Name  string  `json:"name"`
	Value *string `json:"value,omitempty" doc:"Left out: keep the value it has. A value is never given back."`
}

// WebsiteContainerChangeBody goes with start, stop, newest and remove.
type WebsiteContainerChangeBody struct {
	ExpectedRevision uint64 `json:"expected_revision" doc:"The revision the app had when it was read."`
}

type websiteContainerOutput struct{ Body WebsiteContainer }
type websiteContainerLogOutput struct{ Body WebsiteContainerLog }
type websiteContainerInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteContainerBody
}
type websiteContainerChangeInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteContainerChangeBody
}

// What the routes say. Each says what happened, why, and what to do.
const (
	containerNotSetUp   = "The part of Sifruno that runs apps on this server is from before apps in containers, so this cannot be shown or changed. Update Sifruno on the server, then reload this page."
	containerOff        = "Apps in containers are not turned on, on this server, so nothing was started. As root on this server, run Sifruno's installer again with the options you installed with and --containers, then reload this page."
	containerUnreadable = "The server did not answer with this website's app, so it cannot be shown. Reload the page to try again."
	containerUnchecked  = "The server did not answer with this website's app, so nothing changed. Reload the page and try again."
	containerWordPress  = "This website runs WordPress, and an app in a container would take its place. Nothing changed. Create a PHP website for the app, on a domain of its own, and set the app up there."
	containerOtherApp   = "This website runs an app that was installed here, and an app in a container would take its place. Nothing changed. Create a PHP website for the container, on a domain of its own, and set it up there."
	containerNotActive  = "This website is suspended, so its app cannot change. Resume the website first."
	containerStale      = "The app changed after the page loaded it, so nothing changed. Reload the page, look at the app, then try again."
	containerWorking    = "The server is still at the last change to this app, so nothing else changed. Wait for it to finish: the page shows what it does."
	containerNone       = "This website has no app in a container, so nothing changed. Reload the page to see it as it is now."
	containerRunning    = "The app is running already, so nothing changed. Reload the page to see it as it is now."
	containerStopped    = "The app is stopped already, so nothing changed. Reload the page to see it as it is now."
	containerWrongForm  = "Something in the form cannot be used, so nothing changed. Correct what is marked, then start it again."
	containerLeft       = "This website was suspended or deleted while the server was at this change, so the server ended it."
	containerUnfinished = "The server could not bring this change to an end, so the app may be between the old state and the new one. Try the same again: the server ends what is half done first. If it fails again, the Panel helper's log says why: as root on this server, run journalctl -u sifruno-broker."
	containerNoAnswer   = "The server did not answer in time, so the panel cannot tell whether the app changed. It may still be at it: reload the page to see the app as it is now."
	containerEnvShape   = "env must be a list of at most 64 variables, each with a name and, for a new value, a value, both text."

	containerSetReason    = "App in a container set on the website's page"
	containerChangeReason = "Changed on the website's page"

	// containerBodyLimit holds 64 values of 4096 bytes with room for JSON's
	// own signs.
	containerBodyLimit = 1 << 20
	containerBase      = "/api/v1/websites/sites/{account_id}/container"
)

var containerNotSetUpNote = errors.New("account service: no operation for apps in containers; update Sifruno, then restart the Panel helper (sifruno-broker)")

// containerStays says how things are after a change that failed. now is the
// app before it.
func containerStays(op string, now hostaccounts.Container) string {
	shows, stopped := now.Status.State == "running", now.Status.State == "stopped"
	switch {
	case !now.SetUp:
		return "The website still shows its own files."
	case op == "stop":
		return "The app still runs."
	case op == "start":
		return "The app stays stopped."
	case op == "remove" && shows:
		return "The website still shows the app."
	case op == "remove":
		return "The app is still set up."
	case op == "newest" && shows:
		return "The website still shows the app with the image it had."
	case op == "newest" && stopped:
		return "The app keeps the image it had, and stays stopped."
	case op == "newest":
		return "The app keeps the image it had."
	case shows:
		return "The website still shows the app as it was before."
	case stopped:
		return "The app stays stopped, with the settings it had."
	}
	return "The app keeps the settings it had."
}

// containerFailure explains a download or a start that did not work. stays is
// containerStays' sentence.
func containerFailure(failed *hostaccounts.ContainerError, stays, image string, port int) error {
	registry, _, _ := strings.Cut(image, "/")
	why, next := "The app could not be started.", "Technical details has what the server said."
	switch failed.Step {
	case hostaccounts.StepImageMissing:
		why = fmt.Sprintf("%s has no image %s, or it is a private one.", registry, image)
		next = "Compare the name and the part after the colon with the image's page. A private image cannot be used."
	case hostaccounts.StepImageLimit:
		why = fmt.Sprintf("%s lets this server download no more images for now: it counts the downloads of each address.", registry)
		next = "Try again in a few hours, or take the image from another registry."
	case hostaccounts.StepImageMachine:
		why = fmt.Sprintf("%s is not made for this server's processor (%s).", image, runtime.GOARCH)
		next = "Choose a version of the image that is; its page lists the processors of each."
	case hostaccounts.StepImageDownload:
		why = fmt.Sprintf("The image %s could not be downloaded.", image)
		next = "Try again in a few minutes. If it fails again, look under Technical details and check that this server may connect to " + registry + "."
	case hostaccounts.StepDiskFull:
		why = "The image does not fit into the website's disk space: it is kept in the website's own folder and counts there."
		next = "Raise the website's disk limit, or choose a smaller image; many have a version whose name ends in -alpine or -slim."
	case hostaccounts.StepTime:
		why = "The download took longer than 10 minutes, so it was stopped."
		next = "Try again later, or choose a smaller image."
	case hostaccounts.StepStart:
		why = "The image was downloaded, but its app could not be started."
		next = "Check the command. If it is right, the image may need more than an app here can do: it runs as one Linux user and writes only to /data and /tmp."
	case hostaccounts.StepEnded:
		why = "The app started and ended again by itself."
		next = "Its last lines are under Technical details. Often a variable is missing, the command is wrong, or the image writes outside /data and /tmp."
	case hostaccounts.StepPort:
		why = fmt.Sprintf("The app runs, but nothing in it listens on port %d.", port)
		next = "Look up the port in the app's documentation. An app that needs long to start can be tried again."
		if n := len(failed.Ports); n > 0 {
			words := make([]string, n)
			for i, p := range failed.Ports {
				words[i] = fmt.Sprint(p)
			}
			next = "It listens on port " + strings.Join(words, ", ") + ". Enter that port, then start it again."
			if n > 1 {
				next = "It listens on the ports " + strings.Join(words, ", ") + ". Enter the one for the website, then start it again."
			}
		}
	case hostaccounts.StepFolders:
		why = "The folders app-data and .sifruno-container could not be made in the website's files."
		next = "Look there over SFTP for a file or a link with one of these names, and give it another one. If there is none, the website's disk space is used up: raise its limit."
	case hostaccounts.StepWeb:
		why = "The web server's configuration test failed with the app in place."
		next = "As root on this server, run /usr/local/lsws/bin/openlitespeed -t: it names what the web server refuses. Put that right, then try again."
	}
	technical := []error{errors.New("account service: " + failed.Error())}
	for _, line := range strings.Split(failed.Detail, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			technical = append(technical, errors.New(line))
		}
	}
	switch failed.Step {
	case hostaccounts.StepLeft:
		return huma.Error409Conflict(containerLeft+" "+stays, technical...)
	case hostaccounts.StepUnfinished:
		return huma.Error503ServiceUnavailable(containerUnfinished, technical...)
	}
	return huma.Error422UnprocessableEntity(why+" "+stays+" "+next, technical...)
}

func containerReadError(err error, unanswered string) error {
	technical := errors.New("account service: " + err.Error())
	switch {
	case errors.Is(err, hostaccounts.ErrNotFound):
		return huma.Error404NotFound(websiteNotFound, technical)
	case errors.Is(err, hostaccounts.ErrBusy):
		return serverBusy(err)
	case errors.Is(err, hostaccounts.ErrRecovery):
		return huma.Error503ServiceUnavailable(websiteRecovery, technical, websiteRecoveryNote)
	default:
		return huma.Error503ServiceUnavailable(unanswered, technical)
	}
}

func containerChangeError(err error, stays, image string, port int) error {
	var failed *hostaccounts.ContainerError
	if errors.As(err, &failed) {
		return containerFailure(failed, stays, image, port)
	}
	technical := errors.New("account service: " + err.Error())
	switch {
	case errors.Is(err, hostaccounts.ErrContainersOff):
		return huma.Error409Conflict(containerOff, technical)
	case errors.Is(err, hostaccounts.ErrUnavailable):
		return huma.Error503ServiceUnavailable(containerNoAnswer, technical)
	}
	return websiteChangeError(err, "The web server refused its new configuration, so nothing changed. As root on this server, run /usr/local/lsws/bin/openlitespeed -t: it names what is wrong. Put that right, then try again.")
}

func websiteContainer(c hostaccounts.Container, admin bool) WebsiteContainer {
	out := WebsiteContainer{
		AccountID: c.AccountID, Offered: c.Offered, SetUp: c.SetUp, Editable: admin, Revision: c.Revision, Image: c.Image, ImageID: c.ImageID, Port: c.Port,
		EnvNames: []string{}, Working: c.Working, WorkingImage: c.WorkingImage, Unfinished: c.Unfinished,
		Status: WebsiteContainerStatus{State: c.Status.State, Restarts: c.Status.Restarts, ExitStatus: c.Status.ExitStatus, Listens: c.Status.Listens, Ports: append([]int{}, c.Status.Ports...)},
	}
	if c.Status.Since > 0 {
		out.Status.Since = time.Unix(c.Status.Since, 0).UTC().Format(time.RFC3339)
	}
	// The command may hold what a customer is not meant to read.
	if admin {
		out.Command = hostaccounts.JoinCommand(c.Command)
		out.EnvNames = append(out.EnvNames, c.EnvNames...)
	}
	return out
}

// containerForm turns the form into what the account service takes, or says
// what is wrong with each field. It repeats no value of a variable.
func containerForm(in WebsiteContainerBody, now hostaccounts.Container) (hostaccounts.ContainerInput, error) {
	var wrong []error
	say := func(location, problem string) {
		if problem != "" {
			wrong = append(wrong, &huma.ErrorDetail{Location: location, Message: problem})
		}
	}
	image, problem := hostaccounts.ContainerImage(in.Image)
	say("body.image", problem)
	say("body.port", hostaccounts.CheckContainerPort(in.Port))
	command, problem := hostaccounts.SplitCommand(in.Command)
	say("body.command", problem)
	env, seen := make([]hostaccounts.ContainerEnv, len(in.Env)), map[string]bool{}
	for i, e := range in.Env {
		env[i] = hostaccounts.ContainerEnv{Name: e.Name, Value: e.Value}
		problem := hostaccounts.CheckContainerEnv(env[i])
		switch {
		case problem != "":
		case seen[e.Name]:
			problem = e.Name + " is in the list twice. Remove one of them."
		case e.Value == nil && !slices.Contains(now.EnvNames, e.Name):
			problem = "Enter a value for " + e.Name + "."
		}
		seen[e.Name] = true
		say(fmt.Sprintf("body.env[%d]", i), problem)
	}
	if len(wrong) > 0 {
		return hostaccounts.ContainerInput{}, huma.Error422UnprocessableEntity(containerWrongForm, wrong...)
	}
	return hostaccounts.ContainerInput{Image: image, Port: in.Port, Command: append([]string{}, command...), Env: env, ExpectedRevision: in.ExpectedRevision, Reason: containerSetReason}, nil
}

var containerPath = regexp.MustCompile(`^/api/v1/websites/sites/[a-f0-9]{32}/container(/(start|stop|newest|remove))?$`)

// containerRoute names a POST of an app: "set", "start", "stop", "newest",
// "remove", or "".
func containerRoute(r *http.Request) string {
	m := containerPath.FindStringSubmatch(r.URL.Path)
	if r.Method != http.MethodPost || m == nil {
		return ""
	}
	if m[2] == "" {
		return "set"
	}
	return m[2]
}

func allowedContainerMutation(r *http.Request) bool { return containerRoute(r) != "" }

func prepareContainerJSON(w http.ResponseWriter, r *http.Request) bool {
	if containerRoute(r) != "set" {
		return prepareStrictJSON(w, r, []wizardField{{name: "expected_revision", whole: true}})
	}
	if !prepareStrictJSONWithin(w, r, []wizardField{{name: "image"}, {name: "port", whole: true}, {name: "command"}, {name: "env", objects: true}, {name: "expected_revision", whole: true}}, containerBodyLimit) {
		return false
	}
	// Each variable is checked here too: the answer of the decoder behind
	// this could repeat a value.
	raw, err := io.ReadAll(r.Body)
	var body struct {
		Env []map[string]json.RawMessage `json:"env"`
	}
	ok := err == nil && json.Unmarshal(raw, &body) == nil && len(body.Env) <= 64
	for _, e := range body.Env {
		_, named := e["name"]
		ok = ok && named
		for key, value := range e {
			ok = ok && (key == "name" || key == "value") && len(value) > 0 && value[0] == '"'
		}
	}
	if !ok {
		operator.WriteError(w, 422, "invalid_request", containerEnvShape)
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	return true
}

// containerRouteWait is how long a change may take to answer, or 0 for any
// other request: the account service's own bound, and a little.
func containerRouteWait(r *http.Request) time.Duration {
	if containerRoute(r) == "" {
		return 0
	}
	return hostaccounts.ContainerTime + 3*time.Minute
}

// tokenRefusedSiteContainer is true on every route of a website's app: it
// starts programs and takes their passwords, which a billing system never
// needs to do.
func tokenRefusedSiteContainer(p string) bool {
	rest, ok := strings.CutPrefix(p, "/api/v1/websites/sites/")
	parts := strings.Split(rest, "/")
	return ok && len(parts) >= 2 && parts[1] == "container"
}

func registerWebsiteContainer(a huma.API, o Options) {
	target := func(ctx context.Context, id string) (hostaccounts.ContainerService, Website, hostaccounts.Account, error) {
		site, account, err := findWebsite(ctx, o, id)
		if err != nil {
			return nil, site, account, err
		}
		if site.State == partlyDeleted {
			return nil, site, account, huma.Error409Conflict(websitePartly)
		}
		service, ok := o.Accounts.(hostaccounts.ContainerService)
		if !ok {
			return nil, site, account, huma.Error503ServiceUnavailable(containerNotSetUp, containerNotSetUpNote)
		}
		return service, site, account, nil
	}
	// ready is target for a change, with the app as it is now.
	ready := func(ctx context.Context, id string, revision uint64) (hostaccounts.ContainerService, Website, hostaccounts.Container, error) {
		service, site, account, err := target(ctx, id)
		if err != nil {
			return nil, site, hostaccounts.Container{}, err
		}
		switch account.State {
		case "active":
		case "recovery_required":
			return nil, site, hostaccounts.Container{}, huma.Error503ServiceUnavailable(websiteRecovery, websiteRecoveryNote)
		default:
			return nil, site, hostaccounts.Container{}, huma.Error409Conflict(containerNotActive, websiteSuspendedNote)
		}
		now, err := service.Container(ctx, id)
		switch {
		case err != nil:
			return nil, site, now, containerReadError(err, containerUnchecked)
		case now.Working != "":
			return nil, site, now, huma.Error409Conflict(containerWorking)
		case now.Revision != revision:
			return nil, site, now, huma.Error409Conflict(containerStale)
		}
		return service, site, now, nil
	}
	huma.Register(a, huma.Operation{OperationID: "get-website-container", Method: http.MethodGet, Path: containerBase, Summary: "The app in a container a website shows", SkipValidateParams: true},
		func(ctx context.Context, in *websiteInput) (*websiteContainerOutput, error) {
			service, _, account, err := target(ctx, in.AccountID)
			if err != nil {
				return nil, err
			}
			now, err := service.Container(ctx, account.ID)
			if err != nil {
				return nil, containerReadError(err, containerUnreadable)
			}
			return &websiteContainerOutput{Body: websiteContainer(now, mayNameOthers(ctx))}, nil
		})
	huma.Register(a, huma.Operation{OperationID: "get-website-container-log", Method: http.MethodGet, Path: containerBase + "/log", Summary: "What a website's app wrote last", SkipValidateParams: true},
		func(ctx context.Context, in *websiteInput) (*websiteContainerLogOutput, error) {
			service, _, account, err := target(ctx, in.AccountID)
			if err != nil {
				return nil, err
			}
			lines, err := service.ContainerLog(ctx, account.ID)
			if errors.Is(err, hostaccounts.ErrNotFound) {
				return nil, huma.Error404NotFound(containerNone)
			}
			if err != nil {
				return nil, containerReadError(err, containerUnreadable)
			}
			out := WebsiteContainerLog{Lines: make([]WebsiteContainerLine, len(lines))}
			for i, l := range lines {
				out.Lines[i] = WebsiteContainerLine{At: l.At.UTC().Format(time.RFC3339), Text: l.Text}
			}
			return &websiteContainerLogOutput{Body: out}, nil
		})
	huma.Register(a, huma.Operation{OperationID: "set-website-container", Method: http.MethodPost, Path: containerBase, Summary: "Show an app in a container on a PHP website", Description: "Downloads the image, starts the app as the website's own user and, once something listens on the port, shows it on the website's domain in place of public_html. It answers when that is done, which takes minutes; when it fails, what the website showed before goes on.", MaxBodyBytes: containerBodyLimit, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true},
		func(ctx context.Context, in *websiteContainerInput) (*websiteContainerOutput, error) {
			service, site, now, err := ready(ctx, in.AccountID, in.Body.ExpectedRevision)
			if err != nil {
				return nil, err
			}
			switch {
			case site.Kind == "wordpress":
				return nil, huma.Error409Conflict(containerWordPress)
			case site.Kind != "php":
				return nil, huma.Error409Conflict(containerOtherApp)
			case !now.Offered:
				return nil, huma.Error409Conflict(containerOff)
			}
			input, err := containerForm(in.Body, now)
			if err != nil {
				return nil, err
			}
			changed, err := service.SetContainer(ctx, in.AccountID, input, siteActor(ctx))
			if err != nil {
				return nil, containerChangeError(err, containerStays("set", now), input.Image, input.Port)
			}
			return &websiteContainerOutput{Body: websiteContainer(changed, true)}, nil
		})
	for _, change := range []struct{ action, summary string }{
		{"start", "Start a website's app"},
		{"stop", "Stop a website's app"},
		{"newest", "Run the newest version of the app's image"},
		{"remove", "Remove a website's app, so that the website shows its own files again"},
	} {
		huma.Register(a, huma.Operation{OperationID: change.action + "-website-container", Method: http.MethodPost, Path: containerBase + "/" + change.action, Summary: change.summary, MaxBodyBytes: 4096, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true},
			func(ctx context.Context, in *websiteContainerChangeInput) (*websiteContainerOutput, error) {
				service, _, now, err := ready(ctx, in.AccountID, in.Body.ExpectedRevision)
				if err != nil {
					return nil, err
				}
				switch {
				case !now.SetUp:
					return nil, huma.Error409Conflict(containerNone)
				case change.action == "start" && now.Status.State != "stopped" && now.Status.State != "given_up" && now.Unfinished == "":
					return nil, huma.Error409Conflict(containerRunning)
				case change.action == "stop" && now.Status.State == "stopped" && now.Unfinished == "":
					return nil, huma.Error409Conflict(containerStopped)
				case change.action == "newest" && !now.Offered:
					return nil, huma.Error409Conflict(containerOff)
				}
				changed, err := service.ChangeContainer(ctx, in.AccountID, hostaccounts.ContainerChange{Action: change.action, ExpectedRevision: now.Revision, Reason: containerChangeReason}, siteActor(ctx))
				if err != nil {
					return nil, containerChangeError(err, containerStays(change.action, now), now.Image, now.Port)
				}
				return &websiteContainerOutput{Body: websiteContainer(changed, true)}, nil
			})
	}
}
