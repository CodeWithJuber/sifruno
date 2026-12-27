package hostaccounts

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The environment of an app in a container (container.go). Its values are
// often passwords and keys, so they go one way: from the panel's form to a
// file of root's (container_env_linux.go), and from there to the app through
// systemd's LoadCredential. No answer, error, log line, unit file or argument
// of a program holds one; what can be asked for is the names.

const (
	maxContainerEnv   = 64
	maxContainerValue = 4096
)

var containerEnvPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// ContainerEnv is one variable. Value nil keeps the value it has. Values can
// be passwords: they go to the broker and to the app, and come back to nobody.
type ContainerEnv struct {
	Name  string  `json:"name"`
	Value *string `json:"value,omitempty"`
}

// CheckContainerEnv is a sentence about what is wrong with one variable, or
// "". It never repeats the value.
func CheckContainerEnv(e ContainerEnv) string {
	switch {
	case !containerEnvPattern.MatchString(e.Name):
		return "A variable's name has letters, digits and _ only, and does not start with a digit."
	case e.Name == "PORT":
		return "The app gets PORT from the port above, so it cannot be set here."
	case e.Value != nil && len(*e.Value) > maxContainerValue:
		return fmt.Sprintf("A value is at most %d bytes.", maxContainerValue)
	case e.Value != nil && !plainText(*e.Value):
		return "A value is one line of text. For a key of several lines, put a file into app-data and give the app its path below /data."
	}
	return ""
}

func plainText(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, func(c rune) bool { return unicode.IsControl(c) || c == '\u2028' || c == '\u2029' })
}

// envFile writes the values as podman's --env-file reads them: a line
// NAME=value each, taken as it stands, without quotes.
func envFile(values map[string]string) []byte {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	slices.Sort(names)
	var b strings.Builder
	for _, name := range names {
		b.WriteString(name + "=" + values[name] + "\n")
	}
	return []byte(b.String())
}

func readEnvFile(raw []byte) map[string]string {
	values := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		if name, value, ok := strings.Cut(line, "="); ok {
			values[name] = value
		}
	}
	return values
}
