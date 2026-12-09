package hostaccounts

import (
	"context"
	"reflect"
	"testing"

	"sifruno/internal/olsweb"
)

// Each PHP folder's settings are written by the site's rule: memory_limit
// no larger than the account's memory, -1 becomes that memory, and a lock
// stays a lock at the lower value. The rest, the paths and the order stay.
func TestSitePHPFoldersCapMemoryPerFolder(t *testing.T) {
	recorded := []olsweb.PHPFolder{
		{Path: "/blog/", Settings: []olsweb.PHPSetting{{Name: "display_errors", Value: "off", Flag: true}, {Name: "memory_limit", Value: "2G"}}},
		{Path: "/blog/wp-admin/", Settings: []olsweb.PHPSetting{{Name: "memory_limit", Value: "-1", Admin: true}, {Name: "post_max_size", Value: "64M", Admin: true}}},
		{Path: "/shop/", Settings: []olsweb.PHPSetting{{Name: "memory_limit", Value: "256M"}}},
		{Path: "/tools/", Settings: []olsweb.PHPSetting{{Name: "memory_limit", Value: "512M", Admin: true}}},
	}
	want := []olsweb.PHPFolder{
		{Path: "/blog/", Settings: []olsweb.PHPSetting{{Name: "display_errors", Value: "off", Flag: true}, {Name: "memory_limit", Value: "512M"}}},
		{Path: "/blog/wp-admin/", Settings: []olsweb.PHPSetting{{Name: "memory_limit", Value: "512M", Admin: true}, {Name: "post_max_size", Value: "64M", Admin: true}}},
		{Path: "/shop/", Settings: []olsweb.PHPSetting{{Name: "memory_limit", Value: "256M"}}},
		{Path: "/tools/", Settings: []olsweb.PHPSetting{{Name: "memory_limit", Value: "512M", Admin: true}}},
	}
	got := sitePHPFolders(recorded, 512)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sitePHPFolders = %+v", got)
	}
	if recorded[0].Settings[1].Value != "2G" || recorded[1].Settings[0].Value != "-1" {
		t.Fatalf("the recorded folders changed: %+v", recorded)
	}
	if err := olsweb.CheckPHPFolders(got, 512); err != nil {
		t.Fatalf("not a set the vhost accepts at the account's memory: %v", err)
	}
	if got := sitePHPFolders(nil, 512); got != nil {
		t.Fatalf("no folders gave %+v", got)
	}
}

// The site list carries the record's PHP folders, each capped at the
// account's memory, and a site without them is the same as before.
func TestWebSitesCarryThePHPFolders(t *testing.T) {
	s, f := webStore(t)
	live := liveFixture(t, s)
	if site := siteOf(t, f.sites, live.Account.ID); site.PHPFolders != nil {
		t.Fatalf("a site without PHP folders got %+v", site.PHPFolders)
	}
	defer busy(s, live.Account.ID)()
	folders := []olsweb.PHPFolder{
		{Path: "/blog/", Settings: []olsweb.PHPSetting{{Name: "memory_limit", Value: "4G"}}},
		{Path: "/blog/wp-admin/", Settings: []olsweb.PHPSetting{{Name: "max_execution_time", Value: "300", Admin: true}, {Name: "memory_limit", Value: "-1", Admin: true}}},
	}
	p := SiteProtection{Users: map[string][]byte{}, PHPFolders: folders}
	if err := s.setSiteFolders(context.Background(), live.Account.ID, p, "test operator", "Move a website here"); err != nil {
		t.Fatal(err)
	}
	want := []olsweb.PHPFolder{
		{Path: "/blog/", Settings: []olsweb.PHPSetting{{Name: "memory_limit", Value: "1024M"}}},
		{Path: "/blog/wp-admin/", Settings: []olsweb.PHPSetting{{Name: "max_execution_time", Value: "300", Admin: true}, {Name: "memory_limit", Value: "1024M", Admin: true}}},
	}
	if site := siteOf(t, f.sites, live.Account.ID); !reflect.DeepEqual(site.PHPFolders, want) {
		t.Fatalf("site %+v", site.PHPFolders)
	}
}
