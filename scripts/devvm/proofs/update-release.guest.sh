#!/usr/bin/env bash
# Runs inside a NEW dev VM as root (proof.sh update-release copies it in):
#   update-release.guest.sh OLD_DIR vX.Y.Z      update to a published release
#   update-release.guest.sh OLD_DIR NEW_DIR     update to an unpacked one
# With "services" as a third argument the server also hosts DNS and email and
# runs an app in a container (0.8.0 and later), and those are looked at too.
# Installs an older release as published, fills it as a small host would (an
# admin, a customer with a WordPress website, a second website, an API token),
# updates it, and looks whether everything is still there and still works.
# Then it goes back to the old release and forward again. The server is
# changed for good, so it runs only where Sifruno was never installed.
# No password, code, token, key or setup link is printed.
# shellcheck disable=SC2317 # the helpers are called through check
set -uo pipefail

OLD_DIR="$1"
TO="$2"
SERVICES="${3:-}"
HERE="$(cd "$(dirname "$0")" && pwd)" # with email.client.py and container.app.mjs
INSTALLED=/usr/local/lib/sifruno
STATE=/var/lib/sifpanel/state
STORE=/var/lib/sifruno-rollback
STARTED="$(date '+%m/%d/%Y %H:%M:%S')"
fails=0

pass() { printf 'PASS  %s\n' "$1"; }
fail() { printf 'FAIL  %s\n' "$1"; fails=$((fails + 1)); }
check() {
  local what="$1"
  shift
  if "$@" >/dev/null 2>&1; then pass "$what"; else fail "$what"; fi
}
version() { "$INSTALLED/bin/sifruno" --version; }
running() { systemctl is-active --quiet sifruno && systemctl is-active --quiet sifruno-broker; }
answers() { curl -q --noproxy '*' --max-time 10 -fsS -o /dev/null http://127.0.0.1:8080/; }
wait_panel() { for _ in $(seq 120); do answers 2>/dev/null && running && return 0; sleep 2; done; return 1; }
serving() { check "both services run and the panel answers" wait_panel; }
phase() { python3 -I "$DIR/panel.py" "$DIR/kept.json" "$STATE" "$@"; fails=$((fails + $?)); }
pids() { systemctl show -P MainPID pdns stalwart | paste -sd " " -; }
mail_version() { "$INSTALLED/stalwart" --version 2>/dev/null | head -n 1; }
mail_greets() { [ "$(timeout 20 bash -c 'exec 3<>/dev/tcp/127.0.0.1/25; head -c 3 <&3; echo QUIT >&3' 2>/dev/null)" = 220 ]; }
wait_mail() { for _ in $(seq 60); do mail_greets && return 0; sleep 2; done; return 1; }
export SERVICES HERE

exec 2>&1
if [ -e "$INSTALLED" ] || [ -e /var/lib/sifruno-broker ]; then
  echo "Sifruno is installed here already: this proof needs a new VM (vm.sh destroy, create, start)." >&2
  exit 1
fi
DIR="$(mktemp -d /root/update-release.XXXXXXXX)"
trap 'kill "${watch:-}" "${watch_services:-}" 2>/dev/null; rm -rf -- "$DIR"' EXIT
# The panel opens from other computers, as on most servers: that gives both
# services options of their own (0.9.8 did not start with one of them).
OPTIONS=(--no-firewall --panel-host panel.example.test)
# Documentation names and addresses: no mail and no question leaves the VM.
[ -z "$SERVICES" ] || OPTIONS+=(--public-ip 203.0.113.10 --dns --dns-ns1 ns1.example.test --dns-ns2 ns2.example.test --containers)
EMAIL=()
[ -z "$SERVICES" ] || EMAIL=(--email --mail-host mail.example.test)

# panel.py talks to the panel as a browser on the server does. What the next
# phase needs (passwords, secrets, the token) is in kept.json, root's alone,
# which the script above deletes.
cat > "$DIR/panel.py" <<'PY'
import base64, glob, hashlib, hmac, http.client, json, os, re, secrets, socket, ssl, struct, subprocess, sys, time

KEPT, STATE, PHASE = sys.argv[1:4]
SERVICES, HERE = os.environ.get("SERVICES"), os.environ["HERE"]
ORIGIN = "http://127.0.0.1:8080"
failed = 0
last = {}


def check(what, ok, why=""):
    global failed
    failed += not ok
    print(("PASS  " if ok else "FAIL  ") + what + ("" if ok or not why else " (" + str(why)[:300] + ")"), flush=True)
    return ok


class Browser:
    def __init__(self, token=""):
        self.cookie, self.csrf, self.token = "", "", token

    def call(self, method, path, body=None, wait=120):
        c = http.client.HTTPConnection("127.0.0.1", 8080, timeout=wait)
        head = {"Content-Type": "application/json"}
        head |= {"Authorization": "Bearer " + self.token} if self.token else {"Origin": ORIGIN}
        if self.cookie:
            head |= {"Cookie": self.cookie, "X-CSRF-Token": self.csrf}
        try:
            c.request(method, path, None if method == "GET" else json.dumps(body or {}), head)
            r = c.getresponse()
            raw = r.read()
        except OSError as e:
            return 0, {"detail": str(e)}
        if r.getheader("Set-Cookie"):
            self.cookie = r.getheader("Set-Cookie").split(";")[0]
        try:
            out = json.loads(raw)
        except ValueError:
            out = {}
        if isinstance(out, dict) and out.get("csrf_token"):
            self.csrf = out["csrf_token"]
        return r.status, out


def code(secret):
    # A code works once, so a second one in the same 30 seconds waits.
    while last.get(secret) == int(time.time()) // 30:
        time.sleep(1)
    step = last[secret] = int(time.time()) // 30
    mac = hmac.new(base64.b32decode(secret + "=" * (-len(secret) % 8)), struct.pack(">Q", step), hashlib.sha1).digest()
    at = mac[-1] & 15
    return "%06d" % ((struct.unpack(">I", mac[at:at + 4])[0] & 0x7FFFFFFF) % 1000000)


def login(who):
    b = Browser()
    status, out = b.call("POST", "/api/v1/session/login", {"username": who["username"], "password": who["password"], "totp_code": code(who["secret"])})
    return b, status, out


def page(domain, path="/"):
    c = http.client.HTTPConnection("127.0.0.1", 80, timeout=90)
    try:
        c.request("GET", path, headers={"Host": domain, "User-Agent": "Mozilla/5.0"})
        r = c.getresponse()
        return r.status, r.read().decode("utf-8", "replace")
    except OSError as e:
        return 0, str(e)


def make(browser, kind, body):
    """Makes a website as New website does, and waits for its job."""
    status, out = browser.call("POST", "/api/v1/websites/" + kind, body)
    job = out.get("job") or {}
    since = time.time()
    while job.get("state") not in ("succeeded", "failed") and job.get("id") and time.time() - since < 1500:
        time.sleep(5)
        job = browser.call("GET", "/api/v1/websites/jobs/" + job["id"])[1].get("job") or job
    check(f"the website {body['domain']} is made", job.get("state") == "succeeded", (status, out.get("detail"), job.get("state"), job.get("error")))
    return site(browser, body["domain"])


def sites(browser):
    return {s["domain"]: s for s in browser.call("GET", "/api/v1/websites/sites")[1].get("sites") or []}


def site(browser, domain):
    return sites(browser).get(domain) or {}


def save(browser, account, path, text, version=""):
    return browser.call("POST", f"/api/v1/websites/sites/{account}/files/save", {"path": path, "content": text, "expected_version": version})


def before():
    kept = {"wp": "shop.example.test", "php": "blog.example.test", "words": "Kept words " + secrets.token_hex(8)}
    key = Browser()
    check("the access key signs in on the server", key.call("POST", "/api/v1/session/login", {"access_key": open(STATE + "/operator/access.key").read().strip()})[0] == 200)
    admin = kept["admin"] = {"username": "hostadmin", "password": secrets.token_urlsafe(18)}
    admin["secret"] = key.call("POST", "/api/v1/session/setup/totp", {"username": admin["username"]})[1]["secret"]
    check("the first admin is set up", key.call("POST", "/api/v1/session/setup/admin", {"username": admin["username"], "password": admin["password"], "totp_code": code(admin["secret"])})[0] in (200, 201))
    a, status, _ = login(admin)
    check("the admin signs in", status == 200, status)
    make(a, "php", {"domain": kept["php"], "php_version": "8.3", "database": "none"})
    account = site(a, kept["php"]).get("account_id", "")
    there = a.call("GET", f"/api/v1/websites/sites/{account}/files?path=public_html")[1].get("entries") or []
    version = next((e.get("version", "") for e in there if e["name"] == "index.php"), "")
    status, out = save(a, account, "public_html/index.php", "<?php echo '" + kept["words"] + "', ' PHP ', PHP_MAJOR_VERSION, '.', PHP_MINOR_VERSION;\n", version)
    check("its page is written in the file manager", status == 200, (status, out.get("detail")))
    make(a, "wordpress", {"domain": kept["wp"], "title": kept["words"], "admin_user": "shopowner", "admin_email": "owner@example.test", "admin_password": secrets.token_urlsafe(18), "php_version": "8.3"})
    wp = site(a, kept["wp"]).get("account_id", "")
    customer = kept["customer"] = {"username": "bakery", "password": secrets.token_urlsafe(18)}
    status, out = a.call("POST", "/api/v1/session/customers", {"username": customer["username"], "websites": [wp]})
    token = (re.findall(r"setup#([A-Za-z0-9_-]+)", out.get("setup_link", "")) or [""])[0]
    check("the admin makes a customer's login", status == 200 and token, (status, out.get("error")))
    c = Browser()
    customer["secret"] = c.call("POST", "/api/v1/session/customer-setup/begin", {"token": token})[1].get("secret", "")
    check("the customer sets the login up", c.call("POST", "/api/v1/session/customer-setup/finish", {"token": token, "password": customer["password"], "totp_code": code(customer["secret"])})[0] in (200, 201))
    status, out = a.call("POST", "/api/v1/session/tokens", {"name": "Billing", "expires_in_days": 30})
    kept["token"] = out.get("token", "")
    check("the admin makes an API token", status in (200, 201) and kept["token"], status)
    if SERVICES:
        make(a, "php", {"domain": "app.example.test", "php_version": "8.3", "database": "none"})
    now = sites(a)
    kept["sites"] = {d: {k: now[d].get(k) for k in ("account_id", "username", "kind", "php_version", "wordpress_version", "created_at")} for d in now}
    if SERVICES:
        turn_on(kept, a)
    kept["admin_session"] = {"cookie": a.cookie, "csrf": a.csrf}
    with open(os.open(KEPT, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as f:
        json.dump(kept, f)
    served(kept)


def served(kept):
    status, text = page(kept["php"])
    check(f"{kept['php']} shows its page", status == 200 and kept["words"] in text and "PHP 8.3" in text, (status, text[:120]))
    status, text = page(kept["wp"])
    check(f"{kept['wp']} shows WordPress with its own title from the database", status == 200 and kept["words"] in text and "wp-content" in text, (status, text[:120]))


def same(kept):
    """What was there before the update is there now, and works."""
    a, status, out = login(kept["admin"])
    check("the admin signs in with the old password and authenticator", status == 200, (status, out.get("error")))
    now = sites(a)
    for d, was in kept["sites"].items():
        is_now = {k: (now.get(d) or {}).get(k) for k in was}
        check(f"{d} is listed as it was", is_now == was and now[d]["state"] == "active", (is_now, was))
    c, status, out = login(kept["customer"])
    check("the customer signs in with the old password and authenticator", status == 200, (status, out.get("error")))
    check("and sees its website only", list(sites(c)) == [kept["wp"]], list(sites(c)))
    status, out = Browser(kept["token"]).call("GET", "/api/v1/websites/sites")
    check("the API token still works", status == 200 and len(out.get("sites") or []) == len(now) >= 2, status)
    served(kept)
    if SERVICES:
        same_services(kept, a)
    return a


# DNS, email and the app in a container.
MAIL, PEM = "mail.example.test", os.path.dirname(KEPT) + "/mail.pem"
NAMES = [("shop", "A"), ("www.shop", "A"), ("extra.shop", "A"), ("extra.shop", "TXT"), ("shop", "NS"), ("shop", "MX"), ("shop", "TXT"), ("_dmarc.shop", "TXT"), ("blog", "A"), ("blog", "DNSKEY")]


def dig(name, kind):
    out = subprocess.run(["dig", "+norecurse", "+short", "+time=5", "+tries=2", "@127.0.0.1", name, kind], capture_output=True, text=True).stdout
    return sorted(out.splitlines())


def mail(*args):
    """A mail program or another mail server: exit status and what it printed."""
    r = subprocess.run(["python3", "-I", HERE + "/email.client.py", "--host", MAIL, "--ca", PEM, *args], capture_output=True, text=True, timeout=300)
    return r.returncode, (r.stdout + r.stderr).strip()


def reads(user, subject, seconds=120):
    since = time.time()
    while True:
        status, out = mail("read", user, word_file(user))
        if (status == 0 and subject in out) or time.time() - since > seconds:
            return status == 0 and subject in out, out
        time.sleep(3)


def word_file(user):
    return os.path.dirname(KEPT) + "/" + user.replace("@", ".at.")


def mailbox_word(user):
    """A new password, in the file the mail program reads it from."""
    word = secrets.token_urlsafe(18).replace("-", "x").replace("_", "y")
    with open(os.open(word_file(user), os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as f:
        f.write(word)
    return word


def webmail():
    """The page at https://MAIL/, its certificate checked against the mail server's."""
    try:
        c = http.client.HTTPConnection(MAIL)
        c.sock = ssl.create_default_context(cafile=PEM).wrap_socket(socket.create_connection(("127.0.0.1", 443), 90), server_hostname=MAIL)
        c.request("GET", "/")
        r = c.getresponse()
        return r.status, r.read().decode("utf-8", "replace")
    except OSError as e:
        return 0, str(e)


class Services:
    """What the admin does on the DNS, Email and app pages of the websites."""

    def __init__(self, kept, browser):
        self.browser = browser
        self.at = {d.split(".")[0]: "/api/v1/websites/sites/" + s["account_id"] for d, s in kept["sites"].items()}

    def get(self, site, page):
        return self.browser.call("GET", f"{self.at[site]}/{page}")[1]

    def dns(self, site, action, **body):
        now = self.get(site, "dns")
        return self.browser.call("POST", f"{self.at[site]}/dns/{action}", {"expected_revision": now.get("revision", 0)} | ({} if action == "enable" else {"expected_serial": now.get("serial", 0)}) | body)

    def email(self, action, **body):
        now = self.get("shop", "email")
        if action == "mailboxes/delete":
            body["expected_version"] = now.get("version", "")
        if action == "dns":
            body["expected_serial"] = now["dns"].get("serial", 0)
        return self.browser.call("POST", f"{self.at['shop']}/email/{action}", {"expected_revision": now.get("revision", 0)} | body, 300)

    def app(self, action="", **body):
        # The server downloads the image and starts the app before it answers.
        return self.browser.call("POST", f"{self.at['app']}/container{action}", {"expected_revision": self.get("app", "container").get("revision", 0)} | body, 1500)

    def look(self):
        """Everything of the three that an update must leave alone."""
        out = {}
        for site in ("shop", "blog"):
            zone = self.get(site, "dns")
            out[f"the DNS page of {site}.example.test"] = [zone.get(k) for k in ("hosted", "signed", "keys")] + [r for r in zone.get("record_sets") or [] if r["type"] != "SOA"]
        out["what PowerDNS answers"] = {f"{n} {t}": dig(n + ".example.test", t) for n, t in NAMES}
        box = self.get("shop", "email")
        out["the Email page"] = [box.get(k) for k in ("hosted", "mail_host", "allowance_mb", "forwarders", "catch_all", "records")] + [(m["name"], m["quota_mb"]) for m in box.get("mailboxes") or []]
        out["the mail server's certificate"] = mail("certificate")
        app = self.get("app", "container")
        out["the app's settings"] = [app.get(k) for k in ("set_up", "image", "image_id", "port", "command", "env_names")] + [app.get("status", {}).get("state")]
        return json.loads(json.dumps(out))


def the_app():
    status, text = page("app.example.test")
    try:
        return status, json.loads(text)
    except ValueError:
        return status, {"text": text[:120]}


def turn_on(kept, a):
    s = Services(kept, a)
    for site in ("shop", "blog"):
        status, out = s.dns(site, "enable")
        check(f"the server hosts the DNS zone of {site}.example.test", status == 200 and dig(site + ".example.test", "A") == ["203.0.113.10"], (status, out.get("detail")))
    status, out = s.dns("shop", "records", name="extra", type="A", ttl=300, values=["198.51.100.20"])
    status2, out2 = s.dns("shop", "records", name="extra", type="TXT", ttl=300, values=["kept=" + kept["words"]])
    check("with records of its own", (status, status2) == (200, 200), (status, out.get("detail"), status2, out2.get("detail")))
    status, out = s.dns("blog", "sign")
    check("and signs the other zone (DNSSEC)", status == 200 and len(dig("blog.example.test", "DNSKEY")) == 1, (status, out.get("detail")))
    pem = re.findall("-----BEGIN CERTIFICATE-----.+?-----END CERTIFICATE-----\n", open("/etc/stalwart/tls/mail.pem").read(), re.S)
    with open(PEM, "w") as f:
        f.write("".join(pem))
    status, out = s.email("enable", allowance_mb=200)
    status2, out2 = s.email("mailboxes", name="info", password=mailbox_word("info@shop.example.test"), quota_mb=50)
    status3, out3 = s.email("forwarders", name="team", to=["info@shop.example.test"])
    status4, out4 = s.email("dns")
    check("email is on for shop.example.test, with a mailbox, a forwarder and its DNS records", (status, status2, status3, status4) == (200,) * 4, [(status, out.get("detail")), (status2, out2.get("detail")), (status3, out3.get("detail")), (status4, out4.get("detail"))])
    status, out = mail("deliver", "anna@outside.example.com", "team@shop.example.test", "--subject", "before the update")
    ok, seen = reads("info@shop.example.test", "before the update")
    check("mail from another server to the forwarder is in the mailbox", status == 0 and ok, (out, seen))
    status, text = webmail()
    check("webmail opens at the mail server's name", status == 200 and "rcmlogin" in text, (status, text[:200]))
    s.browser.call("POST", s.at["app"] + "/files/folder", {"path": "app-data"})
    status, out = save(a, s.at["app"].rsplit("/", 1)[1], "app-data/server.mjs", open(HERE + "/container.app.mjs").read())
    check("the app's program is put into app-data", status == 200, (status, out.get("detail")))
    status, out = s.app(image="docker.io/library/node:24-alpine", port=3000, command="node /data/server.mjs", env=[{"name": "APP_VERSION", "value": kept["words"]}])
    check("the app runs in its container", status == 200 and out.get("status", {}).get("state") == "running", (status, out.get("detail")))
    status, said = the_app()
    check("and app.example.test shows it", status == 200 and said.get("version") == kept["words"], (status, said))
    kept["started"], kept["services"] = said.get("started"), s.look()


def same_services(kept, a):
    s = Services(kept, a)
    now = s.look()
    for what, was in kept["services"].items():
        check(what + ": as it was", now[what] == was, "now " + json.dumps(now[what])[:140] + " was " + json.dumps(was)[:140])
    ok, seen = reads("info@shop.example.test", "before the update", 0)
    check("the mailbox opens with its password, and the old message is in it", ok, seen)
    status, text = webmail()
    check("webmail opens", status == 200 and "rcmlogin" in text, (status, text[:200]))
    status, said = the_app()
    check("app.example.test shows the app, with its variable", status == 200 and said.get("version") == kept["words"], (status, said))
    print("  the app " + ("ran on all the while" if said.get("started") == kept["started"] else "was started again since the last look"))
    kept["started"] = said.get("started")


def services_work(kept, a, word):
    """This release changes what the old one set up."""
    s = Services(kept, a)
    name = word + ".shop.example.test"
    status, out = s.dns("shop", "records", name=word, type="A", ttl=300, values=["198.51.100.30"])
    there = dig(name, "A")
    status2, out2 = s.dns("shop", "records", name=word, type="A")
    check("a DNS record is added, answered and deleted", (status, there, status2, dig(name, "A")) == (200, ["198.51.100.30"], 200, []), (status, out.get("detail"), there, status2, out2.get("detail")))
    user = word + "@shop.example.test"
    status, out = s.email("mailboxes", name=word, password=mailbox_word(user), quota_mb=50)
    mail("deliver", "anna@outside.example.com", user, "--subject", "from outside, " + word)
    ok, seen = reads(user, "from outside, " + word)
    check("a new mailbox gets mail from another server", status == 200 and ok, (status, out.get("detail"), seen))
    status, out = mail("submit", user, word_file(user), "info@shop.example.test", "--subject", "from " + word)
    ok, seen = reads("info@shop.example.test", "from " + word)
    check("and sends some to the old one", status == 0 and ok, (out, seen))
    status, out = s.email("mailboxes/delete", name=word)
    check("and is deleted", status == 200 and mail("read", user, word_file(user))[0] == 1, (status, out.get("detail")))
    status, out = s.app("/stop")
    stopped = the_app()[1].get("app")
    status2, out2 = s.app("/start")
    said = the_app()[1]
    check("the app is stopped and started", (status, stopped, status2) == (200, None, 200) and said.get("version") == kept["words"], (status, out.get("detail"), stopped, status2, out2.get("detail"), said))
    kept["started"] = said.get("started")
    with open(KEPT, "w") as f:
        json.dump(kept, f)


def works(kept, a, word):
    """The broker of this release changes a website the old one made."""
    account = kept["sites"][kept["php"]]["account_id"]
    status, out = save(a, account, f"public_html/{word}.txt", word + "\n")
    check("a file saved in the file manager is served", status == 200 and page(kept["php"], f"/{word}.txt") == (200, word + "\n"), (status, out.get("detail")))
    shop = kept["sites"][kept["wp"]]
    status, out = a.call("GET", f"/api/v1/websites/sites/{shop['account_id']}/wordpress-updates", wait=300)
    if PHASE == "back" and status == 404:
        print("  the old release does not look for updates of a WordPress website")
    else:
        check("WP-CLI looks for updates of the WordPress website", status == 200 and out.get("version") == shop["wordpress_version"], (status, out.get("detail"), out.get("version")))
    print("  with " + ", ".join(sorted(os.path.basename(p) for p in glob.glob("/usr/local/lib/sifruno/wp-cli*.phar"))) + " on the server; newer: " + (", ".join(f"{i['name']} {i['version']} to {i['update_version']}" for part in ("core", "plugins", "themes") for i in out.get(part) or []) or "nothing"))
    for state, wanted in (("suspended", False), ("active", True)):
        revision = site(a, kept["php"]).get("revision")
        status, out = a.call("POST", f"/api/v1/websites/sites/{account}/state", {"state": state, "expected_revision": revision}, 300)
        # The web server takes the change up a moment later.
        shows, since = not wanted, time.time()
        while shows != wanted and time.time() - since < 60:
            time.sleep(1)
            shows = kept["words"] in page(kept["php"])[1]
        check(f"the website is {state}, and its page {'shows' if wanted else 'does not show'}", status == 200 and site(a, kept["php"]).get("state") == state and shows == wanted, (status, out.get("detail"), shows))
    if SERVICES:
        services_work(kept, a, word)


def health(a):
    """The installed units: the panel lists and restarts services, and reads logs."""
    status, out = a.call("GET", "/api/v1/hosting-services")
    runs = {i["id"]: i["state"] for i in out.get("items") or []}
    wanted = ["web", "database", *(["email", "dns"] if SERVICES else []), "cron", "ssh", "panel", "helper"]
    check("the panel says that each service of the server runs", status == 200 and list(runs) == wanted and set(runs.values()) == {"running"}, (status, out.get("detail"), runs))
    logs = {i: a.call("GET", f"/api/v1/hosting-services/{i}/log") for i in wanted}
    check("and shows each one's log", all(s == 200 and o.get("lines") for s, o in logs.values()), {i: (s, o.get("detail"), len(o.get("lines") or [])) for i, (s, o) in logs.items()})
    for service, unit in (("cron", "crond"), ("database", "mariadb"), ("web", "lsws")):
        was = subprocess.run(["systemctl", "show", "-P", "MainPID", unit], capture_output=True, text=True).stdout
        status, out = a.call("POST", f"/api/v1/hosting-services/{service}/restart", {}, 300)
        now = subprocess.run(["systemctl", "show", "-P", "MainPID", unit], capture_output=True, text=True).stdout
        check(f"{unit} is restarted from the panel", status == 200 and now not in (was, "0\n"), (status, out.get("detail"), was, now))


def update(kept, tag):
    """Update now, as the admin presses it."""
    a, status, _ = login(kept["admin"])
    out = {}
    for _ in range(10):
        status, out = a.call("GET", "/api/v1/updates?refresh=true")
        if (out.get("latest") or {}).get("tag") == tag:
            break
        time.sleep(40)
    latest = out.get("latest") or {}
    if latest.get("tag") != tag:
        # GitHub answers 60 lookups an hour for one address, and this
        # server may share its address with others.
        print("  the panel could not ask GitHub for the latest release: " + json.dumps({k: latest.get(k) for k in ("state", "tag", "detail")}))
        sys.exit(42)
    check("the panel says that the update is available", out.get("update_available") is True, out.get("installed"))
    status, out = a.call("POST", "/api/v1/updates", {"tag": tag})
    check("Update now starts it", status == 200 and (out.get("run") or {}).get("state") == "running", (status, out.get("detail")))


kept = {} if PHASE == "before" else json.load(open(KEPT))
if PHASE == "before":
    before()
elif PHASE == "update":
    update(kept, sys.argv[4])
elif PHASE == "after":
    old = Browser()
    old.cookie, old.csrf = kept["admin_session"]["cookie"], kept["admin_session"]["csrf"]
    print("  the session from before the update " + ("is still signed in" if old.call("GET", "/api/v1/websites/sites")[0] == 200 else "ended: the admin signs in again"))
    a = same(kept)
    works(kept, a, "after")
    status, out = a.call("GET", "/api/v1/websites/plans")
    check("the new release's plans open", status == 200, status)
    health(a)
    served(kept)
    make(a, "php", {"domain": "new.example.test", "php_version": "8.3", "database": "none"})
elif PHASE == "updated":
    status, out = login(kept["admin"])[0].call("GET", "/api/v1/updates")
    run = out.get("run") or {}
    check("the Updates page says that the update succeeded", run.get("state") == "succeeded" and run.get("tag") == sys.argv[4], run)
else:
    works(kept, same(kept), PHASE)
sys.exit(min(failed, 40))
PY

echo "# An older release, in use, is updated"
echo "# $(date -u +%FT%TZ)  $(cat /etc/redhat-release)  kernel $(uname -r)  SELinux $(getenforce)"

echo
echo "## 1. The old release on a new server"
[ -z "$SERVICES" ] || dnf -y -q install bind-utils >/dev/null 2>&1 # dig
# OpenLiteSpeed 1.9.6 (2026-12-11) runs its workers as a user that 0.4.0 and
# older do not know, so every website answers 403 with it. A server in use
# with such a release runs the version before.
if ! grep -q workerUser "$OLD_DIR/install.sh"; then
  echo 'excludepkgs=openlitespeed-1.9.6*' >>/etc/dnf/dnf.conf
  echo "  this release does not know OpenLiteSpeed 1.9.6: it gets the version before"
fi
# 0.6.0 to 0.9.1 set webmail up before the folder it needs, so on a new server
# their --email works only once Sifruno is there.
status=0
if [ -n "$SERVICES" ] && [ "$(sed -n 's/^ *step ".*" \(step_acme\|step_webmail\)$/\1/p' "$OLD_DIR/install.sh" | head -n 1)" = step_webmail ]; then
  echo "  this release cannot set up email on a new server: it is installed without, and then again with it"
  bash "$OLD_DIR/install.sh" "${OPTIONS[@]}" >"$DIR/install.log" 2>&1
  status=$?
  check "install.sh ends well without --email" test "$status" -eq 0
fi
OPTIONS+=(${EMAIL[@]+"${EMAIL[@]}"})
if [ "$status" -eq 0 ]; then
  bash "$OLD_DIR/install.sh" "${OPTIONS[@]}" >"$DIR/install.log" 2>&1
  status=$?
fi
check "install.sh ends well" test "$status" -eq 0
[ "$status" -eq 0 ] || { tail -30 "$DIR/install.log"; exit 1; }
OLD="$(version)"
echo "  installed: $OLD, $(rpm -q openlitespeed)"
serving
[ -z "$SERVICES" ] || echo "  with: $(rpm -q pdns podman | paste -sd ' ' -), Stalwart $(mail_version)"

echo
echo "## 2. A small host's panel"
phase before
[ "$fails" -eq 0 ] || { echo "$fails check(s) failed: there is nothing to update."; exit 1; }

echo
echo "## 3. The update"
# A visitor asks for both websites every other second meanwhile.
(while :; do
  for name in shop blog; do
    curl -q --noproxy '*' -s -o /dev/null -m 30 -H "Host: $name.example.test" -w '%{http_code}\n' http://127.0.0.1/ >>"$DIR/visits"
  done
  sleep 2
done) &
watch=$!
if [ -n "$SERVICES" ]; then
  options="$(cat /etc/sifruno/install-options)"
  before="$(pids)"
  mail_was="$(mail_version)"
  # So do somebody who looks the domain up, another mail server (its greeting
  # is enough) and a visitor of the app.
  (while :; do
    if [ "$(dig +short +norecurse +time=5 +tries=2 @127.0.0.1 shop.example.test A)" = 203.0.113.10 ]; then echo "DNS yes"; else echo "DNS no $(date -u +%T)"; fi
    if mail_greets; then echo "mail yes $(date -u +%T)"; else echo "mail no $(date -u +%T)"; fi
    if curl -q --noproxy '*' -s -m 30 -H 'Host: app.example.test' http://127.0.0.1/ | grep -q '"app":"node'; then echo "app yes"; else echo "app no $(date -u +%T)"; fi
    sleep 2
  done >>"$DIR/answers") &
  watch_services=$!
fi
if [ -d "$TO" ]; then
  echo "  with the new release's install.sh"
  bash "$TO/install.sh" "${OPTIONS[@]}" >"$DIR/update.log" 2>&1
  status=$?
  want="$("$TO/bin/sifruno" --version)"
else
  want="Sifruno $TO"
  phase_status=0
  python3 -I "$DIR/panel.py" "$DIR/kept.json" "$STATE" update "$TO" || phase_status=$?
  if [ "$phase_status" -eq 42 ]; then
    echo "  so the updater is started here with the tag, in the unit and with the program the panel's button starts"
    systemd-run --quiet --unit=sifruno-update.service --collect -- "$INSTALLED/bin/sifruno-update" "$TO"
  else
    fails=$((fails + phase_status))
  fi
  for _ in $(seq 720); do
    grep -qE '^state=(succeeded|failed)' /var/lib/sifruno-update/status 2>/dev/null && break
    sleep 5
  done
  sed 's/^/  /' /var/lib/sifruno-update/status
  cp /var/lib/sifruno-update/update.log "$DIR/update.log"
  grep -q '^state=succeeded' /var/lib/sifruno-update/status
  status=$?
fi
kill "$watch" ${watch_services:+"$watch_services"}
check "the update ends well" test "$status" -eq 0
[ "$status" -eq 0 ] || tail -40 "$DIR/update.log"
grep -E '^(Kept|Changed|  - )' "$DIR/update.log" | cut -c1-200 | head -40 | sed 's/^/  /'
echo "  installed: $(version)"
check "the installed release is the new one" test "$(version)" = "$want"
serving
echo "  a visitor's answers meanwhile: $(sort "$DIR/visits" | uniq -c | awk '{printf "%s x HTTP %s  ", $1, $2}')"
check "the websites answered a visitor during the update" grep -q '^200$' "$DIR/visits"
if grep -q '^5' "$DIR/visits"; then fail "and never with an error of the server"; else pass "and never with an error of the server"; fi
if [ -n "$SERVICES" ]; then
  for name in DNS mail app; do
    yes="$(grep -c "^$name yes" "$DIR/answers")" no="$(grep "^$name no" "$DIR/answers" | cut -d' ' -f3 | paste -sd ' ' -)"
    if [ "$name" = mail ] && [ "$(mail_version)" != "$mail_was" ]; then
      # A newer mail server: it is stopped while its data is copied and its
      # settings are set, once, and the sender tries again.
      echo "  the mail server went from Stalwart $mail_was to $(mail_version); it did not answer at: ${no:-never}"
      check "mail was away in one stretch only, and answered before and after it ($yes times)" test "$(grep '^mail' "$DIR/answers" | cut -d' ' -f2 | uniq | paste -sd ' ' -)" = "yes no yes"
      check "the older mail server's program and data are kept, and the update is finished" test -x "$INSTALLED/stalwart.previous" -a -d /var/lib/stalwart.before-upgrade -a ! -e "$INSTALLED/stalwart.upgrading"
    elif [ "$name" = mail ] && [ -n "$no" ] && grep -q "the mail server's settings set for" "$DIR/update.log"; then
      # The same mail server with new settings (0.9.8 lets Sifruno manage the
      # queue): it is stopped once while they are set.
      echo "  the mail server got new settings; it did not answer at: $no"
      check "mail was away in one stretch only, and answered before and after it ($yes times)" test "$(grep '^mail' "$DIR/answers" | cut -d' ' -f2 | uniq | paste -sd ' ' -)" = "yes no yes"
    else
      check "$name answered each time meanwhile ($yes times${no:+; not at $no})" test "$yes" -gt 0 -a -z "$no"
    fi
  done
  if [ "$(pids)" = "$before" ]; then echo "  PowerDNS and Stalwart ran on, not restarted"; else echo "  PowerDNS or Stalwart was restarted"; fi
  check "the server is still set up with DNS, email and containers" test "$(cat /etc/sifruno/install-options)" = "$options"
fi

echo
echo "## 4. Everything is still there"
phase after
[ -d "$TO" ] || phase updated "$TO"
kept="$(find "$STORE" -mindepth 1 -maxdepth 1 -name '2*' -printf '%f\n' | sort | tail -1)"
check "the old release is kept for going back" test -d "$STORE/${kept:-none}/bin"

echo
echo "## 5. Back to the old release, and forward again"
"$INSTALLED/bin/sifruno-rollback" "$kept" >"$DIR/back.log" 2>&1
check "sifruno-rollback ends well" test $? -eq 0
tail -3 "$DIR/back.log" | sed 's/^/  /'
check "the installed release is the old one: $OLD" test "$(version)" = "$OLD"
serving
[ -z "$SERVICES" ] || echo "  the old release now runs with Stalwart $(mail_version)"
phase back
newer="$(find "$STORE" -mindepth 1 -maxdepth 1 -name '2*' -printf '%f\n' | sort | tail -1)"
"$INSTALLED/bin/sifruno-rollback" "$newer" >"$DIR/forward.log" 2>&1
check "sifruno-rollback ends well once more" test $? -eq 0
check "the installed release is the new one again" test "$(version)" = "$want"
serving
phase forward

# The mail server stays as it is when Sifruno goes back. What follows is
# "Going back to the older mail server" in docs/installation.md, line by line.
if [ -n "$SERVICES" ] && [ "$(mail_version)" != "$mail_was" ]; then
  echo
  echo "## 6. Back to the older mail server too, and the update once more"
  "$INSTALLED/bin/sifruno-rollback" "$kept" >"$DIR/back2.log" 2>&1
  check "sifruno-rollback ends well" test $? -eq 0
  if [ -d "$OLD_DIR" ]; then
    bash "$OLD_DIR/install.sh" "${OPTIONS[@]}" >"$DIR/refused.log" 2>&1
    refused=$?
    grep -m 1 -A 2 '^REFUSED: The mail server here is Stalwart' "$DIR/refused.log" | sed 's/^/  /'
    check "the old release's installer refuses the newer mail server" bash -c "test $refused -ne 0 && grep -q '^REFUSED: The mail server here is Stalwart' $DIR/refused.log"
    check "and leaves it running" wait_mail
  fi
  if rm -rf /var/lib/stalwart.older &&
    cp -a --reflink=auto /var/lib/stalwart.before-upgrade /var/lib/stalwart.older &&
    install -o root -g root -m 0755 "$INSTALLED/stalwart.previous" "$INSTALLED/stalwart.older" &&
    systemctl stop stalwart &&
    { test ! -e /var/lib/stalwart || mv -fT /var/lib/stalwart "/var/lib/stalwart.newer-$(date +%F-%H%M%S)"; } && sync &&
    mv -fT "$INSTALLED/stalwart.older" "$INSTALLED/stalwart" && sync &&
    mv -fT /var/lib/stalwart.older /var/lib/stalwart &&
    restorecon -R /var/lib/stalwart "$INSTALLED/stalwart" &&
    truncate -s 0 /etc/sifruno/mail/setup &&
    { systemctl reset-failed stalwart; systemctl start stalwart; }; then
    pass "the older program and its data are put back"
  else
    fail "the older program and its data are put back"
  fi
  check "the mail server runs Stalwart $mail_was again and answers" test "$(mail_version)" = "$mail_was"
  check "on its mail port" wait_mail
  serving
  phase mailback
  if [ -d "$TO" ]; then
    bash "$TO/install.sh" "${OPTIONS[@]}" >"$DIR/again.log" 2>&1
  else
    systemd-run --quiet --wait --unit=sifruno-update.service --collect -- "$INSTALLED/bin/sifruno-update" "$TO" >"$DIR/again.log" 2>&1
  fi
  check "the update ends well once more" test $? -eq 0
  check "with the newer mail server: Stalwart $(mail_version)" test "$(mail_version)" != "$mail_was"
  serving
  phase again
fi

echo
echo "## 7. What the logs say"
check "nothing was left for the broker to repair" bash -c '! journalctl -u sifruno-broker --no-pager | grep -E "sifruno broker: recovery: operation=(conflict|create|delete|web|state)"'
# shellcheck disable=SC2086 # a date and a time
denials="$(ausearch --input-logs -m AVC,USER_AVC -ts $STARTED 2>/dev/null </dev/null | grep denied | grep -E "sifruno|hostbroker${SERVICES:+|pdns|stalwart|container_t}" || true)"
# LMDB, PowerDNS's database, asks what filesystem its file is on. EL9's policy
# does not let it, and it carries on without the answer (dns.guest.sh).
known='denied  \{ getattr \} .*pdns_t.*tclass=filesystem'
[ -z "$SERVICES" ] || echo "  LMDB's question about its filesystem, denied and harmless: $(grep -cE "$known" <<<"$denials")"
denials="$(grep -vE "$known" <<<"$denials" || true)"
[ -z "$denials" ] || printf '%s\n' "$denials" | head -5 | sed 's/^/  /'
check "SELinux denied Sifruno's programs nothing" test -z "$denials"
echo
if [ "$fails" -eq 0 ]; then echo "All checks passed."; else echo "$fails check(s) failed."; fi
[ "$fails" -eq 0 ]
