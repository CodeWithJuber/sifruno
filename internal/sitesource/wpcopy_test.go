package sitesource

import (
	"errors"
	"regexp"
	"strings"
	"testing"
)

var testCopy = WPConfigCopy{
	Name: "testa_wp", User: "testa_wp", Password: "new-password-1", Host: "127.0.0.1",
	Domains: []string{"www.example.com", "example.com"}, URL: "https://test.example.com",
	Home: "/home/shopa", CopyHome: "/home/testa",
}

const shopConfig = `<?php
/** old password: Secr3t-of-shop */
define( 'DB_NAME', 'shopa_wp' );
define( 'DB_USER', 'shopa_wp' );
define( 'DB_PASSWORD', 'Secr3t-of-shop' );
define( 'DB_HOST', 'localhost' );
define( 'DB_CHARSET', 'utf8mb4' );
define('AUTH_KEY',         'old-auth');
define('SECURE_AUTH_KEY',  'old-secure');
define('LOGGED_IN_KEY',    'old-logged');
define('NONCE_KEY',        'old-nonce');
define('AUTH_SALT',        'old-s1');
define('SECURE_AUTH_SALT', 'old-s2');
define('LOGGED_IN_SALT',   'old-s3');
define('WP_CACHE_KEY_SALT', 'old-cache');
$table_prefix = 'shop_';
define( 'WP_HOME', 'https://www.example.com' );
define( 'WP_SITEURL', "http://example.com/" );
define( 'COOKIE_DOMAIN', '.example.com' );
define( 'WP_DEBUG', false );
define( 'WPCACHEHOME', '/home/shopa/public_html/wp-content/plugins/wp-super-cache/' );
$partner = 'https://example.com.au/feed'; $mail = 'shop@example.com';
if ( ! defined( 'ABSPATH' ) ) {
	define( 'ABSPATH', __DIR__ . '/' );
}
require_once ABSPATH . 'wp-settings.php';
`

// The copy has its own database, keys, address and home, and nothing that
// signs in to the website's.
func TestCopyWPConfig(t *testing.T) {
	out, err := CopyWPConfig([]byte(shopConfig), testCopy)
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, want := range []string{
		"define( 'DB_NAME', 'testa_wp' );", "define( 'DB_USER', 'testa_wp' );", "define( 'DB_PASSWORD', 'new-password-1' );", "define( 'DB_HOST', '127.0.0.1' );",
		"define( 'DB_CHARSET', 'utf8mb4' );", "$table_prefix = 'shop_';",
		"define( 'WP_HOME', 'https://test.example.com' );", `define( 'WP_SITEURL', "https://test.example.com/" );`, "define( 'COOKIE_DOMAIN', 'test.example.com' );",
		"'/home/testa/public_html/wp-content/plugins/wp-super-cache/'", "'https://example.com.au/feed'", "'shop@example.com'",
		"define( 'DISABLE_WP_CRON', true );", "DOING_CRON", "require_once ABSPATH . 'wp-settings.php';",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the copy's wp-config.php has no %s\n%s", want, got)
		}
	}
	for _, gone := range []string{"Secr3t-of-shop", "old-", "shopa", "WP_CLI' ) ) {\n\thttp_response_code"} {
		if strings.Contains(got, gone) {
			t.Errorf("the copy's wp-config.php still has %q\n%s", gone, got)
		}
	}
	salts := map[string]bool{}
	for _, name := range wpSalts {
		m := regexp.MustCompile(`'`+name+`',\s+'([A-Za-z0-9_-]{64})'`).FindAllStringSubmatch(got, -1)
		if len(m) != 1 {
			t.Fatalf("%s is set %d times", name, len(m))
		}
		salts[m[0][1]] = true
	}
	if len(salts) != len(wpSalts) {
		t.Fatal("two keys or salts are the same")
	}
}

func TestCopyWPConfigClosed(t *testing.T) {
	c := testCopy
	c.Closed = true
	out, err := CopyWPConfig([]byte(shopConfig), c)
	if err != nil {
		t.Fatal(err)
	}
	if at := strings.Index(string(out), "http_response_code( 503 )"); at < 0 || at > strings.Index(string(out), "DB_NAME") {
		t.Fatalf("the copy is open while it is made:\n%s", out)
	}
	if !strings.Contains(string(WPConfigClosed), "503") {
		t.Fatal("the first file does not answer 503")
	}
}

// Every branch of an if gets the copy's settings; a define that is only text,
// or a comment, stays what it is.
func TestCopyWPConfigBranches(t *testing.T) {
	in := `<?php
declare(strict_types=1);
define('DB_NAME', 'shopa_wp');
define('DB_USER', 'shopa_wp');
define('DB_PASSWORD', 'pässword$1');
if ($_SERVER['HTTP_HOST'] === 'example.com') { define('DB_PASSWORD', 'pässword$1', true); }
// define('DB_HOST', 'old');
$note = "define('AUTH_KEY', 'text');";
define('DISABLE_WP_CRON', false);
define('WP_HOME', 'https://' . $_SERVER['HTTP_HOST']);
$table_prefix = 'wp_';
`
	out, err := CopyWPConfig([]byte(in), testCopy)
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	if !strings.HasPrefix(got, "<?php\ndeclare(strict_types=1);\n") {
		t.Errorf("declare is not first:\n%s", got)
	}
	if strings.Contains(got, "pässword") || strings.Count(got, "new-password-1") != 2 {
		t.Errorf("a branch keeps the website's password:\n%s", got)
	}
	for _, want := range []string{`$note = "define('AUTH_KEY', 'text');";`, "define('DISABLE_WP_CRON', true);", "define('WP_HOME', 'https://' . $_SERVER['HTTP_HOST']);", "define( 'DB_HOST', '127.0.0.1' );", "// define('DB_HOST', 'old');"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in:\n%s", want, got)
		}
	}
}

func TestCopyWPConfigRefused(t *testing.T) {
	for name, in := range map[string]string{
		"no define":          "<?php\n$a = 1;\n",
		"a computed name":    "<?php\ndefine('DB_NAME', getenv('DB'));\ndefine('DB_USER','a');\ndefine('DB_PASSWORD','b');\n",
		"a computed host":    "<?php\ndefine('DB_NAME','a_wp');\ndefine('DB_USER','a_wp');\ndefine('DB_PASSWORD','b');\ndefine('DB_HOST', getenv('H'));\n",
		"a computed salt":    "<?php\ndefine('DB_NAME','a_wp');\ndefine('DB_USER','a_wp');\ndefine('DB_PASSWORD','b');\ndefine('AUTH_KEY', file_get_contents('/x'));\n",
		"a second, computed": "<?php\ndefine('DB_NAME','a_wp');\ndefine('DB_USER','a_wp');\ndefine('DB_PASSWORD','b');\nif (X) { define('DB_PASSWORD', getenv('P')); }\n",
	} {
		if out, err := CopyWPConfig([]byte(in), testCopy); !errors.Is(err, ErrWPConfig) || out != nil {
			t.Errorf("%s: %v\n%s", name, err, out)
		}
	}
}

func TestCopyAddresses(t *testing.T) {
	for in, want := range map[string]string{
		"https://www.example.com/shop": "https://test.example.com/shop",
		"HTTP://Example.com":           "https://test.example.com",
		"//example.com:8443/x":         "//test.example.com:8443/x",
		"https://example.com.":         "https://test.example.com.",
		"https://example.community":    "https://example.community",
		"https://example.com-x.net":    "https://example.com-x.net",
		"https://shop.example.com":     "https://shop.example.com",
		"example.com":                  "example.com",
	} {
		if got := copyAddresses(in, testCopy.Domains, testCopy.URL); got != want {
			t.Errorf("copyAddresses(%q) = %q, want %q", in, got, want)
		}
	}
	if got := string(CopySitePaths([]byte("auto_prepend_file = '/home/shopa/public_html/waf.php' /home/shopa2/x /home/shopa"), "/home/shopa", "/home/testa")); got != "auto_prepend_file = '/home/testa/public_html/waf.php' /home/shopa2/x /home/testa" {
		t.Errorf("CopySitePaths: %s", got)
	}
}

// A letter whose lower case is longer or shorter than itself, before an
// address, changes nothing around that address.
func TestCopyAddressesAfterOtherLetters(t *testing.T) {
	for _, before := range []string{"ȺȺȺȺȺȺ", "\u212a\u212a\u212a", "\u212aȺ\xff"} {
		in := before + "https://example.com/feed " + before + "HTTPS://WWW.Example.com"
		want := before + "https://test.example.com/feed " + before + "https://test.example.com"
		got, _ := CopyHtaccess([]byte(in), testCopy.Domains, "test.example.com")
		if string(got) != want {
			t.Errorf("CopyHtaccess(%q) = %q, want %q", in, got, want)
		}
		config := strings.Replace(shopConfig, "'https://example.com.au/feed'", "'"+in+"'", 1)
		out, err := CopyWPConfig([]byte(config), testCopy)
		if err != nil {
			t.Fatalf("%q: %v", before, err)
		}
		if !strings.Contains(string(out), "'"+want+"'") {
			t.Errorf("CopyWPConfig with %q has no %q:\n%s", before, want, out)
		}
	}
	if got := copyAddresses("ȺȺȺȺȺȺhttps://example.com", testCopy.Domains, testCopy.URL); got != "ȺȺȺȺȺȺhttps://test.example.com" {
		t.Errorf("copyAddresses: %q", got)
	}
}

func TestCopyHtaccess(t *testing.T) {
	domains := []string{"www.example.com", "example.com"}
	for _, tc := range []struct {
		in, want string
		both     bool
	}{
		{"RewriteCond %{HTTPS} off [OR]\nRewriteCond %{HTTP_HOST} !^www\\.example\\.com$ [NC]\nRewriteRule (.*) https://www.example.com/$1 [L]\n", "RewriteCond %{HTTPS} off [OR]\nRewriteCond %{HTTP_HOST} !^test\\.example\\.com$ [NC]\nRewriteRule (.*) https://test.example.com/$1 [L]\n", false},
		{"RewriteCond %{HTTP_HOST} !^(www\\.)?Example\\.com$", "RewriteCond %{HTTP_HOST} !^(www\\.)?test\\.example\\.com$", false},
		{"RewriteCond \"%{HTTP_HOST}\" \"!www.example.com\"", "RewriteCond \"%{HTTP_HOST}\" \"!test\\.example\\.com\"", false},
		{"RewriteCond %{HTTP_REFERER} !^https?://(www\\.)?example\\.com [NC]\nRewriteRule \\.jpg$ - [F]", "RewriteCond %{HTTP_REFERER} !^https?://(www\\.)?test\\.example\\.com [NC]\nRewriteRule \\.jpg$ - [F]", false},
		{"RewriteCond %{HTTP_HOST} ^example\\.com$\nRewriteRule (.*) http://www.example.com/$1", "RewriteCond %{HTTP_HOST} ^example\\.com$\nRewriteRule (.*) http://test.example.com/$1", false},
		{"RewriteCond %{HTTP_HOST} example\\.com$", "RewriteCond %{HTTP_HOST} example\\.com$", true},
		{"Redirect 301 /au https://example.com.au/", "Redirect 301 /au https://example.com.au/", false},
		{"# https://example.com\r\nRewriteRule . /index.php [L]\r\n", "# https://example.com\r\nRewriteRule . /index.php [L]\r\n", false},
		{"", "", false},
	} {
		got, both := CopyHtaccess([]byte(tc.in), domains, "test.example.com")
		if string(got) != tc.want || both != tc.both {
			t.Errorf("CopyHtaccess(%q) = %q, %v; want %q, %v", tc.in, got, both, tc.want, tc.both)
		}
	}
}

func TestWPConfigMultisite(t *testing.T) {
	for in, want := range map[string]bool{
		"<?php define('MULTISITE', true);":                               true,
		"<?php define( 'MULTISITE', 1 );":                                true,
		"<?php define('MULTISITE', false);":                              false,
		"<?php // define('MULTISITE', true);\ndefine('WP_DEBUG', true);": false,
		"<?php define('WP_ALLOW_MULTISITE', true);":                      false,
	} {
		if got := WPConfigMultisite([]byte(in)); got != want {
			t.Errorf("WPConfigMultisite(%q) = %v", in, got)
		}
	}
}

// A website that is being filled keeps its own settings, and no visitor gets
// past the first lines of its wp-config.php.
func TestCloseWPConfig(t *testing.T) {
	closed, err := CloseWPConfig([]byte(shopConfig))
	if err != nil {
		t.Fatal(err)
	}
	before, err1 := ParseWPConfig([]byte(shopConfig))
	now, err2 := ParseWPConfig(closed)
	if err1 != nil || err2 != nil || now != before {
		t.Fatalf("its settings changed: %+v %v, was %+v %v", now, err2, before, err1)
	}
	got := string(closed)
	if at := strings.Index(got, "http_response_code( 503 )"); at < 0 || at > strings.Index(got, "DB_NAME") {
		t.Fatalf("it does not answer 503 first:\n%s", got)
	}
	if strings.Replace(got, "\n"+wpFilling, "", 1) != shopConfig {
		t.Fatalf("it changes more than that:\n%s", got)
	}
	for name, bad := range map[string]string{"no PHP": "hello", "empty": "", "no plain database name": strings.Replace(shopConfig, "'DB_NAME'", "$name", 1)} {
		if _, err := CloseWPConfig([]byte(bad)); err == nil {
			t.Errorf("%s: closed", name)
		}
	}
	if !WPConfigIsFilling(closed) || !WPConfigIsFilling(WPConfigFilling) || WPConfigIsFilling([]byte(shopConfig)) {
		t.Error("a closed website is not told from an open one")
	}
	if !strings.Contains(string(WPConfigFilling), "503") || strings.Contains(string(WPConfigFilling), "DB_") {
		t.Errorf("the one that stands in: %s", WPConfigFilling)
	}
}
