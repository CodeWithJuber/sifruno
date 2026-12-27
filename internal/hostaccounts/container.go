package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

// An app in a container: a website whose domain shows a program from a
// container image in place of public_html. Podman runs it as the website's
// own Linux user, inside the user's slice, from a systemd unit that only the
// broker writes (container_unit.go). A website has one at most.
//
// What the broker keeps of it is not in the account's record but in files of
// its own (container_linux.go): a release that does not know them starts on
// the same state and serves the website from public_html again.

// ContainerService is implemented by the store and the client.
type ContainerService interface {
	// Container is the account's app as it is now. An account without one
	// answers with SetUp false.
	Container(ctx context.Context, id string) (Container, error)
	// SetContainer downloads the image, starts the app and, once something
	// listens on its port, gives it the website's domain. When any of that
	// fails, what ran before runs on and the error is a *ContainerError.
	SetContainer(ctx context.Context, id string, in ContainerInput, actor string) (Container, error)
	// ChangeContainer starts, stops, renews or removes it.
	ChangeContainer(ctx context.Context, id string, in ContainerChange, actor string) (Container, error)
	// ContainerLog is the last lines the app wrote.
	ContainerLog(ctx context.Context, id string) ([]ContainerLogLine, error)
}

// Container is what the panel may know of an app. The values of its
// environment are not in it, only their names.
type Container struct {
	AccountID string `json:"account_id"`
	// Offered says whether this server takes new ones (install.sh
	// --containers). One that is set up can be stopped, started and removed
	// either way.
	Offered bool `json:"offered"`
	SetUp   bool `json:"set_up"`
	// Revision goes up with each change; 0 before the first. A change sends it
	// back. It starts at the time of the setup, so that a page which shows an
	// app that was removed cannot change the one set up after it.
	Revision uint64   `json:"revision"`
	Image    string   `json:"image,omitempty"`
	ImageID  string   `json:"image_id,omitempty"`
	Port     int      `json:"port,omitempty"`
	Command  []string `json:"command,omitempty"`
	EnvNames []string `json:"env_names,omitempty"`
	// Working names a change that runs now: "set", "start", "stop", "newest"
	// or "remove"; WorkingImage is the image it downloads or starts.
	Working      string `json:"working,omitempty"`
	WorkingImage string `json:"working_image,omitempty"`
	// Unfinished names a change that the server could not bring to an end.
	// Nothing works on it any more; the next change ends it first.
	Unfinished string          `json:"unfinished,omitempty"`
	Status     ContainerStatus `json:"status"`
}

// ContainerStatus is what systemd and the kernel say of the app now.
type ContainerStatus struct {
	// State is "running", "starting", "failing" (it ended by itself and is
	// started again), "given_up" (it did so too often, and only a person starts
	// it again), "stopped" or "suspended".
	State string `json:"state"`
	// Since is when it came into that state, as a Unix time.
	Since int64 `json:"since,omitempty"`
	// Restarts counts how often it ended by itself since it was started.
	Restarts int `json:"restarts,omitempty"`
	// ExitStatus is what it ended with the last time.
	ExitStatus int `json:"exit_status,omitempty"`
	// Listens says that something in the container listens on the port;
	// Ports are all the ports something listens on.
	Listens bool  `json:"listens,omitempty"`
	Ports   []int `json:"ports,omitempty"`
}

// ContainerInput is the whole of an app's settings.
type ContainerInput struct {
	Image   string         `json:"image"`
	Port    int            `json:"port"`
	Command []string       `json:"command"`
	Env     []ContainerEnv `json:"env"`
	// ExpectedRevision is Container.Revision; 0 for the first setup.
	ExpectedRevision uint64 `json:"expected_revision"`
	Reason           string `json:"reason"`
}

// ContainerChange is one of the changes without settings.
type ContainerChange struct {
	Action           string `json:"action"` // start, stop, newest, remove
	ExpectedRevision uint64 `json:"expected_revision"`
	Reason           string `json:"reason"`
}

// ContainerLogLine is one line the app wrote, without control characters.
type ContainerLogLine struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

// ErrContainerFailed is a download or a start that did not work. What ran
// before runs on.
var ErrContainerFailed = errors.New("the app could not be started")

// ErrContainersOff: this server was not set up for apps in containers.
var ErrContainersOff = errors.New("apps in containers are not turned on")

// ContainerError says what failed: Step is one of the containerSteps, Detail
// what Podman or the app said, for "Technical details". Detail never holds a
// value of the environment that the broker put there; what the app itself
// printed is the app's.
type ContainerError struct {
	Step, Detail string
	// Ports, with StepPort, are the ports it does listen on.
	Ports []int
}

func (e *ContainerError) Error() string        { return "app in a container: " + e.Step + " failed" }
func (e *ContainerError) Is(target error) bool { return target == ErrContainerFailed }

const (
	StepImageMissing  = "image_missing"  // no such image or tag, or it is private
	StepImageLimit    = "image_limit"    // the registry's limit of downloads
	StepImageMachine  = "image_machine"  // none for this processor
	StepImageDownload = "image_download" // any other failure of the download
	StepDiskFull      = "disk_full"      // the website's disk limit
	StepTime          = "time"           // the download took too long
	StepStart         = "start"          // Podman could not start it
	StepEnded         = "ended"          // it started, then ended by itself
	StepPort          = "port"           // it runs, and nothing listens on the port
	StepWeb           = "web"            // the web server refused its config
	StepFolders       = "folders"        // its folders could not be made in the home
	StepLeft          = "left"           // the website was suspended or deleted meanwhile
	StepUnfinished    = "unfinished"     // half done: Container.Unfinished names it
)

var containerSteps = []string{StepImageMissing, StepImageLimit, StepImageMachine, StepImageDownload, StepDiskFull, StepTime, StepStart, StepEnded, StepPort, StepWeb, StepFolders, StepLeft, StepUnfinished}

const (
	maxContainerCommand = 64
	maxContainerArg     = 1024
	// maxContainerRequest bounds the broker's request: every value at its
	// longest, each byte escaped, is still under it.
	maxContainerRequest = 2 << 20
	// containerPullTime bounds a download. A person waits for it.
	containerPullTime = 10 * time.Minute
	// containerListenTime is how long a new app has until something listens
	// on its port, before what ran until then goes on.
	containerListenTime = 90 * time.Second
	// containerWorkTime bounds the download and the start of the new app,
	// containerBackTime what follows when it does not work: the old app's start
	// has time of its own, however late the new one failed.
	containerWorkTime = 16 * time.Minute
	containerBackTime = 4 * time.Minute
	// ContainerTime bounds a whole change.
	ContainerTime = containerWorkTime + containerBackTime
	// containerSettleTime is how long a suspend or a delete waits for the
	// change that it ends.
	containerSettleTime = 2 * time.Minute
	// containerFolder holds the image and is left out of every backup: it is
	// downloaded again. containerData is the app's own folder, /data in the
	// container, and is in them.
	containerFolder = ".sifruno-container"
	containerData   = "app-data"
	maxLogLines     = 200
)

var (
	containerImagePattern = regexp.MustCompile(`^(docker\.io|ghcr\.io|quay\.io)((?:/[a-z0-9]+(?:(?:\.|_|__|-+)[a-z0-9]+)*)+)(?::([A-Za-z0-9_][A-Za-z0-9_.-]{0,127})|@sha256:([0-9a-f]{64}))$`)
	containerIDPattern    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

const maxContainerImage = 320

// ContainerImage gives a reference the form the broker takes: the registry,
// the path, and a tag or a digest. It fills in what Docker Hub's own pages
// leave out ("node:24-alpine" is docker.io/library/node:24-alpine). problem
// is a sentence for the person when it cannot be used.
func ContainerImage(text string) (image, problem string) {
	image = strings.TrimSpace(text)
	if image == "" {
		return "", "Enter the image to run, such as docker.io/library/node:24-alpine."
	}
	first, rest, slash := strings.Cut(image, "/")
	switch {
	case !slash:
		image = "docker.io/library/" + image
	case !strings.ContainsAny(first, ".:") && first != "localhost":
		image = "docker.io/" + image
	case first == "docker.io" && !strings.Contains(rest, "/"):
		image = "docker.io/library/" + rest
	case first != "docker.io" && first != "ghcr.io" && first != "quay.io":
		return "", "Images come from docker.io, ghcr.io or quay.io. This one names another place."
	}
	if strings.Contains(image, "@") && strings.Contains(image[strings.LastIndex(image[:strings.Index(image, "@")], "/")+1:strings.Index(image, "@")], ":") {
		return "", "Give the image either a tag or a digest, not both."
	}
	if !strings.Contains(image[strings.LastIndex(image, "/")+1:], ":") {
		return "", "Add the version to run after a colon, such as :24-alpine. The image's page lists them as tags."
	}
	if len(image) > maxContainerImage || !containerImagePattern.MatchString(image) {
		return "", "That is not the name of an image. Copy it from the image's page, such as docker.io/library/node:24-alpine."
	}
	return image, ""
}

// SplitCommand reads a command as a person types it: words apart by spaces,
// with 'single' or "double" quotes around a word that holds some. There is no
// shell: nothing else has a meaning.
func SplitCommand(text string) (words []string, problem string) {
	var word strings.Builder
	in, quote := false, rune(0)
	for _, c := range text {
		switch {
		case quote != 0 && c == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(c)
		case c == '\'' || c == '"':
			quote, in = c, true
		case unicode.IsSpace(c):
			if in {
				words, in = append(words, word.String()), false
				word.Reset()
			}
		default:
			word.WriteRune(c)
			in = true
		}
	}
	if quote != 0 {
		return nil, "The command has a quote that is not closed. Close it, or leave it out."
	}
	if in {
		words = append(words, word.String())
	}
	return words, CheckContainerCommand(words)
}

// JoinCommand writes the words so that SplitCommand reads the same ones.
func JoinCommand(words []string) string {
	out := make([]string, len(words))
	for i, w := range words {
		switch {
		case w != "" && !strings.ContainsFunc(w, func(c rune) bool { return unicode.IsSpace(c) || c == '\'' || c == '"' }):
			out[i] = w
		case !strings.Contains(w, `"`):
			out[i] = `"` + w + `"`
		default: // each " in single quotes, the rest in double ones
			out[i] = `"` + strings.ReplaceAll(w, `"`, `"'"'"`) + `"`
		}
	}
	return strings.Join(out, " ")
}

// CheckContainerCommand is a sentence about what is wrong, or "".
func CheckContainerCommand(words []string) string {
	if len(words) > maxContainerCommand {
		return fmt.Sprintf("The command has more than %d words. Put it into a script in the image and name that.", maxContainerCommand)
	}
	for _, w := range words {
		if len(w) > maxContainerArg || !plainText(w) {
			return fmt.Sprintf("A word of the command is longer than %d bytes or holds a character that cannot be typed.", maxContainerArg)
		}
	}
	return ""
}

// CheckContainerPort is a sentence about what is wrong, or "".
func CheckContainerPort(port int) string {
	if port < 1 || port > 65535 {
		return "Enter the port the app listens on, from 1 to 65535. Its documentation names it; 3000, 8000 and 8080 are common."
	}
	return ""
}

func validContainerInput(in ContainerInput) bool {
	if !containerImagePattern.MatchString(in.Image) || len(in.Image) > maxContainerImage || CheckContainerPort(in.Port) != "" || CheckContainerCommand(in.Command) != "" || len(in.Env) > maxContainerEnv || !validText(in.Reason, 500) {
		return false
	}
	seen := map[string]bool{}
	for _, e := range in.Env {
		if CheckContainerEnv(e) != "" || seen[e.Name] {
			return false
		}
		seen[e.Name] = true
	}
	return true
}

// ---- What the broker keeps ---------------------------------------------------

// containerSettings are the settings of an app that runs, or is to.
type containerSettings struct {
	Image   string   `json:"image"`
	ImageID string   `json:"image_id"`
	Port    int      `json:"port"`
	Command []string `json:"command,omitempty"`
	// Env is the number of the file with the values, EnvNames what it sets.
	Env      uint64   `json:"env"`
	EnvNames []string `json:"env_names,omitempty"`
}

// containerRecord is the file <state>/apps/<account id>.json.
type containerRecord struct {
	Version   int    `json:"version"`
	AccountID string `json:"account_id"`
	UID       int    `json:"uid"`
	// Name is olsweb.App.Name: random, new with each setup, and a secret. It
	// leaves this file for the website's own vhost config and for nothing else.
	Name     string `json:"name"`
	Revision uint64 `json:"revision"`
	// Settings are the ones in force; Image "" before the first setup is done.
	Settings containerSettings `json:"settings"`
	// Stopped: a person stopped it, so nothing starts it but a person.
	Stopped   bool              `json:"stopped,omitempty"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
	Pending   *containerPending `json:"pending,omitempty"`
	// Events are the changes, the newest last.
	Events []containerEvent `json:"events"`
}

// containerPending is a change that began. One that a stopped broker or a
// failure left half done is brought to an end by settleApp.
type containerPending struct {
	Action string    `json:"action"`
	Actor  string    `json:"actor"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
	// Next are the settings a "set" or "newest" is bringing in.
	Next *containerSettings `json:"next,omitempty"`
	// Settled says that the record holds what the change was for already: the
	// new settings, or for a removal that the domain is public_html's.
	Settled bool `json:"settled,omitempty"`
}

type containerEvent struct {
	At      time.Time `json:"at"`
	Action  string    `json:"action"`
	Status  string    `json:"status"` // succeeded, failed, interrupted
	Actor   string    `json:"actor"`
	Reason  string    `json:"reason"`
	Image   string    `json:"image,omitempty"`
	ImageID string    `json:"image_id,omitempty"`
	// Step is a ContainerError's: never what a program printed.
	Step string `json:"step,omitempty"`
}

const maxContainerEvents = 50

// serves says whether the website's domain shows the app. A removal that has
// begun does not take the domain yet: another website's change can write the
// site list before this one's turn, and the removal may still be refused.
func (c containerRecord) serves() bool {
	return c.Settings.Image != "" && !(c.removes() && c.Pending.Settled)
}

func (c containerRecord) removes() bool {
	return c.Pending != nil && c.Pending.Action == "remove"
}

// settled is the record with its pending change marked as Settled.
func (c containerRecord) settled() containerRecord {
	pending := *c.Pending
	pending.Settled = true
	c.Pending = &pending
	return c
}

func validContainerSettings(v containerSettings) bool {
	return containerImagePattern.MatchString(v.Image) && containerIDPattern.MatchString(v.ImageID) && CheckContainerPort(v.Port) == "" && CheckContainerCommand(v.Command) == "" && v.Env > 0
}

func readContainerRecord(raw []byte, id string) (containerRecord, error) {
	var c containerRecord
	if json.Unmarshal(raw, &c) != nil || c.Version != 1 || c.AccountID != id || c.UID < firstAccountID || c.UID > lastAccountID || !containerNamePattern.MatchString(c.Name) ||
		c.Settings.Image != "" && !validContainerSettings(c.Settings) || c.Settings.Image == "" && c.Pending == nil ||
		c.Pending != nil && !slices.Contains([]string{"set", "start", "stop", "newest", "remove"}, c.Pending.Action) {
		return containerRecord{}, ErrRecovery
	}
	return c, nil
}

var containerNamePattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// containerFailure says which step a failed download was, from what Podman
// printed. The words are those of Podman 5.8 and the three registries.
func containerFailure(printed string) *ContainerError {
	step := StepImageDownload
	low := strings.ToLower(printed)
	for _, w := range []struct{ word, step string }{
		{"disk quota exceeded", StepDiskFull}, {"no space left on device", StepDiskFull},
		{"toomanyrequests", StepImageLimit}, {"too many requests", StepImageLimit},
		{"no image found in", StepImageMachine}, {"does not match the expected architecture", StepImageMachine},
		{"manifest unknown", StepImageMissing}, {"access to the resource is denied", StepImageMissing}, {"unauthorized", StepImageMissing},
		{"403 (forbidden)", StepImageMissing}, {"403 forbidden", StepImageMissing}, {"not found", StepImageMissing}, {"name unknown", StepImageMissing},
	} {
		if strings.Contains(low, w.word) {
			step = w.step
			break
		}
	}
	return &ContainerError{Step: step, Detail: containerDetail(printed)}
}

// containerDetail is the end of what a program printed, as text that can be
// shown: Podman's many lines about owners it does not keep are left out.
func containerDetail(printed string) string {
	var kept []string
	for _, line := range strings.Split(printed, "\n") {
		if line = strings.TrimSpace(plainLine(line)); line != "" && !strings.Contains(line, "Ignoring due to ignoreChownErrors flag") {
			kept = append(kept, line)
		}
	}
	text := strings.Join(kept, "\n")
	const most = 1500
	if len(text) > most {
		text = strings.ToValidUTF8(text[len(text)-most:], "")
	}
	return text
}

// plainLine is a line without control characters and terminal colours.
func plainLine(s string) string {
	s = terminalCodes.ReplaceAllString(strings.ToValidUTF8(s, "\uFFFD"), "")
	return strings.Map(func(c rune) rune {
		if c == '\t' {
			return ' '
		}
		if unicode.IsControl(c) || unicode.Is(unicode.Bidi_Control, c) {
			return -1
		}
		return c
	}, s)
}

var terminalCodes = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")
