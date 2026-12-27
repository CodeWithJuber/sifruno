package hostaccounts

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestContainerImage(t *testing.T) {
	digest := strings.Repeat("0a", 32)
	for in, want := range map[string]string{
		"node:24-alpine":                              "docker.io/library/node:24-alpine",
		" docker.io/node:24 ":                         "docker.io/library/node:24",
		"traefik/whoami:v1.11":                        "docker.io/traefik/whoami:v1.11",
		"ghcr.io/owner/app/web:2026.1":                "ghcr.io/owner/app/web:2026.1",
		"quay.io/owner/app@sha256:" + digest:          "quay.io/owner/app@sha256:" + digest,
		"docker.io/library/python:3-alpine":           "docker.io/library/python:3-alpine",
		"docker.io/library/some__thing/x-y.z:_latest": "docker.io/library/some__thing/x-y.z:_latest",
	} {
		if got, problem := ContainerImage(in); got != want || problem != "" {
			t.Errorf("%q: %q, %q", in, got, problem)
		}
	}
	for in, says := range map[string]string{
		"":                                 "Enter the image",
		"node":                             "Add the version",
		"ghcr.io/owner/app":                "Add the version",
		"example.com/app:1":                "docker.io, ghcr.io or quay.io",
		"localhost/app:1":                  "docker.io, ghcr.io or quay.io",
		"docker.io.evil.example/app:1":     "docker.io, ghcr.io or quay.io",
		"node:24@sha256:" + digest:         "not both",
		"docker.io/node:-v/etc:/etc":       "Add the version",
		"--privileged:1":                   "not the name of an image",
		"docker.io/../../etc/passwd:1":     "not the name of an image",
		"oci-archive:/etc/shadow:1":        "docker.io, ghcr.io or quay.io",
		"node:24 --privileged":             "not the name of an image",
		"node:24\n--privileged":            "not the name of an image",
		"docker.io/library/NODE:24":        "not the name of an image",
		"node:" + strings.Repeat("a", 129): "not the name of an image",
	} {
		if got, problem := ContainerImage(in); got != "" || !strings.Contains(problem, says) {
			t.Errorf("%q: %q, %q", in, got, problem)
		}
	}
}

func TestContainerCommandIsReadAndWrittenBack(t *testing.T) {
	for in, want := range map[string][]string{
		"":                             nil,
		"node server.js":               {"node", "server.js"},
		`sh -c "a 'b' c"  'x "y"' ''`:  {"sh", "-c", "a 'b' c", `x "y"`, ""},
		`a"b c"d $HOME ; %h \n && x>y`: {"ab cd", "$HOME", ";", "%h", `\n`, "&&", "x>y"},
	} {
		got, problem := SplitCommand(in)
		if problem != "" || !slices.Equal(got, want) {
			t.Errorf("%q: %q, %q", in, got, problem)
		}
		if again, problem := SplitCommand(JoinCommand(got)); problem != "" || !slices.Equal(again, got) {
			t.Errorf("%q written back as %q gives %q", in, JoinCommand(got), again)
		}
	}
	if again, _ := SplitCommand(JoinCommand([]string{`both ' and "`})); !slices.Equal(again, []string{`both ' and "`}) {
		t.Errorf("both quotes: %q", again)
	}
	if _, problem := SplitCommand("sh -c 'open"); !strings.Contains(problem, "not closed") {
		t.Errorf("open quote: %q", problem)
	}
}

// The units name everything the app may do on the server. The secret name is
// in none, nor a value of the environment: every user of the server can read
// a unit file.
func TestContainerUnits(t *testing.T) {
	id := strings.Repeat("ab", 32)
	b := containerBox{UID: 20000, Username: "fixtureacct", Home: "/home/fixtureacct", Limits: AccountLimits{Processes: 100, MemoryMiB: 768, CPUPercent: 150}, EnvFile: "/var/lib/sifruno-broker/apps/" + strings.Repeat("c", 32) + ".env-3"}
	files, err := containerUnits(b, containerSettings{Image: "docker.io/library/node:24", ImageID: id, Port: 3000, Command: []string{"node", "%h/$HOME", `a"b\c'd`, "x y"}, Env: 3, EnvNames: []string{"SECRET_KEY"}}, "lswrkr")
	if err != nil || len(files) != 3 {
		t.Fatal(files, err)
	}
	app, socket, web := string(files["sifruno-app-20000.service"]), string(files["sifruno-app-20000.socket"]), string(files["sifruno-app-web-20000.service"])
	for _, line := range []string{
		"\nUser=fixtureacct\n", "\nGroup=fixtureacct\n", "\nSlice=user-20000.slice\n", "\nCapabilityBoundingSet=\n", "\nAmbientCapabilities=\n",
		"\nMemoryMax=768M\n", "\nCPUQuota=150%\n", "\nLoadCredential=env:" + b.EnvFile + "\n", "\nBindReadOnlyPaths=/dev/null:/etc/subuid /dev/null:/etc/subgid\n",
		"\nWantedBy=multi-user.target\n",
	} {
		if !strings.Contains(app, line) {
			t.Errorf("the app's unit has no line %q", strings.TrimSpace(line))
		}
	}
	// The unit is ready by conmon's PID file, not by podman's message, which a
	// busy systemd loses: it then ends an app that runs.
	if !strings.Contains(app, "\nType=forking\nPIDFile=/run/sifruno-app-20000/pid\nRuntimeDirectory=sifruno-app-20000\n") ||
		!strings.Contains(app, `"--sdnotify=ignore" "--conmon-pidfile=/run/sifruno-app-20000/pid"`) || strings.Contains(app, "\nType=notify") {
		t.Errorf("the app's unit does not learn from the PID file that the app runs:\n%s", app)
	}
	var command string
	for _, line := range strings.Split(app, "\n") {
		if strings.HasPrefix(line, "ExecStart=") {
			command = line
		}
	}
	for _, word := range []string{`"--cap-drop=all"`, `"--security-opt=no-new-privileges"`, `"--read-only"`, `"--user=0"`, `"--pull=never"`, `"--volume=/home/fixtureacct/app-data:/data:Z,nosuid,nodev"`, `"` + id + `"`, `"node" "%%h/$$HOME" "a\"b\\c'd" "x y"`} {
		if !strings.Contains(command, word) {
			t.Errorf("the command has no %s\n%s", word, command)
		}
	}
	for _, never := range []string{"label=disable", "--privileged", "--network=host", "--device", "--publish", "SECRET_KEY", "--userns=host"} {
		if strings.Contains(app+socket+web, never) {
			t.Errorf("a unit holds %q", never)
		}
	}
	for _, line := range []string{"\nListenStream=/run/sifruno-apps/20000.sock\n", "\nSocketUser=lswrkr\n", "\nSocketMode=0600\n"} {
		if !strings.Contains(socket, line) {
			t.Errorf("the socket has no line %q", strings.TrimSpace(line))
		}
	}
	if !strings.Contains(web, "\nUser=fixtureacct\n") || strings.Contains(web, "\nRestart=") {
		t.Errorf("the way in:\n%s", web)
	}
	// systemd is done with a stop before the broker is: the way in ends first,
	// then the app, each at the latest when its own time is over.
	most := unitSeconds(t, web, "TimeoutStopSec") + unitSeconds(t, app, "TimeoutStopSec")
	if most+5*time.Second > containerStopTime {
		t.Errorf("the units take up to %v to stop, the broker waits %v", most, containerStopTime)
	}
	// Neither unit is started without end.
	for name, unit := range map[string]string{"app": app, "way in": web} {
		if burst := unitValue(t, unit, "StartLimitBurst"); burst == "0" || unitValue(t, unit, "StartLimitIntervalSec") == "0" {
			t.Errorf("the %s has no start limit", name)
		}
	}
	if unitValue(t, socket, "TriggerLimitIntervalSec") == "0" || unitValue(t, socket, "TriggerLimitBurst") == "0" {
		t.Error("the socket asks for the start without end")
	}
	// Its folder is there again when the owner deleted it.
	if !strings.Contains(app, "\nExecStartPre=/usr/bin/mkdir -p -m 0700 -- /home/fixtureacct/app-data\n") {
		t.Errorf("app-data is not made again:\n%s", app)
	}
	for name, change := range map[string]func(*containerBox, *containerSettings, *string){
		"a controller's UID":  func(b *containerBox, _ *containerSettings, _ *string) { b.UID = 990 },
		"a user with a line":  func(b *containerBox, _ *containerSettings, _ *string) { b.Username = "x\nUser=root" },
		"a home with a line":  func(b *containerBox, _ *containerSettings, _ *string) { b.Home = "/home/x\nUser=root" },
		"a home with a colon": func(b *containerBox, _ *containerSettings, _ *string) { b.Home = "/home/x:/etc" },
		"no image":            func(_ *containerBox, s *containerSettings, _ *string) { s.ImageID = "docker.io/library/x:1" },
		"a command line":      func(_ *containerBox, s *containerSettings, _ *string) { s.Command = []string{"a\nUser=root"} },
		"a web user":          func(_ *containerBox, _ *containerSettings, w *string) { *w = "x\nSocketMode=0666" },
	} {
		b, s, w := b, containerSettings{Image: "docker.io/library/x:1", ImageID: id, Port: 80, Env: 1}, "lswrkr"
		change(&b, &s, &w)
		if _, err := containerUnits(b, s, w); err == nil {
			t.Errorf("%s is written into a unit", name)
		}
	}
}

func unitValue(t *testing.T, unit, name string) string {
	t.Helper()
	for _, line := range strings.Split(unit, "\n") {
		if value, ok := strings.CutPrefix(line, name+"="); ok {
			return value
		}
	}
	t.Fatalf("no %s in\n%s", name, unit)
	return ""
}

func unitSeconds(t *testing.T, unit, name string) time.Duration {
	t.Helper()
	n, err := strconv.Atoi(unitValue(t, unit, name))
	if err != nil {
		t.Fatal(name, err)
	}
	return time.Duration(n) * time.Second
}

// Every app has SELinux categories of its own: two alike could read each
// other's files, if anything else let them.
func TestContainerLevelsDiffer(t *testing.T) {
	seen := map[string]int{}
	for uid := firstAccountID; uid <= lastAccountID; uid++ {
		level := containerLevel(uid)
		if other, twice := seen[level]; twice {
			t.Fatalf("UID %d and %d have the level %s", other, uid, level)
		}
		seen[level] = uid
	}
}

func TestContainerFailuresAreTold(t *testing.T) {
	for printed, step := range map[string]string{
		"Error: unable to copy from source docker://docker.io/library/nope:1: initializing source: reading manifest 1 in docker.io/library/nope: errors:\ndenied: requested access to the resource is denied\nunauthorized: authentication required": StepImageMissing,
		"Error: reading manifest 99 in docker.io/library/node: manifest unknown":                                                            StepImageMissing,
		"Error: toomanyrequests: You have reached your pull rate limit":                                                                     StepImageLimit,
		"Error: choosing an image from manifest list: no image found in image index for architecture \"amd64\", variant \"\", OS \"linux\"": StepImageMachine,
		"Error: writing blob: adding layer with blob: write /usr/lib/x: disk quota exceeded":                                                StepDiskFull,
		"Error: something nobody has seen": StepImageDownload,
	} {
		if got := containerFailure(printed); got.Step != step || got.Detail == "" {
			t.Errorf("%.60q: %s, %q", printed, got.Step, got.Detail)
		}
	}
}

func TestContainerInput(t *testing.T) {
	if !validContainerInput(ContainerInput{Image: "docker.io/library/x:1", Port: 1, Reason: "x", Env: []ContainerEnv{{Name: "A"}}}) ||
		validContainerInput(ContainerInput{Image: "docker.io/library/x:1", Port: 1, Reason: "x", Env: []ContainerEnv{{Name: "A"}, {Name: "A"}}}) ||
		validContainerInput(ContainerInput{Image: "node:24", Port: 1, Reason: "x"}) {
		t.Error("the broker's own check of an input")
	}
}
