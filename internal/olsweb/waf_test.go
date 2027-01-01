package olsweb

import (
	"errors"
	"strings"
	"testing"
)

func TestWAFDetectMode(t *testing.T) {
	s := baseServer()
	s.WAF = &WAF{Mode: WAFDetect}
	files, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	server := string(files[ServerConfigPath])
	if !strings.Contains(server, "\nSecRuleEngine DetectionOnly\n`\n") || strings.Contains(server, "SecRuleEngine On") {
		t.Fatalf("detect mode did not render DetectionOnly:\n%s", server)
	}
	if !strings.Contains(server, "  modsecurity_rules_file  "+WAFConfigFile+"\n") {
		t.Fatalf("the base file is not named:\n%s", server)
	}
	// No site has settings of its own: no vhost has a module block.
	for path, data := range files {
		if path != ServerConfigPath && strings.Contains(string(data), "mod_security") {
			t.Errorf("%s has a mod_security block", path)
		}
	}
}

func TestWAFOffRendersNothing(t *testing.T) {
	s := baseServer()
	s.Sites[0].WAF = SiteWAF{Off: true}
	s.Sites[1].WAF = SiteWAF{RulesOff: []int{942100}, WordPress: true}
	files, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	for path, data := range files {
		if strings.Contains(string(data), "mod_security") || strings.Contains(string(data), "`") {
			t.Errorf("%s names the WAF while the server's is off", path)
		}
	}
}

func TestWAFSiteBlocks(t *testing.T) {
	s := baseServer()
	s.WAF = &WAF{Mode: WAFBlock}
	s.Sites[0].WAF = SiteWAF{Off: true, RulesOff: []int{942100}, WordPress: true} // off wins
	s.Sites[1].WAF = SiteWAF{RulesOff: []int{941100, 942100}}
	s.Sites[2].WAF = SiteWAF{Off: true} // suspended: nothing
	s.Sites[3].WAF = SiteWAF{WordPress: true}
	files, err := Render(s)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"blog":   "\nmodule mod_security {\n  modsecurity             off\n  ls_enabled              1\n}\n",
		"legacy": "\nmodule mod_security {\n  modsecurity_rules       `\nSecRuleRemoveById 941100 942100\n`\n  ls_enabled              1\n}\n",
		"iso":    "\nmodule mod_security {\n  modsecurity_rules       `\nSecRuleRemoveById 9507099\n`\n  ls_enabled              1\n}\n",
	}
	for _, v := range s.Sites {
		got := string(files[VhostConfigPath(v.Name)])
		block, ok := want[v.Name]
		switch {
		case ok && strings.Count(got, "module mod_security") != 1:
			t.Errorf("%s: want one module block, got:\n%s", v.Name, got)
		case ok && !strings.Contains(got, block):
			t.Errorf("%s: want\n%s\ngot:\n%s", v.Name, block, got)
		case !ok && strings.Contains(got, "mod_security"):
			t.Errorf("%s: want no module block, got:\n%s", v.Name, got)
		}
	}
}

func TestWAFValidation(t *testing.T) {
	many := make([]int, MaxWAFRulesOff+1)
	for i := range many {
		many[i] = 920000 + i
	}
	cases := []struct {
		name  string
		waf   *WAF
		site  SiteWAF
		field string
	}{
		{"mode", &WAF{Mode: "on"}, SiteWAF{}, "waf.mode"},
		{"empty mode", &WAF{}, SiteWAF{}, "waf.mode"},
		{"blocking evaluation", nil, SiteWAF{RulesOff: []int{949110}}, "sites[0].waf.rules_off[0]"},
		{"initialization", nil, SiteWAF{RulesOff: []int{901100}}, "sites[0].waf.rules_off[0]"},
		{"the plugin's own rule", nil, SiteWAF{RulesOff: []int{WAFWordPressRule}}, "sites[0].waf.rules_off[0]"},
		{"own rule", nil, SiteWAF{RulesOff: []int{200002}}, "sites[0].waf.rules_off[0]"},
		{"negative", nil, SiteWAF{RulesOff: []int{-942100}}, "sites[0].waf.rules_off[0]"},
		{"unsorted", nil, SiteWAF{RulesOff: []int{942100, 941100}}, "sites[0].waf.rules_off[1]"},
		{"twice", nil, SiteWAF{RulesOff: []int{942100, 942100}}, "sites[0].waf.rules_off[1]"},
		{"too many", nil, SiteWAF{RulesOff: many}, "sites[0].waf.rules_off"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := baseServer()
			s.WAF = c.waf
			s.Sites[0].WAF = c.site
			_, err := Render(s)
			var fe *FieldError
			if !errors.As(err, &fe) || fe.Field != c.field {
				t.Fatalf("want a field error for %s, got %v", c.field, err)
			}
		})
	}
	s := baseServer()
	s.WAF = &WAF{Mode: WAFBlock}
	s.Sites[0].WAF = SiteWAF{RulesOff: []int{911100, 944999, 950000, 956999}}
	if _, err := Render(s); err != nil {
		t.Fatalf("the ends of the ranges: %v", err)
	}
}

func TestWAFRuleAllowed(t *testing.T) {
	for _, id := range []int{911000, 920420, 942100, 944999, 950000, 956999} {
		if !WAFRuleAllowed(id) {
			t.Errorf("%d refused", id)
		}
	}
	for _, id := range []int{0, 200002, 900990, 910999, 945000, 949110, 949999, 957000, 959100, 980170, 9507099} {
		if WAFRuleAllowed(id) {
			t.Errorf("%d allowed", id)
		}
	}
}
