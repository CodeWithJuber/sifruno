package hostaccounts

import (
	"context"
	"slices"
	"strings"
	"testing"

	"sifruno/internal/sitesource"
)

// modulesVhost is a mod_php site's virtual host written for two PHP
// versions: a top-level line, then a line for PHP 7's module and one for
// PHP 8's.
const modulesVhost = "<VirtualHost *:443>\n" +
	"    ServerName blog.example.test\n" +
	"    DocumentRoot /var/www/blog\n" +
	"    php_value memory_limit 111M\n" +
	"    <IfModule mod_php7.c>\n" +
	"        php_value max_execution_time 17\n" +
	"    </IfModule>\n" +
	"    <IfModule mod_php.c>\n" +
	"        php_value max_input_vars 2000\n" +
	"    </IfModule>\n" +
	"</VirtualHost>\n"

// A move reads which PHP module the old server's Apache loads from its own
// list (httpd -M), and carries the lines in the <IfModule> section for that
// module only; the other's lines did nothing there, which the plan says.
// An Apache that does not list its modules leaves both sections not known.
func TestServerPlanReadsWhichPHPModuleApacheLoads(t *testing.T) {
	s, f, m := serverMigrate(t)
	apacheOnly(t, f, modPHPConf, modulesVhost)
	f.answers[sitesource.ApacheModulesCommand] = "Loaded Modules:\n core_module (static)\n so_module (static)\n mpm_prefork_module (shared)\n php_module (shared)\n"
	f.site = scannedSite(t, map[string]string{"index.php": "<?php echo 1;\n"})
	input := MigrationPlanInput{Username: "blog", Site: "blog.example.test", Reason: "Move a website here"}
	plan, err := s.planMigration(context.Background(), m.ID, input, "test operator")
	if err != nil || plan.Site == nil || plan.Site.Server != "apache" {
		t.Fatalf("plan = %+v %v", plan, err)
	}
	if !slices.Contains(f.commands, sitesource.ApacheModulesCommand) {
		t.Fatalf("httpd -M was not run: %q", f.commands)
	}
	moved := map[string]string{}
	for _, c := range plan.Converted {
		moved[c.Path] = c.File + " " + c.Rule
	}
	if len(moved) != 2 || moved["memory_limit"] != modPHPConf+" PHP setting 111M" || moved["max_input_vars"] != modPHPConf+" PHP setting 2000" {
		t.Errorf("converted %+v", plan.Converted)
	}
	notes := notesText(plan.NotCarried)
	if !strings.Contains(notes, "php "+modPHPConf+" line 6: php_value max_execution_time: it is inside <IfModule mod_php7.c> ("+modPHPConf+" line 5), which Apache reads only when PHP 7's module is loaded, and the list of modules the old server's Apache loads (httpd -M) names PHP 8's module, php_module, so the line did nothing on the old server. It is not carried.") {
		t.Errorf("not carried:\n%s", notes)
	}
	if strings.Contains(notes, "Sifruno counts ") || strings.Contains(notes, "max_input_vars") {
		t.Errorf("not carried names what moved:\n%s", notes)
	}

	// Apache's list fails: which section held is not known.
	f.fails = map[string]fakeFailure{sitesource.ApacheModulesCommand: {out: "AH00526: Syntax error", code: 1}}
	plan, err = s.planMigration(context.Background(), m.ID, input, "test operator")
	if err != nil || plan.Site == nil {
		t.Fatalf("plan = %+v %v", plan, err)
	}
	moved = map[string]string{}
	for _, c := range plan.Converted {
		moved[c.Path] = c.File + " " + c.Rule
	}
	if len(moved) != 1 || moved["memory_limit"] == "" {
		t.Errorf("converted without the list %+v", plan.Converted)
	}
	notes = notesText(plan.NotCarried)
	for _, line := range []string{"6: php_value max_execution_time", "9: php_value max_input_vars"} {
		if !strings.Contains(notes, "php "+modPHPConf+" line "+line+": it is inside ") {
			t.Errorf("not carried without the list lacks line %s:\n%s", line, notes)
		}
	}
	if strings.Count(notes, "The old server's Apache did not list the modules it loads (httpd -M), so whether the line applied is not known.") != 2 {
		t.Errorf("not carried without the list:\n%s", notes)
	}
}
