// Webmail's PHP: the limits on wrong passwords, forgetting a mailbox that is
// gone, the databases and Roundcube's configuration. It runs for real, with
// its folders in a temporary one and small databases that have Roundcube's
// tables; Roundcube itself is not here. Where php or its SQLite is missing,
// the cases say so and are skipped.
import assert from "node:assert/strict";
import { spawn, spawnSync } from "node:child_process";
import { chmodSync, cpSync, existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, utimesSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import nodeTest from "node:test";
import { fileURLToPath } from "node:url";

const own = fileURLToPath(new URL("./install/webmail", import.meta.url));
const modules = spawnSync("php", ["-m"], { encoding: "utf8" }).stdout ?? "";
const skip = /^pdo_sqlite$/m.test(modules) && /^openssl$/m.test(modules) ? false : "php with pdo_sqlite and openssl is not on this computer";
const test = (name, run) => nodeTest(name, { skip }, run);

const dirs = [];
process.on("exit", () => dirs.forEach((dir) => rmSync(dir, { recursive: true, force: true })));

// Webmail's folder and its state below DIR, laid out as on a server.
function place() {
  const dir = mkdtempSync(join(tmpdir(), "sifruno-webmail-php-"));
  dirs.push(dir);
  for (const folder of ["webmail/sifruno", "webmail/plugins", "webmail/config", "webmail/bin", "webmail/SQL/sqlite", "state/db", "state/tmp", "state/logs", "state/backups", "etc"]) mkdirSync(join(dir, folder), { recursive: true });
  cpSync(join(own, "sifruno_signin"), join(dir, "webmail/plugins/sifruno_signin"), { recursive: true });
  for (const [name, target] of [["forget.php", "sifruno"], ["database.php", "sifruno"], ["config.inc.php", "config"]]) {
    const text = readFileSync(join(own, name), "utf8");
    const moved = text.replaceAll("'/var/lib/sifruno-webmail'", `'${dir}/state'`).replaceAll("/etc/sifruno/webmail'", `${dir}/etc'`).replaceAll("'/etc/sifruno/webmail/", `'${dir}/etc/`);
    assert.notEqual(moved, text, name);
    writeFileSync(join(dir, "webmail", target, name), moved);
  }
  return dir;
}
const php = (args, input = "") => {
  const { status, stdout, stderr } = spawnSync("php", args, { encoding: "utf8", input });
  return { status, stdout, stderr };
};
const code = (text, ...args) => {
  const out = php(["-r", text, "--", ...args]);
  assert.equal(out.status, 0, out.stderr + out.stdout);
  return out.stdout;
};
const roundcube = (dir, sql) => JSON.parse(code(
  '$d = new PDO("sqlite:" . $argv[1], null, null, [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION, PDO::ATTR_DEFAULT_FETCH_MODE => PDO::FETCH_NUM]);'
  + '$r = null; foreach (json_decode($argv[2]) as $q) $r = $d->query($q)->fetchAll(); echo json_encode($r);', join(dir, "state/db/roundcube.db"), JSON.stringify([].concat(sql))));

// ---- the limits

// Each step is [visitor, mailbox, second] and prints t (tried) or the limit.
const tries = (file, steps) => JSON.parse(code(`require $argv[1] . "/sifruno_signin/attempts.php"; $a = new sifruno_signin_attempts($argv[2]); $out = [];
  foreach (json_decode($argv[3], true) as [$v, $m, $at]) { $r = $a->take($v, $m, $at); $out[] = isset($r["id"]) ? "t" : "{$r["limit"]} {$r["wait"]}"; } echo json_encode($out);`, own, file, JSON.stringify(steps)));
const now = 1_800_000_000;
const many = (n, step) => Array.from({ length: n }, (_, i) => step(i));

test("one visitor has 10 wrong passwords in 15 minutes and 100 in a day; others go on", () => {
  const file = join(place(), "state/db/signin.db");
  assert.deepEqual(tries(file, many(12, (i) => ["192.0.2.1", `a${i}@example.com`, now + i])), [...many(10, () => "t"), "visitor 890", "visitor 889"]);
  assert.deepEqual(tries(file, [["192.0.2.2", "a@example.com", now + 12], ["192.0.2.1", "b@example.com", now + 899], ["192.0.2.1", "b@example.com", now + 900]]), ["t", "visitor 1", "t"]);
  const day = join(place(), "state/db/signin.db");
  const steps = many(100, (i) => ["192.0.2.1", `a${i}@example.com`, now + Math.floor(i / 10) * 1000 + (i % 10)]);
  assert.ok(tries(day, steps).every((answer) => answer === "t"));
  assert.deepEqual(tries(day, [["192.0.2.1", "x@example.com", now + 20000], ["192.0.2.1", "x@example.com", now + 86400]]), ["visitor 66400", "t"]);
});

test("one mailbox has 50 in an hour from all visitors together; a refused try is not counted", () => {
  const file = join(place(), "state/db/signin.db");
  const answers = tries(file, many(60, (i) => [`192.0.2.${i + 1}`, "a@example.com", now]));
  assert.deepEqual(answers, [...many(50, () => "t"), ...many(10, () => "mailbox 3600")]);
  assert.deepEqual(tries(file, [["192.0.2.200", "b@example.com", now], ["192.0.2.200", "a@example.com", now + 3600]]), ["t", "t"]);
});

test("a right password is taken back, an IPv6 visitor counts by its /64, and old rows go", () => {
  const file = join(place(), "state/db/signin.db");
  const out = JSON.parse(code(`require $argv[1] . "/sifruno_signin/attempts.php"; $a = new sifruno_signin_attempts($argv[2]); $n = 0;
    for ($i = 0; $i < 40; $i++) { $r = $a->take("192.0.2.1", "a@example.com", ${now}); if (isset($r["id"])) { $n++; $a->takeBack($r["id"]); } }
    $v = array_map([sifruno_signin_attempts::class, "visitor"], ["2001:db8:1:2:3::4", "2001:db8:1:2:ffff::1", "2001:db8:1:3::1", "::ffff:192.0.2.9", "192.0.2.9", "x; DROP", ""]);
    $a->take("192.0.2.3", "a@example.com", ${now}); $a->clean(${now} + 86400);
    echo json_encode([$n, $v, (new PDO("sqlite:" . $argv[2]))->query("SELECT count(*) FROM attempts")->fetchColumn()]);`, own, file));
  assert.deepEqual(out, [40, ["2001:db8:1:2::/64", "2001:db8:1:2::/64", "2001:db8:1:3::/64", "192.0.2.9", "192.0.2.9", "unknown", "unknown"], 0]);
});

test("tries at the same moment cannot pass the limit together, also when they make the database", async () => {
  const file = join(place(), "state/db/signin.db");
  const text = 'require $argv[1] . "/sifruno_signin/attempts.php"; while (microtime(true) < (float) $argv[3]) usleep(200); $a = new sifruno_signin_attempts($argv[2]); for ($i = 0; $i < 3; $i++) { $r = $a->take("192.0.2.1", "a@example.com"); echo isset($r["id"]) ? "t" : "n"; }';
  const start = String(Date.now() / 1000 + 1);
  const outs = await Promise.all(many(12, () => new Promise((done) => {
    let out = "";
    const child = spawn("php", ["-r", text, "--", own, file, start]);
    child.stdout.on("data", (part) => { out += part; });
    child.stderr.on("data", (part) => { out += part; });
    child.on("close", (status) => done([status, out]));
  })));
  assert.ok(outs.every(([status, out]) => status === 0 && /^[tn]{3}$/.test(out)), JSON.stringify(outs));
  assert.equal(outs.map(([, out]) => out).join("").replaceAll("n", "").length, 10);
});

test("a counting database that cannot be used is an error, never a free try", () => {
  const dir = place();
  writeFileSync(join(dir, "state/db/signin.db"), "not a database, and long enough to be read as a damaged one".repeat(20));
  const out = php(["-r", 'require $argv[1] . "/sifruno_signin/attempts.php"; try { (new sifruno_signin_attempts($argv[2]))->take("192.0.2.1", "a@example.com"); echo "tried"; } catch (Throwable $e) { echo "refused"; }', "--", own, join(dir, "state/db/signin.db")]);
  assert.equal(out.stdout, "refused");
});

// ---- the sign-in

// What the plugin uses of Roundcube, written out: its hooks, words, settings,
// the user of the session and the mail server's last error.
const standIn = `
class rcube_plugin {
  public array $words = [];
  public function init() {}
  public function add_hook($name, $call) { $GLOBALS["hooks"][$name][] = $call; }
  public function add_texts($dir) { require $GLOBALS["own"] . "/sifruno_signin/localization/en_US.inc"; $this->words = $labels; }
  public function gettext($what) { $what = is_array($what) ? $what : ["name" => $what]; $text = $this->words[$what["name"]]; foreach ($what["vars"] ?? [] as $k => $v) $text = str_replace("\\$" . $k, (string) $v, $text); return $text; }
}
class rcube_utils { public static function idn_to_ascii($name) { return $name; } }
class rcube { public static function raise_error($what, $log, $end) { $GLOBALS["errors"][] = $what["message"]; } }
class rcmail {
  public static ?rcmail $one = null;
  public object $config, $user;
  public string $said = "";
  public static function get_instance() { return self::$one ??= new self(); }
  public function __construct() {
    $this->config = new class { public array $set = []; public function get($name) { return $this->set[$name] ?? null; } };
    $this->user = new class { public ?array $data = null; };
  }
  public function get_storage() { return new class($this->said) { public function __construct(private string $said) {} public function get_error_str() { return $this->said; } }; }
  public function load_language($a, $b, $c) {}
  public function gettext($name) { return $name; }
  public function kill_session() { $_SESSION = ["temp" => true]; }
}
function hook($name, $args) { foreach ($GLOBALS["hooks"][$name] as $call) $args = $call($args); return $args; }
// The steps of index.php for one sign-in; $server is what the web server says of the visitor.
function sign_in($user, $password, $server, $said = "") {
  global $right;
  $_SERVER = $server;
  $plugin = new sifruno_signin(); $GLOBALS["hooks"] = []; $plugin->init();
  $r = rcmail::get_instance(); $r->said = "";
  $auth = hook("authenticate", ["user" => $user, "pass" => $password, "valid" => true, "error" => null]);
  if (!empty($auth["abort"])) $done = $auth["error"];
  elseif ($password === $right) { $done = "in"; }
  else { $done = "tried"; $r->said = $said; }
  $line = hook("write_log", ["name" => "userlogins", "line" => $done === "in" ? "Successful login" : "Failed login"]);
  hook($done === "in" ? "login_after" : "login_failed", []);
  return [$done, empty($line["abort"]) ? $line["line"] : ""];
}
$own = $argv[1]; $right = "right"; $errors = []; $_SESSION = [];
rcmail::get_instance()->config->set = ["log_dir" => $argv[2], "sifruno_signin_db" => $argv[2] . "/signin.db", "sifruno_mail_server_known" => true];
require $own . "/sifruno_signin/sifruno_signin.php";
`;
const plugin = (steps, dir = join(place(), "state/db")) => JSON.parse(code(`${standIn} ${steps}`, own, dir));

test("the sign-in stops at the limit before the mail server is asked, and a right password is not counted", () => {
  const out = plugin(`$from = ["REMOTE_ADDR" => "192.0.2.1"]; $all = [];
    for ($i = 0; $i < 30; $i++) $all[] = sign_in("Info@Example.com", "right", $from)[0];
    for ($i = 0; $i < 11; $i++) $all[] = sign_in("a$i@example.com", "wrong", $from)[0];
    $all[] = sign_in("info@example.com", "right", $from)[0]; $all[] = sign_in("info@example.com", "right", ["REMOTE_ADDR" => "192.0.2.2"])[0]; echo json_encode($all);`);
  const limit = "Too many wrong passwords came from your internet connection, so nobody there can sign in for a while. That keeps strangers from guessing passwords. Try again in 15 minutes.";
  assert.deepEqual(out, [...many(30, () => "in"), ...many(10, () => "tried"), limit, limit, "in"]);
});

test("a visitor counts by the address that connected, not by the one a header names", () => {
  // What OpenLiteSpeed says when a website on this server connects to webmail
  // with a header of its own.
  const out = plugin(`$all = []; for ($i = 1; $i < 13; $i++) $all[] = sign_in("a$i@example.com", "wrong", ["REMOTE_ADDR" => "198.51.100.$i", "PROXY_REMOTE_ADDR" => "127.0.0.1"]);
    $all[] = sign_in("info@example.com", "right", ["REMOTE_ADDR" => "198.51.100.1"]); echo json_encode($all);`);
  assert.deepEqual(out.slice(0, 10), many(10, (i) => ["tried", `Wrong password: a${i + 1}@example.com from 127.0.0.1`]));
  assert.ok(out.slice(10, 12).every(([said, line]) => /^Too many wrong/.test(said) && line === ""));
  assert.deepEqual(out[12], ["in", "Signed in: info@example.com from 198.51.100.1"], "nobody else is shut out");
});

test("a mail server that is not reached costs no try; without its certificate, or when tries cannot be counted, nobody gets in", () => {
  const dir = join(place(), "state/db");
  assert.deepEqual(plugin(`$all = []; for ($i = 0; $i < 12; $i++) $all[] = sign_in("info@example.com", "x", ["REMOTE_ADDR" => "192.0.2.1"], "Could not connect to ssl://127.0.0.1:993")[0]; echo json_encode(array_count_values($all));`, dir), { tried: 12 });
  const unknown = plugin(`rcmail::get_instance()->config->set["sifruno_mail_server_known"] = false; $r = sign_in("info@example.com", "right", ["REMOTE_ADDR" => "192.0.2.1"]); echo json_encode([$r[0], hook("storage_connect", ["host" => "ssl://127.0.0.1"])["host"]]);`, dir);
  assert.match(unknown[0], /^Webmail cannot reach the mail server now/);
  assert.equal(unknown[1], "", "Roundcube connects to no host");
  assert.equal(plugin(`sign_in("info@example.com", "right", ["REMOTE_ADDR" => "192.0.2.1"]); echo json_encode(hook("storage_connect", ["host" => "ssl://127.0.0.1"])["host"]);`, dir), "ssl://127.0.0.1");
  writeFileSync(join(dir, "signin.db"), "not a database, and long enough to be read as a damaged one".repeat(20));
  const [said, errors] = plugin(`$r = sign_in("info@example.com", "right", ["REMOTE_ADDR" => "192.0.2.1"]); echo json_encode([$r[0], $errors]);`, dir);
  assert.match(said, /^Webmail cannot count sign-ins now, and without that it lets nobody in/);
  assert.match(errors[0], /^sifruno_signin cannot count sign-ins, so nobody can sign in: /);
});

test("what is no mailbox's address is refused and not counted", () => {
  const out = plugin(`$all = []; foreach (["info", "info@example", "a@b@example.com", "-", "info@example.com\n", "x y@example.com"] as $user) for ($i = 0; $i < 3; $i++) $all[] = sign_in($user, "wrong", ["REMOTE_ADDR" => "192.0.2.1"])[0];
    $all[] = sign_in("info@example.com", "right", ["REMOTE_ADDR" => "192.0.2.1"])[0]; echo json_encode($all);`);
  assert.equal(out.pop(), "in");
  assert.ok(out.every((said) => /^That is not a whole email address/.test(said)), out.join("\n"));
});

test("a session whose user is gone, or is someone else now, ends", () => {
  const left = (session, user) => plugin(`(new sifruno_signin())->init(); $_SESSION = json_decode('${JSON.stringify(session)}', true); rcmail::get_instance()->user->data = json_decode('${JSON.stringify(user)}', true); hook("startup", []); echo json_encode($_SESSION);`);
  const own = { user_id: 7, username: "info@example.com" };
  assert.deepEqual(left(own, { user_id: 7, username: "info@example.com" }), own);
  assert.deepEqual(left(own, { user_id: 7, username: "next@example.com" }), { temp: true });
  assert.deepEqual(left(own, null), { temp: true });
  assert.deepEqual(left({ temp: true, language: "ar" }, null), { temp: true, language: "ar" }, "the sign-in page's own session goes on");
});

// ---- the databases

// Roundcube's tables, as far as these programs touch them. updatedb.sh stands
// in for Roundcube's own: it adds a column, and stops half way when told to.
const tables = `
CREATE TABLE system (name varchar(64) NOT NULL PRIMARY KEY, value text NOT NULL);
INSERT INTO system VALUES ('roundcube-version', '2025092300');
CREATE TABLE users (user_id integer NOT NULL PRIMARY KEY, username varchar(128) NOT NULL, mail_host varchar(128) NOT NULL default '');
CREATE TABLE contacts (contact_id integer NOT NULL PRIMARY KEY, user_id integer NOT NULL REFERENCES users ON DELETE CASCADE ON UPDATE CASCADE, email text NOT NULL);
CREATE TABLE session (sess_id varchar(128) NOT NULL PRIMARY KEY, vars text NOT NULL);
CREATE TABLE uploads (upload_id varchar(64) NOT NULL PRIMARY KEY, session_id varchar(128) NOT NULL, metadata text NOT NULL);
${["cache", "cache_shared", "cache_index", "cache_thread", "cache_messages"].map((name) => `CREATE TABLE ${name} (user_id integer);`).join("\n")}
`;
function withDatabase() {
  const dir = place();
  writeFileSync(join(dir, "webmail/SQL/sqlite.initial.sql"), tables);
  for (const name of ["2022100100", "2025092300"]) writeFileSync(join(dir, `webmail/SQL/sqlite/${name}.sql`), "\n");
  writeFileSync(join(dir, "webmail/bin/updatedb.sh"), `<?php
$d = new PDO(str_replace('sqlite:///', 'sqlite:/', getenv('ROUNDCUBE_DB_DSNW')), null, null, [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION]);
$d->exec('ALTER TABLE users ADD COLUMN extra text');
if (file_exists('${dir}/fail')) { fwrite(STDERR, "no room\\n"); exit(1); }
$d->exec("UPDATE system SET value = '2025092300' WHERE name = 'roundcube-version'");
`);
  const run = (command) => php([join(dir, "webmail/sifruno/database.php"), command]);
  return { dir, run };
}

test("the databases are made once; an upgrade works on a copy, keeps the old one, and a failed one changes nothing", () => {
  const { dir, run } = withDatabase();
  const db = join(dir, "state/db/roundcube.db");
  assert.deepEqual(run("make"), { status: 0, stdout: "database made\nsign-in counts made\n", stderr: "" });
  assert.deepEqual([run("make").stdout, run("upgrade").stdout, run("schema").stdout], ["", "", "2025092300\n"]);
  roundcube(dir, ["PRAGMA journal_mode = WAL", "UPDATE system SET value = '2022100100'", "INSERT INTO users (username) VALUES ('a@example.com')"]);

  writeFileSync(join(dir, "fail"), "");
  const before = readFileSync(db);
  const failed = run("upgrade");
  assert.equal(failed.status, 1);
  assert.match(failed.stderr, /no room[^]*could not change the database from schema 2022100100 to 2025092300; the database is as it was/);
  assert.ok(before.equals(readFileSync(db)));
  assert.deepEqual(readdirSync(join(dir, "state/db")).sort(), ["roundcube.db", "signin.db"]);

  rmSync(join(dir, "fail"));
  const worked = run("upgrade");
  assert.equal(worked.status, 0, worked.stderr);
  assert.match(worked.stdout, /^database changed from schema 2022100100 to 2025092300; the old one is \S+\/backups\/before-schema-2025092300-\d{8}-\d{6}\.db\n$/);
  assert.deepEqual(roundcube(dir, "SELECT username, extra FROM users"), [["a@example.com", null]]);
  const [kept, ...more] = readdirSync(join(dir, "state/backups"));
  assert.deepEqual(more, []);
  const old = JSON.parse(code('$d = new PDO("sqlite:" . $argv[1]); echo json_encode($d->query("SELECT value, (SELECT username FROM users) FROM system")->fetchAll(PDO::FETCH_NUM));', join(dir, "state/backups", kept)));
  assert.deepEqual(old, [["2022100100", "a@example.com"]], "the old one, whole");

  // Older files over a newer database.
  roundcube(dir, "UPDATE system SET value = '2027010100'");
  assert.equal(run("make").status, 0);
  assert.match(run("upgrade").stderr, /schema is 2027010100 and this Roundcube's is 2025092300/);
});

test("a page that still has the database open stops an upgrade, and at no moment is there no database", async (t) => {
  const { dir, run } = withDatabase();
  const db = join(dir, "state/db/roundcube.db");
  run("make");
  roundcube(dir, ["PRAGMA journal_mode = WAL", "UPDATE system SET value = '2022100100'", "INSERT INTO users (username) VALUES ('a@example.com')"]);
  const program = join(dir, "webmail/sifruno/database.php");
  writeFileSync(program, readFileSync(program, "utf8").replace("PDO::ATTR_TIMEOUT => 20", "PDO::ATTR_TIMEOUT => 1"));
  const page = spawn("php", ["-r", '$d = new PDO("sqlite:" . $argv[1]); $d->query("SELECT count(*) FROM users")->fetchAll(); $d->exec("BEGIN"); $d->query("SELECT count(*) FROM users")->fetchAll(); echo "open"; sleep(60);', "--", db]);
  t.after(() => page.kill());
  await new Promise((done) => page.stdout.once("data", done));
  const busy = run("upgrade");
  assert.equal(busy.status, 1);
  assert.match(busy.stderr, /could not take the place of the old one, which is as it was; is a page of webmail still open/);
  assert.deepEqual([run("schema").stdout, readdirSync(join(dir, "state/backups"))], ["2022100100\n", []]);
  page.kill();
  await new Promise((done) => page.once("close", done));

  // Stopped between the two steps: the next run finds the old one in place.
  writeFileSync(program, readFileSync(program, "utf8").replace("!rename($copy, ROUNDCUBE)", "exit(9)"));
  assert.equal(run("upgrade").status, 9);
  writeFileSync(program, readFileSync(program, "utf8").replace("exit(9)", "!rename($copy, ROUNDCUBE)"));
  assert.equal(run("make").stdout, "");
  await new Promise((done) => setTimeout(done, 1100)); // the old one's name has the second in it
  assert.match(run("upgrade").stdout, /^database changed from schema 2022100100/);
  assert.deepEqual(roundcube(dir, "SELECT username FROM users"), [["a@example.com"]]);
});

test("the daily copy has the address books and no session; seven stay, and logs for 30 days", () => {
  const { dir, run } = withDatabase();
  run("make");
  roundcube(dir, ["INSERT INTO users VALUES (1, 'a@example.com', '')", "INSERT INTO contacts VALUES (1, 1, 'friend@example.org')", "INSERT INTO session VALUES ('s', 'secret')", "INSERT INTO cache VALUES (1)"]);
  const backups = join(dir, "state/backups");
  for (let day = 10; day < 20; day++) writeFileSync(join(backups, `roundcube-202501${day}.db`), "old");
  writeFileSync(join(backups, "before-schema-1-20250101-000000.db"), "old");
  utimesSync(join(backups, "before-schema-1-20250101-000000.db"), 1, 1);
  writeFileSync(join(dir, "state/logs/userlogins.log"), "today\n");
  writeFileSync(join(dir, "state/logs/userlogins.log.20250101"), "old\n");
  const out = run("daily");
  assert.equal(out.status, 0, out.stderr);
  const copies = readdirSync(backups).sort();
  assert.equal(copies.length, 7);
  assert.match(copies.at(-1), /^roundcube-20[^1]\d{5}\.db$|^roundcube-\d{8}\.db$/);
  const copy = JSON.parse(code('$d = new PDO("sqlite:" . $argv[1]); echo json_encode(array_map(fn ($t) => (int) $d->query("SELECT count(*) FROM {$t}")->fetchColumn(), ["contacts", "session", "cache"]));', join(backups, copies.at(-1))));
  assert.deepEqual(copy, [1, 0, 0]);
  assert.ok(!readFileSync(join(backups, copies.at(-1))).includes("secret"), "nor what is left of one");
  const logs = readdirSync(join(dir, "state/logs"));
  assert.equal(logs.length, 1);
  assert.match(logs[0], /^userlogins\.log\.\d{8}$/);
  assert.deepEqual(roundcube(dir, "SELECT count(*) FROM session"), [[1]], "the sessions themselves go on");
});

// ---- forgetting

const session = (id, name) => Buffer.from(`language|s:5:"en_US";user_id|i:${id};username|s:${name.length}:"${name}";`).toString("base64");
function withPeople() {
  const made = withDatabase();
  assert.equal(made.run("make").status, 0);
  const people = ["info@example.com", "Shop@Example.com", "info@sub.example.com", "info@notexample.com", "xinfo@example.com", "a@other.test"];
  roundcube(made.dir, people.flatMap((name, i) => [
    `INSERT INTO users VALUES (${i + 1}, '${name}', '')`, `INSERT INTO contacts VALUES (${i + 1}, ${i + 1}, 'friend-of-${i + 1}@example.org')`,
    `INSERT INTO session VALUES ('s${i + 1}', '${session(i + 1, name)}')`,
    `INSERT INTO uploads VALUES ('u${i + 1}', 's${i + 1}', '${JSON.stringify({ path: `${made.dir}/state/tmp/draft${i + 1}` })}')`,
  ]));
  people.forEach((_, i) => writeFileSync(join(made.dir, `state/tmp/draft${i + 1}`), "draft"));
  tries(join(made.dir, "state/db/signin.db"), people.map((name) => ["192.0.2.1", name.toLowerCase(), Math.floor(Date.now() / 1000)]));
  // Which people are still there, in each place.
  const left = () => {
    const numbers = (sql) => roundcube(made.dir, sql).map(([value]) => Number(String(value).replace(/^\D+/, "")));
    const all = [numbers("SELECT user_id FROM users WHERE username <> '-' ORDER BY 1"), numbers("SELECT user_id FROM contacts ORDER BY 1"), numbers("SELECT sess_id FROM session ORDER BY 1"),
      numbers("SELECT upload_id FROM uploads ORDER BY 1"), readdirSync(join(made.dir, "state/tmp")).map((name) => Number(name.slice(5))).sort(),
      JSON.parse(code('echo json_encode((new PDO("sqlite:" . $argv[1]))->query("SELECT mailbox FROM attempts")->fetchAll(PDO::FETCH_COLUMN));', join(made.dir, "state/db/signin.db"))).map((name) => people.findIndex((p) => p.toLowerCase() === name) + 1).sort()];
    for (const place of all) assert.deepEqual(place, all[0]);
    return all[0];
  };
  return { ...made, left, forget: (input) => php([join(made.dir, "webmail/sifruno/forget.php")], input) };
}

test("forget.php removes one mailbox or one domain everywhere, and nobody with a similar name", async (t) => {
  const { dir, forget, left } = withPeople();
  // As on a server, where webmail has both databases open all the time.
  // SQLite then keeps the last changes in a file of their own.
  const webmail = spawn("php", ["-r", '$open = []; foreach (["roundcube", "signin"] as $name) { $d = new PDO("sqlite:{$argv[1]}/{$name}.db"); $d->exec("PRAGMA journal_mode = WAL"); $d->query("SELECT count(*) FROM sqlite_master")->fetchAll(); $open[] = $d; } echo "open"; sleep(60);', "--", join(dir, "state/db")]);
  t.after(() => webmail.kill());
  await new Promise((done) => webmail.stdout.once("data", done));
  assert.deepEqual(left(), [1, 2, 3, 4, 5, 6]);
  assert.deepEqual(forget("nobody@example.com\n"), { status: 0, stdout: "", stderr: "" });
  assert.deepEqual(left(), [1, 2, 3, 4, 5, 6]);
  assert.deepEqual(forget("INFO@example.com\n"), { status: 0, stdout: "", stderr: "" });
  assert.deepEqual(left(), [2, 3, 4, 5, 6]);
  const files = readdirSync(join(dir, "state/db"));
  assert.ok(files.includes("roundcube.db-wal"), files.join(" "));
  for (const name of files) for (const text of ["friend-of-1@", "1info@example.com"]) assert.ok(!readFileSync(join(dir, "state/db", name)).includes(text), `${name} still holds ${text}`);
  assert.equal(forget("@example.com\na@other.test").status, 0);
  assert.deepEqual(left(), [3, 4]);
});

test("the next mailbox never gets the number of one that is gone, and attachments nobody has a session for go too", () => {
  const { dir, forget, left } = withPeople();
  const next = (name) => Number(roundcube(dir, [`INSERT INTO users (username) VALUES ('${name}')`, "SELECT max(user_id) FROM users"])[0][0]);
  roundcube(dir, [`INSERT INTO uploads VALUES ('u9', 'ended', '${JSON.stringify({ path: `${dir}/state/tmp/draft9` })}')`]);
  writeFileSync(join(dir, "state/tmp/draft9"), "a deleted mailbox's");
  assert.equal(forget("a@other.test").status, 0);
  assert.ok(!existsSync(join(dir, "state/tmp/draft9")));
  assert.deepEqual(roundcube(dir, "SELECT user_id, username FROM users WHERE user_id > 5"), [[7, "-"]], "6 was the highest");
  assert.equal(next("b@other.test"), 8);
  assert.equal(forget("b@other.test").status, 0);
  assert.deepEqual(roundcube(dir, "SELECT user_id, username FROM users WHERE user_id > 5"), [[9, "-"]], "one such row, not one more each time");
  assert.equal(forget("b@other.test").status, 0);
  assert.equal(next("b@other.test"), 10);
  assert.equal(forget("info@example.com").status, 0);
  roundcube(dir, "DELETE FROM users WHERE user_id > 6");
  assert.deepEqual(left(), [2, 3, 4, 5]);
});

test("forget.php changes nothing for a line that is no address, no line, or while webmail is updated", () => {
  const { dir, forget, left } = withPeople();
  for (const input of ["", "\n", "info", "info@example.com\n<b>@example.com", "@", "info@example", "@example.com'--", "info@example.com x", "info\0@example.com", "a@b@example.com", "@*.example.com"]) {
    const out = forget(input);
    assert.equal(out.status, 1, input);
    assert.match(out.stderr, /^webmail: [^\n]*nothing was removed\n$/, input);
  }
  writeFileSync(join(dir, "etc/paused"), "");
  assert.match(forget("info@example.com").stderr, /^webmail: closed for an update, so nothing was removed;/);
  rmSync(join(dir, "etc/paused"));
  assert.deepEqual(left(), [1, 2, 3, 4, 5, 6]);
});

test("forget.php says so when it cannot remove, and has nothing to do before the first database", () => {
  const { dir, forget, left } = withPeople();
  // Another program holds the database for as long as this one waits.
  const lock = spawn("php", ["-r", '$d = new PDO("sqlite:" . $argv[1]); $d->exec("BEGIN IMMEDIATE"); echo "held"; sleep(30);', "--", join(dir, "state/db/roundcube.db")]);
  return new Promise((done, failed) => {
    lock.stdout.once("data", () => {
      try {
        const out = forget("info@example.com");
        assert.equal(out.status, 1);
        assert.match(out.stderr, /^webmail: the data of an address could not be removed: [^\n]*locked[^\n]*\n$/);
        lock.kill();
        lock.once("close", () => {
          try {
            assert.deepEqual(left(), [1, 2, 3, 4, 5, 6]);
            const empty = place();
            assert.equal(php([join(empty, "webmail/sifruno/forget.php")], "info@example.com").status, 0);
            assert.deepEqual(readdirSync(join(empty, "state/db")), [], "it makes no database");
            done();
          } catch (e) { failed(e); }
        });
      } catch (e) { lock.kill(); failed(e); }
    });
  });
});

// ---- Roundcube's configuration

const config = (dir, sapi = "") => php(["-r", `${sapi}require $argv[1]; unset($config["http_client"]); echo json_encode(["session_lifetime" => $config["session_lifetime"], "key" => bin2hex($config["des_key"])] + $config, JSON_INVALID_UTF8_SUBSTITUTE);`, "--", join(dir, "webmail/config/config.inc.php")]);

test("the configuration pins the mail server's certificate, sends nothing outside and guards its cookies", () => {
  const dir = place();
  const key = "ab".repeat(32);
  writeFileSync(join(dir, "etc/des_key"), key);
  writeFileSync(join(dir, "etc/mail_host"), "mail.example.com\n");
  const without = JSON.parse(config(dir).stdout);
  assert.equal(without.sifruno_mail_server_known, false, "no certificate yet: the plugin lets nobody in");
  assert.equal(without.imap_conn_options.ssl.peer_fingerprint.sha256, "0".repeat(64));

  const made = spawnSync("openssl", ["req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-nodes", "-keyout", "/dev/null", "-subj", "/CN=mail.example.com", "-days", "2"], { encoding: "utf8" });
  assert.equal(made.status, 0, made.stderr);
  writeFileSync(join(dir, "etc/mail-cert.pem"), made.stdout);
  const print = spawnSync("openssl", ["x509", "-noout", "-fingerprint", "-sha256"], { input: made.stdout, encoding: "utf8" }).stdout.split("=")[1].trim().replaceAll(":", "").toLowerCase();
  const set = JSON.parse(config(dir).stdout);
  assert.equal(set.sifruno_mail_server_known, true);
  for (const kind of ["imap", "smtp"]) assert.deepEqual(set[`${kind}_conn_options`], { ssl: { peer_fingerprint: { sha256: print }, verify_peer: false, verify_peer_name: false } });
  assert.deepEqual([set.imap_host, set.smtp_host, set.smtp_user, set.smtp_pass], ["ssl://127.0.0.1:993", "ssl://127.0.0.1:465", "%u", "%p"]);
  assert.deepEqual([set.key, set.cipher_method], [key, "AES-256-GCM"]);
  assert.deepEqual(set.trusted_host_patterns, ["mail.example.com"]);
  for (const [name, value] of Object.entries({
    session_name: "__Host-roundcube_sessid", session_auth_name: "__Host-roundcube_sessauth", session_path: "/", session_domain: "", session_samesite: "Lax", use_https: true,
    enable_installer: false, enable_spellcheck: false, show_images: 0, imap_debug: false, smtp_debug: false, log_logins: true, display_product_info: 0,
  })) assert.deepEqual(set[name], value, name);
  assert.ok(set.plugins.includes("sifruno_signin"));
  for (const name of ["managesieve", "password", "enigma"]) assert.ok(!set.plugins.includes(name), name);
});

test("without the sign-in plugin or the settings Roundcube does not start", () => {
  for (const [harm, words] of [
    [(dir) => rmSync(join(dir, "webmail/plugins/sifruno_signin/sifruno_signin.php")), /the part that guards its sign-in is missing/],
    [(dir) => rmSync(join(dir, "webmail/plugins/sifruno_signin/attempts.php")), /the part that guards its sign-in is missing/],
    [(dir) => rmSync(join(dir, "etc/des_key")), /its settings on this server cannot be read/],
    [(dir) => writeFileSync(join(dir, "etc/des_key"), "short"), /its settings on this server cannot be read/],
    [(dir) => writeFileSync(join(dir, "etc/mail_host"), ""), /its settings on this server cannot be read/],
  ]) {
    const dir = place();
    writeFileSync(join(dir, "etc/des_key"), "ab".repeat(32));
    writeFileSync(join(dir, "etc/mail_host"), "mail.example.com\n");
    assert.equal(config(dir).status, 0);
    harm(dir);
    const out = config(dir);
    assert.equal(out.status, 1);
    assert.match(out.stderr, words);
    assert.match(out.stderr, /Tell your hosting provider/);
    assert.equal(out.stdout, "");
  }
});

test("every PHP file of webmail is without a syntax error", () => {
  for (const name of readdirSync(own, { recursive: true }).filter((name) => /\.(php|inc)$/.test(name))) assert.equal(php(["-l", join(own, name)]).status, 0, name);
});
