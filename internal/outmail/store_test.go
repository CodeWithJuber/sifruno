package outmail

import (
	"errors"
	"os"
	"testing"
)

func asField(err error, target **FieldError) bool { return errors.As(err, target) }

func mustStat(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestPlainAddress(t *testing.T) {
	for in, want := range map[string]string{"anna@example.com": "anna@example.com", "anna@bücher.example": "anna@xn--bcher-kva.example", "анна@example.com": "", "a b@example.com": "", "anna@exa<mple": ""} {
		if got, err := PlainAddress(in); got != want || (err == nil) != (want != "") {
			t.Errorf("%s: %q %v", in, got, err)
		}
	}
}
