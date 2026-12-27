package logclean

import (
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

var names = Names{User: "bakery7", Domains: []string{"bakery.example.com", "bread.example.org"}}

// The made-up keys are split so that the secret scan does not take them for
// real ones.
//
// Real shapes of PHP, WordPress, MariaDB and web server errors. gone must
// not be in what comes out; kept must, or the line explains nothing.
var shapesCases = []struct {
	name, line string
	gone, kept []string
}{
	{"mysqli stack trace", `#0 /home/bakery7/public_html/wp-includes/class-wpdb.php(1988): mysqli_real_connect(Object(mysqli), 'localhost', 'bakery7_wp', 'Hunter2 Secret!', NULL, NULL, 0)`,
		[]string{"Hunter2", "Secret!", "bakery7"}, []string{"mysqli_real_connect", "class-wpdb.php", "[user]"}},
	{"PDO trace", `#0 /srv/x.php(3): PDO->__construct('mysql:host=db;dbname=shop', 'shop', 'pa55-w0rd')`, []string{"pa55-w0rd"}, []string{"PDO->__construct"}},
	{"define password", `PHP Warning:  define('DB_PASSWORD', 'p@ss word;1') already defined in /home/bakery7/public_html/wp-config.php on line 29`,
		[]string{"p@ss", "word;1"}, []string{"DB_PASSWORD", "wp-config.php on line 29"}},
	{"WordPress salt", `define('AUTH_KEY',         'x}Q#9k|2 ;v@L,+y)Zr=8 ~!{aB');`, []string{"x}Q#9k", "Zr=8", "{aB"}, []string{"AUTH_KEY"}},
	{"salt with the other quote", `define("NONCE_SALT", "it's'a|salt\"still");`, []string{"salt\\", "still", "a|salt"}, []string{"NONCE_SALT"}},
	{"salt cut off", `define('SECURE_AUTH_SALT', 'unterminated salt material`, []string{"unterminated", "material"}, []string{"SECURE_AUTH_SALT"}},
	{"parse error in wp-config", `PHP Parse error:  syntax error, unexpected identifier "Zq9tail" in /home/bakery7/public_html/wp-config.php on line 27`,
		[]string{"Zq9tail"}, []string{"syntax error", "line 27"}},
	{"env dump", `DB_PASSWORD=correct horse battery`, []string{"correct", "horse", "battery"}, []string{"DB_PASSWORD="}},
	{"password before location", `Notice: bad password: s3cr3t phrase in /home/bakery7/public_html/login.php on line 4`, []string{"s3cr3t", "phrase"}, []string{"login.php on line 4"}},
	{"access denied", `[host:bakery.example.com] PHP Warning:  mysqli::__construct(): (HY000/1045): Access denied for user 'bakery7_wp'@'localhost' (using password: YES) in /home/bakery7/public_html/db.php on line 8`,
		[]string{"bakery7", "bakery.example.com"}, []string{"Access denied", "using password: YES", "[domain]", "db.php on line 8"}},
	{"SQL near", `WordPress database error You have an error in your SQL syntax; check the manual that corresponds to your MariaDB server version for the right syntax to use near 'it's private-row-data' at line 1 for query SELECT * FROM wp_users WHERE user_pass = 'topsecretvalue' made by require('wp-blog-header.php')`,
		[]string{"private-row-data", "topsecretvalue"}, []string{"SQL syntax", "wp_users"}},
	{"duplicate entry", `WordPress database error Duplicate entry 'Jane Doe' for key 'name' for query INSERT INTO wp_x (name) VALUES ('Jane Doe')`, []string{"Jane Doe"}, []string{"Duplicate entry", "INSERT INTO"}},
	{"grant", `ERROR 1064: CREATE USER 'a'@'localhost' IDENTIFIED BY 'gr4ntpass'`, []string{"gr4ntpass"}, []string{"CREATE USER"}},
	{"query string", `[client 203.0.113.9:52144] "GET /wp-login.php?redirect_to=x&key=abc123&login=jane HTTP/1.1" 500`, []string{"redirect_to", "abc123", "jane", "203.0.113.9"}, []string{"/wp-login.php?[query]", "[visitor 1]", "500"}},
	{"referer", `request failed, referer: https://bread.example.org/reset?token=zzTOPsecret`, []string{"zzTOPsecret", "bread.example.org"}, []string{"referer", "[domain]"}},
	{"authorization header", `[STDERR] headers: Authorization: Bearer abcDEF123456ghi, Accept: */*`, []string{"abcDEF123456ghi"}, []string{"Authorization:"}},
	{"basic header array", `'HTTP_AUTHORIZATION' => 'Basic amFuZTpzZWNyZXQ=',`, []string{"amFuZTpzZWNyZXQ"}, []string{"HTTP_AUTHORIZATION"}},
	{"cookie", `Cookie: wordpress_logged_in_9f=jane%7C1800%7Cqwerty; PHPSESSID=8a7sd6f8a7sdf`, []string{"qwerty", "8a7sd6f8a7sdf", "jane"}, []string{"Cookie:"}},
	{"session file", `session_start(): open(/var/lib/php/session/sess_4f9a8c7b6d5e4f3a2b1c0d9e8f7a6b5c, O_RDWR) failed: Permission denied (13)`, []string{"4f9a8c7b6d5e"}, []string{"Permission denied"}},
	{"connection string", `RedisException: cannot connect to redis://default:r3d1sPass@10.0.0.5:6379`, []string{"r3d1sPass", "10.0.0.5"}, []string{"redis://", ":6379"}},
	{"Go style DSN", `dial: root:toor99@tcp(127.0.0.1:3306)/shop`, []string{"toor99"}, []string{"tcp(", "/shop"}},
	{"mysqldump command", `sh: mysqldump -u bakery7 -pS3cretDump shop: command not found`, []string{"S3cretDump"}, []string{"command not found"}},
	{"curl user", `cron: curl ` + `-u jane:letmein https://api.example.net/x failed`, []string{"letmein"}, []string{"curl"}},
	{"API key message", `Uncaught Stripe\Exception\AuthenticationException: Invalid API Key provided: ` + `sk_` + `live_51Habcdefghijklmn`, []string{"sk_live", "51Habc"}, []string{"AuthenticationException"}},
	{"JWT", `bad jwt eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.sIgNaTuRe in request`, []string{"eyJ", "sIgNaTuRe"}, []string{"bad jwt"}},
	{"password hash", `hash $P$Bxyz1234567890abcdefghij. and $2y$10$abcdefghijklmnopqrstuv`, []string{"Bxyz123456", "abcdefghijklmnop"}, []string{"hash"}},
	{"private key on one line", `key was -----BEGIN RSA ` + `PRIVATE KEY-----MIIEpAIBAAKCAQEA`, []string{"MIIE"}, []string{"key was"}},
	{"emails", `wp_mail failed for jane.doe+shop@mail.example.co.uk and <böb@bücher.example> and x%40y.com`, []string{"jane.doe", "böb", "x%40y"}, []string{"wp_mail failed", "[email]"}},
	{"IPv6", `[client [2001:db8:85a3::8a2e:370:7334]:443] and ::ffff:198.51.100.7 and fe80::1%eth0`, []string{"2001:db8", "198.51.100.7", "fe80::1"}, []string{"[visitor 1]", "[visitor 2]", "[visitor 3]"}},
	{"not addresses", `2026-12-27 12:30:45.123 [ERROR] Cache::add() and Db::abc() failed on PHP 8.3.14`, nil, []string{"12:30:45", "Cache::add()", "Db::abc()", "8.3.14"}},
	{"memory limit", `PHP Fatal error:  Allowed memory size of 268435456 bytes exhausted (tried to allocate 20480 bytes) in /home/bakery7/public_html/wp-content/plugins/woocommerce/includes/wc-core-functions.php on line 344`,
		[]string{"bakery7"}, []string{"Allowed memory size of 268435456 bytes exhausted", "plugins/woocommerce/includes/wc-core-functions.php on line 344"}},
	{"undefined key", `PHP Warning:  Undefined array key "action" in /home/bakery7/public_html/a.php on line 3`, nil, []string{`Undefined array key "action"`}},
	{"class names", `Return type of Requests_Cookie_Jar::offsetExists($key) in /x/Session_Tokens.php:3, require('wp-load.php')`, nil, []string{"Requests_Cookie_Jar::offsetExists($key)", "require('wp-load.php')"}},
	{"apostrophe", `Warning: Can't connect to local server (2)`, nil, []string{"Can't connect to local server (2)"}},
	{"subdomain and upper case", `no vhost for Shop.BAKERY.example.com (user BAKERY7)`, []string{"BAKERY.example.com", "BAKERY7"}, []string{"Shop.[domain]", "[user]"}},
	{"webhook secret", `bad signature for whsec_abcdefghijklmnopqrstuvwx`, []string{"abcdefghijkl"}, []string{"bad signature"}},
	{"SMTP sign-in", `CLIENT -> SERVER: AUTH PLAIN AGJvYgBodW50ZXIy`, []string{"AGJvYgBodW50ZXIy"}, []string{"AUTH PLAIN"}},
	{"JSON inside JSON", `payload "{\"password\":\"hunter2\",\"user\":\"jane\"}"`, []string{"hunter2"}, []string{"payload"}},
	{"password in a sentence", `login failed for jane with password hunter2`, []string{"hunter2"}, []string{"login failed for jane"}},
	{"password as an ordinary word", `The password field is empty and the token is missing 2 parts`, nil, []string{"The password field is empty"}},
	{"names that end in pass", `$dbpass = 'opensesame'; Array ( [user_pass] => opensesame )`, []string{"opensesame"}, []string{"$dbpass", "[user_pass]"}},
	{"phone number", `order by +92 300 1234567 failed`, []string{"1234567", "300"}, []string{"order by", "failed"}},
	{"AWS secret with slashes", `signing with wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY failed`, []string{"wJalr", "K7MDENG", "EXAMPLEKEY"}, []string{"signing with", "failed"}},
	{"long path with capitals", `Class not found in /home/other9/app/vendor/Monolog/Handler/Formatter/StreamHandler.php on line 12`, nil, []string{"/home/other9/app/vendor/Monolog/Handler/Formatter/StreamHandler.php on line 12"}},
	{"apostrophe in a password", `#0 /home/bakery7/public_html/db.php(3): mysqli_connect('localhost', 'shop', 'it's secret99', 'shop')`, []string{"secret99", "it's"}, []string{"db.php(3)", "mysqli_connect("}},
	{"quote in a password", `#0 /srv/x.php(3): PDO->__construct('mysql:host=db;d...', 'shop', 'ab'Hunter2!x', Array)`, []string{"Hunter2", "!x"}, []string{"PDO->__construct(", "Array)"}},
	{"bracket and comma in a password", `#0 /srv/x.php(3): f('a')Hunter2', 'b',zebra9', NULL) and #1 /srv/y.php(4): g('ok')`, []string{"Hunter2", "zebra9"}, []string{"NULL) and #1 /srv/y.php(4): g("}},
	{"backslash at a password's end", `#0 /srv/x.php(3): f('host\', 'usr', 'opensesame')`, []string{"usr", "opensesame"}, []string{"x.php(3): f("}},
	{"argument that never ends", `#0 /srv/x.php(3): f('opensesame' . $x) in /srv/x.php on line 3`, []string{"opensesame"}, []string{"in /srv/x.php on line 3"}},
	{"quoted secret with an apostrophe", `password: 'it's secret99' in /srv/x.php on line 3`, []string{"secret99"}, []string{"line 3"}},
	{"password without quotes in wp-config", `PHP Fatal error:  Uncaught Error: Undefined constant "opensesame" in /home/bakery7/public_html/wp-config.php:27`, []string{"opensesame"}, []string{"Undefined constant", "wp-config.php:27"}},
	{"the same in older PHP", `PHP Warning:  Use of undefined constant opensesame - assumed 'opensesame' in /home/bakery7/public_html/wp-config.php on line 27`, []string{"opensesame"}, []string{"undefined constant", "wp-config.php on line 27"}},
	{"password taken for a function", `PHP Fatal error:  Uncaught Error: Call to undefined function opensesame() in /home/bakery7/public_html/wp-config.php:27`, []string{"opensesame"}, []string{"Call to undefined function", "wp-config.php:27"}},
	{"dollar in a password", `PHP Warning:  Undefined variable $esame in /home/bakery7/public_html/configuration.php on line 9`, []string{"esame"}, []string{"Undefined variable", "configuration.php on line 9"}},
	{"undefined function elsewhere", `PHP Fatal error:  Uncaught Error: Call to undefined function wc_get_product() in /home/bakery7/public_html/wp-content/themes/shop/functions.php:41`, nil, []string{"Call to undefined function wc_get_product()", "functions.php:41"}},
	{"slash in a URL's password", `parse_url(mysql://root:pa/ss9@db/x): Unable to parse URL`, []string{"pa/ss9", "ss9"}, []string{"mysql://", "@db/x"}},
	{"addresses with an @ of their own", `404 for https://cdn.example.net/npm/pkg@1.2.3/a.js`, nil, []string{"https://cdn.example.net/npm/pkg@1.2.3/a.js"}},
	{"password in other languages", `Passwort: geheim, mot de passe: ouvretoi`, []string{"geheim", "ouvretoi"}, []string{"Passwort:"}},
	{"password set to", `Password for admin set to opensesame`, []string{"opensesame"}, []string{"Password for admin set to"}},
	{"short name for a password", `connect host=db pw=opensesame`, []string{"opensesame"}, []string{"host=db"}},
	{"card number", `card 4111 1111 1111 1111 and 5500005555555559 declined, 1766800000 stays`, []string{"1111", "555555"}, []string{"declined, 1766800000 stays"}},
	{"mail service key", `rejected S` + `G.abcdefghijklmnop.qrstuvwxyzABCDEFGHIJ`, []string{"abcdefghij", "qrstuv"}, []string{"rejected"}},
	{"escape codes", "a\x1b[31mred\x00\u202e txt", []string{"\x1b", "\x00", "\u202e"}, []string{"red"}},
}

func TestErrorShapes(t *testing.T) {
	for _, c := range shapesCases {
		t.Run(c.name, func(t *testing.T) {
			got := strings.Join(Lines([]string{c.line}, names), "\n")
			for _, s := range c.gone {
				if strings.Contains(strings.ToLower(got), strings.ToLower(s)) {
					t.Errorf("%q stayed: %s", s, got)
				}
			}
			for _, s := range c.kept {
				if !strings.Contains(got, s) {
					t.Errorf("%q was lost: %s", s, got)
				}
			}
		})
	}
}

func TestOneNameForOneAddress(t *testing.T) {
	got := Lines([]string{"a 203.0.113.9 b 198.51.100.1", "c 198.51.100.1:80 d 203.0.113.9."}, Names{})
	want := []string{"a [visitor 1] b [visitor 2]", "c [visitor 2]:80 d [visitor 1]."}
	if !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
}

func TestKeyOverSeveralLines(t *testing.T) {
	got := strings.Join(Lines([]string{"-----BEGIN " + "PRIVATE KEY-----", "shortbody", strings.Repeat("x", maxLineBytes+1), "tail", "-----END PRIVATE KEY----- after", "next"}, Names{}), "\n")
	if strings.Contains(got, "shortbody") || strings.Contains(got, "tail") || !strings.Contains(got, "after") || !strings.HasSuffix(got, "next") {
		t.Fatalf("%q", got)
	}
}

// A user name that is one of the words put in place of another is not put
// into them.
func TestMarksAreNotRewritten(t *testing.T) {
	got := Lines([]string{"user domain visitor 10.1.1.1 removed password=x"}, Names{User: "visitor", Domains: []string{"domain"}})
	if want := "user [domain] [user] [visitor 1] removed password=[removed]"; len(got) != 1 || got[0] != want {
		t.Fatalf("%q", got)
	}
}

func TestExcerptKeepsTheNewestWholeLines(t *testing.T) {
	var lines []string
	for range 150 {
		lines = append(lines, "old line")
	}
	lines = append(lines, "newest")
	got := Excerpt(lines, Names{})
	if len(got) != MaxLines || got[len(got)-1] != "newest" {
		t.Fatalf("%d %q", len(got), got[len(got)-1])
	}
	long := strings.Repeat("word ", 600)
	got = Excerpt([]string{long + "a", long + "b", long + "c", long + "d", long + "e", strings.Repeat("y ", MaxBytes), "last"}, Names{})
	total := 0
	for _, l := range got {
		total += len(l) + 1
	}
	if total > MaxBytes || len(got) < 2 || got[len(got)-1] != "last" || !strings.HasSuffix(got[0], "word "+got[0][len(got[0])-1:]) {
		t.Fatalf("%d bytes, %d lines", total, len(got))
	}
	if got := Excerpt([]string{"", "   "}, Names{}); len(got) != 0 {
		t.Fatalf("%q", got)
	}
}

func FuzzLines(f *testing.F) {
	for _, c := range shapesCases {
		f.Add(c.line, "tail")
	}
	f.Add("define('X_KEY', '", "\\")
	f.Add("f(\"", "-----BEGIN "+"PRIVATE KEY")
	f.Fuzz(func(t *testing.T, before, after string) {
		line := before + " zz@planted.example 203.0.113.77 qzbakery planted.example " + after
		got := Excerpt([]string{line, before, after}, Names{User: "qzbakery", Domains: []string{"planted.example"}})
		for _, out := range got {
			if !utf8.ValidString(out) || strings.ContainsFunc(out, func(r rune) bool {
				return unicode.IsControl(r) || unicode.Is(unicode.Co, r) || unicode.Is(unicode.Cf, r)
			}) {
				t.Fatalf("not plain text: %q", out)
			}
			// What the fuzzer put around may spell these again, so only the
			// planted line's own are looked for when it did not.
			for _, planted := range []string{"zz@planted.example", "203.0.113.77", "qzbakery", "planted.example"} {
				if strings.Contains(strings.ToLower(out), planted) && !strings.Contains(strings.ToLower(before+after), planted) {
					t.Fatalf("%q stayed in %q", planted, out)
				}
			}
		}
	})
}
