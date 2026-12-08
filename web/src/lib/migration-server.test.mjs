// Another Linux server for Move a website here: the answer's shape and the checks on what the person types; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const phpURL = moduleURL(readFileSync(new URL("./migration-php.ts", import.meta.url), "utf8"));
const server = await import(moduleURL(readFileSync(new URL("./migration-server.ts", import.meta.url), "utf8").replaceAll('"./migration-php"', JSON.stringify(phpURL))));

const site = (change = {}) => ({
  domain: "blog.example.com", aliases: [], www: true, server: "nginx", where: "/etc/nginx/conf.d/blog.conf line 1", doc_root: "/var/www/blog", owner: "nginx", account: "blog",
  php_source: "php8.2-fpm", php: "8.2", wordpress: true, database: "wordpress", certificate: false, movable: true, refused: [],
  not_carried: [{ part: "mail", text: "Email, DNS and FTP accounts stay on the old server." }, { part: "rule", text: "add_header: Extra response headers are not carried.", where: "/etc/nginx/conf.d/blog.conf line 9" }],
  ...change,
});

test("the server's websites are read", () => {
  const sites = server.parseSites({ sites: [site(), site({ domain: "app.example.com", movable: false, account: "", owner: "", doc_root: "", refused: [{ part: "rule", text: "proxy_pass: not converted.", where: "/etc/nginx/conf.d/app.conf line 4" }] })] });
  assert.equal(sites.length, 2);
  assert.equal(sites[0].database, "wordpress");
  assert.deepEqual(sites[0].not_carried[0], { part: "mail", text: "Email, DNS and FTP accounts stay on the old server.", where: "" });
  assert.equal(sites[1].refused[0].where, "/etc/nginx/conf.d/app.conf line 4");
  assert.equal(server.serverName(sites[0]), "nginx");
  assert.equal(server.serverName(site({ server: "apache" })), "Apache");
  // CyberPanel's and DirectAdmin's OpenLiteSpeed websites are listed too.
  const [ols] = server.parseSites({ sites: [site({ server: "openlitespeed", where: "/usr/local/lsws/conf/vhosts/blog.example.com/vhost.conf line 1" })] });
  assert.equal(server.serverName(ols), "OpenLiteSpeed");
  // A server from before PHP versions sends no plan.
  assert.equal(sites[0].php_plan, undefined);
});

test("a website's PHP plan says whether its version is installed here", () => {
  const [s] = server.parseSites({ sites: [site({ php_source: "php7.4-fpm", php: "7.4", php_exact: true, php_installed: false, php_nearest: "8.3" })] });
  assert.deepEqual(s.php_plan, { php: "7.4", php_exact: true, php_installed: false, php_nearest: "8.3" });
});

test("an answer that is not the server's websites is refused", () => {
  assert.equal(server.parseSites({}), undefined);
  assert.equal(server.parseSites({ sites: [site({ server: "iis" })] }), undefined);
  assert.equal(server.parseSites({ sites: [site({ movable: "yes" })] }), undefined);
  assert.equal(server.parseSites({ sites: [site({ refused: [{ part: "rule" }] })] }), undefined);
  assert.equal(server.parseSites({ sites: [site({ owner: "x".repeat(33) })] }), undefined);
});

test("the account name, password and key are checked before they are sent", () => {
  assert.equal(server.checkAccountName("blog"), undefined);
  assert.match(server.checkAccountName(""), /Enter/);
  assert.match(server.checkAccountName("Blog"), /lowercase/);
  assert.match(server.checkAccountName("1blog"), /starting with a letter/);
  assert.match(server.checkAccountName("ab"), /3 to 32/);
  assert.equal(server.checkRootPassword("correct horse"), undefined);
  assert.match(server.checkRootPassword("a\nb"), /line breaks/);
  assert.match(server.checkRootPassword(""), /Enter/);
  const key = "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAA\n-----END OPENSSH PRIVATE KEY-----\n";
  assert.equal(server.checkPrivateKey(key), undefined);
  assert.equal(server.checkPrivateKey("-----BEGIN RSA PRIVATE KEY-----\nMIIE\n-----END RSA PRIVATE KEY-----"), undefined);
  assert.match(server.checkPrivateKey("ssh-ed25519 AAAAC3Nza root@x"), /public key/);
  assert.match(server.checkPrivateKey(""), /Paste/);
});

test("a database is typed in only for a website that moves and is not WordPress", () => {
  assert.equal(server.takesTypedDatabase(site({ wordpress: false, database: "" })), true);
  assert.equal(server.takesTypedDatabase(site()), false);
  assert.equal(server.takesTypedDatabase(site({ wordpress: false, movable: false })), false);
});

test("a typed database is checked before it is sent, all three fields or none", () => {
  const typed = { name: "shop", user: "shopuser", password: "fixture typed secret" };
  assert.deepEqual(server.checkTypedDatabase(typed), {});
  assert.deepEqual(server.checkTypedDatabase({ name: "", user: "", password: "" }), {});
  const missing = server.checkTypedDatabase({ name: "shop", user: "", password: "" });
  assert.equal(missing.name, undefined);
  assert.match(missing.user, /Enter the database user/);
  assert.match(missing.password, /Enter the password/);
  assert.match(server.checkTypedDatabase({ ...typed, name: "shop-db" }).name, /letters, digits or _/);
  assert.match(server.checkTypedDatabase({ ...typed, name: "sho%" }).name, /letters, digits or _/);
  assert.match(server.checkTypedDatabase({ ...typed, name: "x".repeat(65) }).name, /1 to 64/);
  assert.match(server.checkTypedDatabase({ ...typed, name: "MySQL" }).name, /server's own database/);
  assert.match(server.checkTypedDatabase({ ...typed, name: "performance_schema" }).name, /server's own database/);
  assert.match(server.checkTypedDatabase({ ...typed, user: "shop user" }).user, /letters, digits or _/);
  assert.match(server.checkTypedDatabase({ ...typed, user: "Root" }).user, /administrator/);
  assert.match(server.checkTypedDatabase({ ...typed, password: "a\tb" }).password, /line breaks and tabs/);
  assert.match(server.checkTypedDatabase({ ...typed, password: "é".repeat(513) }).password, /at most 1024/);
  // No problem text repeats the password.
  for (const password of ["a\tb", "é".repeat(513), "fixture typed secret"]) {
    for (const text of Object.values(server.checkTypedDatabase({ name: "mysql", user: "root", password }))) assert.ok(!text.includes(password));
  }
});

test("the start sends the typed database as typed_database's fields, or nothing", () => {
  const typed = { name: "shop", user: "shopuser", password: " spaces kept " };
  assert.deepEqual(server.typedDatabaseField(typed), { name: "shop", user: "shopuser", password: " spaces kept " });
  assert.deepEqual(Object.keys(server.typedDatabaseField(typed)), ["name", "user", "password"]);
  assert.equal(server.typedDatabaseField({ name: "", user: "", password: "" }), undefined);
  assert.equal(JSON.stringify({ source: "s", username: "blog", site: "blog.example.com", typed_database: server.typedDatabaseField(typed) }),
    '{"source":"s","username":"blog","site":"blog.example.com","typed_database":{"name":"shop","user":"shopuser","password":" spaces kept "}}');
});
