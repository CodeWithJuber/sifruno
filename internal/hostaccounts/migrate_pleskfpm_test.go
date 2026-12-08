package hostaccounts

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"sifruno/internal/sitesource"
)

// A site whose PHP ran in the PHP-FPM Plesk runs for its domain (the
// "Dedicated FPM application") moves with the PHP version the systemd
// unit Plesk writes for that PHP-FPM runs, and with its pool's PHP
// settings; the php.ini the unit hands PHP-FPM (-c), a whole php.ini Plesk
// merges the domain's settings into, is named as not carried.

const (
	pleskBlogConf = "/var/www/vhosts/system/blog.example.test/etc/php-fpm.conf"
	pleskBlogINI  = "/var/www/vhosts/system/blog.example.test/etc/php.ini"
	pleskBlogUnit = "/usr/lib/systemd/system/plesk-php83-fpm_blog.example.test_12.service"
)

// pleskBlogPool is FPMPoolsCommand's answer for the blog's own php-fpm.conf
// (the shape Plesk Obsidian 18.0.69 generates, sitesource's
// FPMPoolsCommand) and, with unit, the unit Plesk starts it with.
func pleskBlogPool(unit bool) string {
	answer := "=> " + pleskBlogConf + "\n6:[global]\n10:[blog.example.test]\n12:prefix = /var/www/vhosts/system/$pool\n16:listen = php-fpm.sock\n" +
		"28:php_value[memory_limit] = 1024M\n29:php_admin_value[max_execution_time] = 600\n<=\n"
	if unit {
		answer += "~> " + pleskBlogUnit + "\n5:ExecStart=/opt/plesk/php/8.3/sbin/php-fpm -c " + pleskBlogINI + " --fpm-config " + pleskBlogConf + " --nodaemonize\n"
	}
	return answer
}

func TestServerPlanTakesThePleskUnitsPHPVersion(t *testing.T) {
	s, f, m := serverMigrate(t)
	// nginx hands the blog's PHP to the socket below the pool's prefix, as
	// Plesk writes fastcgi_pass for a domain's own PHP-FPM served by nginx.
	const pass = "fastcgi_pass unix:/run/php-fpm/www.sock;"
	if strings.Count(serverDump, pass) != 1 {
		t.Fatal("serverDump changed")
	}
	f.answers[sitesource.NginxDumpCommand] = strings.Replace(serverDump, pass, `fastcgi_pass "unix:/var/www/vhosts/system/blog.example.test/php-fpm.sock";`, 1)
	f.answers[sitesource.FPMPoolsCommand] = pleskBlogPool(true)
	f.answers[sitesource.FPMVersionsCommand] = "== /opt/plesk/php/8.2/sbin/php-fpm PHP 8.2.30 (fpm-fcgi) (built: Nov 20 2025 10:00:00)\n" +
		"== /opt/plesk/php/8.3/sbin/php-fpm PHP 8.3.28 (fpm-fcgi) (built: Nov 20 2025 10:00:00)\n"
	f.site = scannedSite(t, map[string]string{"index.php": "<?php echo 1;\n"})
	input := MigrationPlanInput{Username: "blog", Site: "blog.example.test", Reason: "Move a website here"}
	plan, err := s.planMigration(context.Background(), m.ID, input, "test operator")
	if err != nil || plan.Site == nil || plan.Site.Server != "nginx" {
		t.Fatalf("plan = %+v %v", plan, err)
	}
	if plan.Site.PHPSource != "php8.3-fpm" || plan.PHPSource != "php8.3-fpm" {
		t.Errorf("PHP %q (plan %q), want php8.3-fpm", plan.Site.PHPSource, plan.PHPSource)
	}
	moved := map[string]MigrationFolder{}
	for _, c := range plan.Converted {
		moved[c.Path] = c
	}
	if c := moved["memory_limit"]; len(moved) != 2 || c.File != pleskBlogConf || c.Rule != "PHP setting 1024M" {
		t.Errorf("converted %+v", plan.Converted)
	}
	if c := moved["max_execution_time"]; c.File != pleskBlogConf || c.Rule != "PHP setting 600"+lockedPHPText {
		t.Errorf("max_execution_time = %+v", c)
	}
	notes := notesText(plan.NotCarried)
	for _, line := range []string{
		"php " + pleskBlogINI + ": The PHP-FPM Plesk runs for the website's domain read PHP settings from " + pleskBlogINI + " too (php-fpm -c in " + pleskBlogUnit + " line 5). " +
			"Plesk writes that file as a whole php.ini: the PHP version's php.ini with the service plan's and the domain's settings merged in, so the website's own settings cannot be told apart from the server's there, and the file is not carried.",
		"info /etc/nginx/conf.d/blog.conf line 1: The website's PHP ran in the PHP-FPM Plesk runs for its domain (" + pleskBlogConf + "), which the systemd unit Plesk writes for it runs with /opt/plesk/php/8.3/sbin/php-fpm (" + pleskBlogUnit + " line 5), PHP 8.3, so that is its version.",
	} {
		if !strings.Contains(notes, line) {
			t.Errorf("not carried lacks %q:\n%s", line, notes)
		}
	}

	// A large Plesk server's answer: the blog's file and unit first, then
	// as many domains' files and units as the command reads, which pass
	// 1 MiB together. The plan still takes the unit's version.
	var big strings.Builder
	big.WriteString(pleskBlogPool(true))
	for i := range sitesource.MaxFPMUnits - 1 {
		domain := "d" + strconv.Itoa(10000+i) + ".example.test"
		system := "/var/www/vhosts/system/" + domain
		big.WriteString("=> " + system + "/etc/php-fpm.conf\n6:[global]\n10:[" + domain + "]\n12:prefix = /var/www/vhosts/system/$pool\n16:listen = php-fpm.sock\n")
		for j := range 12 {
			big.WriteString(strconv.Itoa(30+j) + ":php_value[open_basedir] = \"/var/www/vhosts/" + domain + "/:/tmp/\"\n")
		}
		big.WriteString("<=\n~> /usr/lib/systemd/system/plesk-php82-fpm_" + domain + "_1.service\n5:ExecStart=/opt/plesk/php/8.2/sbin/php-fpm -c " + system + "/etc/php.ini --fpm-config " + system + "/etc/php-fpm.conf --nodaemonize\n")
	}
	if big.Len() <= 1<<20 || big.Len() > maxFPMPoolsAnswer {
		t.Fatalf("the large answer is %d bytes", big.Len())
	}
	f.answers[sitesource.FPMPoolsCommand] = big.String()
	plan, err = s.planMigration(context.Background(), m.ID, input, "test operator")
	if err != nil || plan.Site == nil || plan.Site.PHPSource != "php8.3-fpm" {
		t.Fatalf("with %d bytes of pools: plan = %+v %v", big.Len(), plan, err)
	}

	// Without the unit the version is not known, as before: the old
	// server runs two.
	f.answers[sitesource.FPMPoolsCommand] = pleskBlogPool(false)
	plan, err = s.planMigration(context.Background(), m.ID, input, "test operator")
	if err != nil || plan.Site == nil {
		t.Fatalf("plan = %+v %v", plan, err)
	}
	notes = notesText(plan.NotCarried)
	if plan.Site.PHPSource != "" || !strings.Contains(notes, "the old server runs PHP 8.2, 8.3, so the website's version is not known.") ||
		!strings.Contains(notes, "php "+pleskBlogINI+": The PHP-FPM Plesk runs for the website's domain read PHP settings from "+pleskBlogINI+" too (php-fpm -c, as the systemd units Plesk writes") {
		t.Errorf("without the unit: PHP %q, not carried:\n%s", plan.Site.PHPSource, notes)
	}
}
