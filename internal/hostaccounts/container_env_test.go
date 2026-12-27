package hostaccounts

import (
	"strings"
	"testing"
)

func text(v string) *string { return &v }

func TestContainerEnvironment(t *testing.T) {
	for name, e := range map[string]ContainerEnv{
		"digit first":   {Name: "1A", Value: text("x")},
		"empty name":    {Name: "", Value: text("x")},
		"name with =":   {Name: "A=B", Value: text("x")},
		"every name":    {Name: "A*", Value: text("x")},
		"the port":      {Name: "PORT", Value: text("1")},
		"two lines":     {Name: "A", Value: text("one\nB=two")},
		"line of Unix":  {Name: "A", Value: text("one\rB=two")},
		"null":          {Name: "A", Value: text("a\x00b")},
		"long":          {Name: "A", Value: text(strings.Repeat("x", maxContainerValue+1))},
		"not text":      {Name: "A", Value: text("\xff")},
		"line of UTF-8": {Name: "A", Value: text("a\u2028b")},
	} {
		problem := CheckContainerEnv(e)
		if problem == "" {
			t.Errorf("%s is taken", name)
		}
		if e.Value != nil && len(*e.Value) > 3 && strings.Contains(problem, *e.Value) {
			t.Errorf("%s: the value is in the answer %q", name, problem)
		}
	}
	values := map[string]string{"A": " lead and trail ", "B": `"quoted" 'too'`, "C": "a=b#c $HOME %h", "D": "", "e_1": "é"}
	if got := readEnvFile(envFile(values)); len(got) != len(values) || got["A"] != values["A"] || got["B"] != values["B"] || got["C"] != values["C"] || got["e_1"] != "é" {
		t.Fatalf("read back %q", got)
	}
}
