package pleskbackup

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"sifruno/internal/cpmove"
	"sifruno/internal/cyberbackup"
	"sifruno/internal/sitemodel"
)

// says opens the backup and wants each text in its notes, or, for one that
// starts with "refused: ", in the refusal.
func says(t *testing.T, name string, members []member, want ...string) (*cpmove.Archive, mapSink) {
	t.Helper()
	a, sink, err := open(t, tarOf(t, members...))
	for _, w := range want {
		if text, refused := strings.CutPrefix(w, "refused: "); refused {
			var r *Refusal
			if !errors.As(err, &r) || !strings.Contains(r.Text, text) {
				t.Errorf("%s: %v, want a refusal that says %q", name, err, text)
			}
			return nil, nil
		}
	}
	if err != nil {
		t.Errorf("%s: %v", name, err)
		return nil, nil
	}
	for _, w := range want {
		if absent, not := strings.CutPrefix(w, "not: "); not {
			if strings.Contains(notes(a.Site), absent) {
				t.Errorf("%s: a note says %q:\n%s", name, absent, notes(a.Site))
			}
		} else if !strings.Contains(notes(a.Site), w) {
			t.Errorf("%s: no note says %q:\n%s", name, w, notes(a.Site))
		}
	}
	return a, sink
}

// What keeps someone out counts wherever in the site's settings it stands,
// and a setting this reader does not know is never passed over in silence.
func TestProtectionElsewhere(t *testing.T) {
	const pdir = "<pdir name=\"/members\"><pduser name=\"u\"/></pdir>"
	for name, c := range map[string]struct {
		change []string
		want   string
	}{
		"a folder in phosting":          {[]string{"   <limits-and-permissions>", pdir + "<limits-and-permissions>"}, "refused: password-protected folder (/members)"},
		"a folder in the domain":        {[]string{"  <preferences>\n", "  <preferences>" + pdir + "\n"}, "refused: password-protected folder (/members)"},
		"settings in the domain":        {[]string{"  <preferences>\n", "  <preferences><web-settings>" + webSetting("deny", "192.0.2.1") + "</web-settings>\n"}, "refused: addresses that may not see it"},
		"a name that may keep out":      {[]string{webSetting("deny", ""), webSetting("accessRestriction", "192.0.2.1")}, "refused: may limit who sees it (accessRestriction"},
		"the same, off":                 {[]string{webSetting("deny", ""), webSetting("accessRestriction", "false")}, "not: accessRestriction"},
		"a name nobody knows":           {[]string{webSetting("deny", ""), webSetting("somethingNew", "7")}, "that Sifruno does not know: somethingNew."},
		"nginx's own":                   {[]string{webSetting("deny", ""), webSetting("nginxCacheSize", "5")}, "not: nginxCacheSize"},
		"a list written as attributes":  {[]string{webSetting("deny", ""), `<setting name="deny" value="192.0.2.1"/>`}, "refused: addresses that may not see it"},
		"something that is no setting":  {[]string{webSetting("deny", ""), `<rule name="x"/>`}, "refused: could not be read"},
		"a setting with something more": {[]string{webSetting("deny", ""), `<setting><name>x</name><value>1</value><when>y</when></setting>`}, "refused: could not be read"},
		"another site's stay its own":   {nil, "blog.example.com of the same subscription is not set up here"},
	} {
		says(t, name, backup(t, c.change...), c.want)
	}
	a, _ := says(t, "PHP as attributes", backup(t, "<setting><name>memory_limit</name><value>512M</value></setting>", `<setting name="memory_limit" value="256M"/><setting><value>1</value></setting>`), "PHP settings that could not be read were not carried (1)")
	if a != nil && (len(a.Site.PHP.Settings) == 0 || a.Site.PHP.Settings[0].Value != "256M") {
		t.Errorf("PHP %+v", a.Site.PHP.Settings)
	}
	bare := backup(t, webSetting("directoryIndex", "home.php")+webSetting("additionalSettings", "Header set X-Test one")+webSetting("deny", ""), "", `<web-settings vhost-name="example.com"></web-settings>`, "")
	says(t, "no web server settings", append(bare[:4:4], bare[5:]...), "says nothing of the website's settings in Plesk's web server")
	says(t, "web server settings", backup(t), "not: says nothing of the website's settings")
}

// Every part of the backup is carried or named.
func TestPartsLeftOut(t *testing.T) {
	part := func(name string, m ...member) member { return file(name+"_"+stamp+".tzst", tzst(t, m...)) }
	says(t, "parts", append(backup(t),
		part("backup_private", file("a", "x")), part("backup_web-users", file("w/index.html", "x")),
		part("sites/fwd.example.com/backup_user-data", file("index.html", "x")),
		part("sites/nobody.example.com/backup_user-data", file("index.html", "x")),
		part("sites/fwd.example.com/databases/sdb/backup_sqldump", file("sdb", "x"))),
		"Parts of the backup that Sifruno does not carry: backup_private_"+stamp+".tzst, backup_web-users_"+stamp+".tzst, sites/fwd.example.com/databases/sdb/backup_sqldump_"+stamp+".tzst, sites/nobody.example.com/backup_user-data_"+stamp+".tzst.",
		"fwd.example.com of the same subscription is not set up here. Its files are in a part of the backup of their own (sites/fwd.example.com), which was not carried.")
	says(t, "nothing else", backup(t), "not: Parts of the backup", "not: carry the date")

	members := backup(t)
	members[1] = userData(t, dir("lib"), file("lib/app.php", "<?php"), dir("var"), file("var/data.sqlite", "x"), dir("cgi-bin"), file("cgi-bin/form.pl", "x"))
	_, sink := says(t, "folders with Plesk's names", members, "the old server's own programs: etc, lib, logs, var. If one of them is a folder of your own, copy it", "The files in cgi-bin come along, but this server does not run them")
	if sink["home/cgi-bin/form.pl"] != "f:x" || sink["home/lib/app.php"] != "" {
		t.Errorf("%v", sink)
	}
	members = backup(t)
	members[2].name = strings.Replace(members[2].name, stamp, "2612281730", 1)
	says(t, "another date", members, "do not all carry the date of its settings file (1 do not)")
	says(t, "the folder twice", append(backup(t), file("backup_user-data_2612281730.tzst", tzst(t, file("httpdocs/old", "x")))), "refused: holds the website's folder more than once")
}

// The database has the account's prefix already, its user has not: the
// model says so, so that wp-config.php is changed.
func TestOnlyTheUserIsRenamed(t *testing.T) {
	members := backup(t, `name="wp_x7k"`, `name="exampleftp_wp"`, `path="databases/wp_x7k"`, `path="databases/exampleftp_wp"`)
	for i := range members {
		members[i].name = strings.Replace(members[i].name, "wp_x7k", "exampleftp_wp", 1)
	}
	members[1] = file(members[1].name, tzst(t, dir("httpdocs"), file("httpdocs/wp-config.php", strings.Replace(wpConfig, "wp_x7k", "exampleftp_wp", 1))))
	a, _ := says(t, "the user alone", members, "The database exampleftp_wp keeps its name and its user wpuser becomes exampleftp_wpuser")
	if a == nil {
		return
	}
	if d := a.Site.Databases[0]; d.Name != "exampleftp_wp" || d.SourceName != "exampleftp_wp" {
		t.Errorf("%+v", d)
	}
	if u := a.Site.Users[0]; u.Name != "exampleftp_wpuser" || u.SourceName != "wpuser" {
		t.Errorf("%+v", u)
	}
}

// Two names that Plesk cuts to one folder both get what is in it.
func TestLongSiteNames(t *testing.T) {
	long := strings.Repeat("a", 40) + ".example"
	sites := `<site name="` + long + `.com" www-root="one"/><site name="` + long + `.net" www-root="two"/>`
	conf := file("sites/"+long[:47]+"/backup_conf_"+stamp+".tzst", tzst(t, file("vhost.conf", "Require ip 192.0.2.1")))
	a, _ := says(t, "cut names", append(backup(t, `<site name="fwd.example.com" www-root="fwd"/>`, sites), conf), long+".com of the same", long+".net of the same")
	if a != nil && strings.Count(notes(a.Site), "a settings file of its own (vhost.conf)") != 2 {
		t.Errorf("%s", notes(a.Site))
	}
	sites = strings.Replace(sites, `"two"`, `"httpdocs/two"`, 1)
	says(t, "one of them in the website", append(backup(t, `<site name="fwd.example.com" www-root="fwd"/>`, sites), conf), "refused: "+long+".net has a settings file of its own")
}

func TestDuplicates(t *testing.T) {
	says(t, "the website's certificate", backup(t, `<certificate name="another">`, `<certificate name="mine">`), "refused: the subscription has two of that name")
	says(t, "another certificate", backup(t, `<certificate name="another">`, `<certificate name="b"/><certificate name="b">`), "other certificates are not carried (2)")
	says(t, "a database", backup(t, `<database name="shop" type="mysql"/>`, `<database name="shop" type="mysql"/><database name="shop" type="mysql"/>`), "refused: two databases named shop")
	says(t, "a certificate in letters nobody knows", backup(t, "<certificate-data>CERT</certificate-data><private-key>KEY</private-key>", `<certificate-data encoding="url">CERT</certificate-data><private-key encoding="url">KEY</private-key>`), "The certificate the website used could not be read")
}

// However many websites the subscription has, what is said once is still
// said, and those that kept someone out come first.
func TestManySites(t *testing.T) {
	var sites strings.Builder
	for i := range 300 {
		fmt.Fprintf(&sites, `<site name="s%d.example.com" www-root="s%d"/>`, i, i)
	}
	sites.WriteString(`<site name="closed.example.com" www-root="c"><pdir name="/x"/></site>`)
	a, _ := says(t, "many", backup(t, `<site name="fwd.example.com" www-root="fwd"/>`, sites.String()), "closed.example.com of the same subscription", "262 more websites of the same subscription are not set up here", "Email accounts and their mail are not carried", "plan, limits and owner are not carried")
	if a != nil && len(a.Site.NotCarried) > sitemodel.MaxNotCarried {
		t.Errorf("%d notes", len(a.Site.NotCarried))
	}
	var databases strings.Builder
	for i := range 250 {
		fmt.Fprintf(&databases, `<database name="d%d" type="mysql"/>`, i)
	}
	a, _ = says(t, "many databases", backup(t, `<database name="shop" type="mysql"/>`, databases.String()), "More things do not move than this list shows", "wp_x7k becomes exampleftp_wp_x7k", "Email accounts and their mail are not carried", "plan, limits and owner are not carried")
	if a != nil && len(a.Site.NotCarried) != sitemodel.MaxNotCarried {
		t.Errorf("%d notes", len(a.Site.NotCarried))
	}
}

// What lies behind the end of the archives inside counts against the bound
// of the whole backup, and a person's own directives are bounded in all.
func TestInnerBounds(t *testing.T) {
	w, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	tail := string(w.EncodeAll([]byte(tarOf(t, file("httpd.conf", "x"))+strings.Repeat("\x00", 2<<20)), nil))
	limits := cpmove.DefaultLimits()
	limits.MaxExpandedBytes = 16 << 20
	for n, want := range map[int]error{4: nil, 12: cpmove.ErrLimit} {
		members := backup(t)
		for i := range n {
			members = append(members, file(fmt.Sprintf("sites/s%d.example.com/backup_conf_%s.tzst", i, stamp), tail))
		}
		if _, err := Open(context.Background(), strings.NewReader(tarOf(t, members...)), limits, mapSink{}, cyberbackup.Names{}); !errors.Is(err, want) {
			t.Errorf("%d tails: %v", n, err)
		}
	}
	members, own := backup(t), []member{}
	for i := range 6 {
		own = append(own, file(fmt.Sprintf("%d/vhost.conf", i), strings.Repeat("# nothing\n", 90000)))
	}
	members[4] = file(members[4].name, tzst(t, own...))
	if _, _, err := open(t, tarOf(t, members...)); !errors.Is(err, cpmove.ErrLimit) {
		t.Errorf("directives: %v", err)
	}
}

// A pattern a person wrote never costs far more than its length.
func TestPatternCost(t *testing.T) {
	for name, line := range map[string]string{"counted": "ProxyPassMatch q(x{1000}) y\n", "nested": "ProxyPassMatch q((x{25}){39}) y\n"} {
		start := time.Now()
		closes(apache, []byte(strings.Repeat(line, maxMetadataFile/len(line))))
		if took := time.Since(start); took > 20*time.Second {
			t.Errorf("%s: %v", name, took)
		} else {
			t.Logf("%s: %v", name, took)
		}
	}
}
