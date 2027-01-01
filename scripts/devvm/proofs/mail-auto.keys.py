#!/usr/bin/env python3
"""What the broker's two keys for the mail server open, asked of the real
server, for mail-auto.guest.sh. Runs as root in the dev VM.

mail-auto.keys.py limits ADDRESS PASSWORD_FILE
    Every way into the mailbox ADDRESS that the second key (settings.key) must
    not have, and that the first key (api.key) still cannot read or set an
    automatic reply. PASSWORD_FILE holds the mailbox's own password: with it
    the mailbox names one of its own messages, for the download that is tried.
mail-auto.keys.py end-reply ADDRESS
    Moves the mailbox's automatic reply, a day long, to yesterday, as the
    second key may: no day passes in a proof.
mail-auto.keys.py own-script ADDRESS PASSWORD_FILE
    The mailbox makes a Sieve script of its own and makes it the active one.
    Ends with 3 when the mail server lets it make none.
mail-auto.keys.py scripts ADDRESS PASSWORD_FILE
    The mailbox's scripts, each with "active" or "off".
mail-auto.keys.py dead KEY_FILE
    The server takes this key no more.
mail-auto.keys.py exchange-on SETUP
    Turns Exchange on in the mail server's settings, as someone with its admin
    page might. The server must be stopped, and this run in a network of its
    own. SETUP is the installer's stalwart-setup.py, which turns it off again.

Prints PASS or FAIL for each check, and with "  note" what the server answered
where the answer is only written down. Never prints a key or a password. Each
change that is tried would do no harm if it were made, and is then a FAIL.
"""
import argparse
import base64
import http.client
import imaplib
import importlib.util
import json
import smtplib
import socket
import ssl
import subprocess
import sys
import tempfile
import time
import urllib.parse

SECRETS = "/etc/sifruno/mail"
NAME, PORT = "stalwart.sifruno.internal", 18054
SETTINGS_ACCOUNT = "sifruno-settings@panel.sifruno.internal"
USING = ["urn:ietf:params:jmap:core", "urn:stalwart:jmap"] + [
    "urn:ietf:params:jmap:" + name for name in ("mail", "submission", "vacationresponse", "sieve", "contacts", "calendars")]
ALL = {"ids": None}
fails = 0


def check(what, ok, said=""):
    global fails
    fails += not ok
    print(("PASS  " if ok else "FAIL  ") + what + (f" ({said})" if said and not ok else ""))


def secret(path):
    with open(path, encoding="utf-8") as f:
        return f.read().strip()


def bearer(name):
    return "Bearer " + secret(f"{SECRETS}/{name}")


def request(method, path, authorization=None, body=None, headers=None, certificate=True, source=None):
    """One request to the management port, as the broker makes it: the status,
    the body, and where the answer sends a browser on to."""
    context = ssl.create_default_context(cafile=f"{SECRETS}/ca.pem")
    if certificate:
        context.load_cert_chain(f"{SECRETS}/client.pem", f"{SECRETS}/client.key")
    raw = socket.create_connection(("127.0.0.1", PORT), 30, source_address=(source, 0) if source else None)
    connection = http.client.HTTPConnection("127.0.0.1", PORT, timeout=60)
    try:
        connection.sock = context.wrap_socket(raw, server_hostname=NAME)
        connection.request(method, path, body, {**(headers or {}), **({"Authorization": authorization} if authorization else {})})
        answer = connection.getresponse()
        return answer.status, answer.read().decode("utf-8", "replace"), answer.getheader("Location")
    finally:
        connection.close()
        raw.close()


def ask(*args, **options):
    """A request's status and body."""
    return request(*args, **options)[:2]


def jmap(authorization, method, arguments):
    """The method's own answer, or ("error", its type), or ("http", status)."""
    status, body = ask("POST", "/jmap/", authorization, json.dumps({"using": USING, "methodCalls": [[method, arguments, "c"]]}),
                       {"Content-Type": "application/json"})
    if status != 200:
        return "http", status
    name, answer = json.loads(body)["methodResponses"][0][:2]
    return ("error", answer.get("type")) if name == "error" else (name, answer)


def refusal(answer):
    """Why the server refused all of it; empty when it did any of it."""
    name, said = answer
    if name == "http":
        return f"HTTP {said}" if said in (401, 403) else ""
    if name == "error":
        return said or ""
    if name.endswith("/set") and not any(said.get(k) for k in ("created", "updated", "destroyed")):
        kinds = {why.get("type") for k in ("notCreated", "notUpdated", "notDestroyed") for why in (said.get(k) or {}).values()}
        return " ".join(sorted(str(k) for k in kinds))
    return ""


def account_of(address):
    """The mailbox's account, as the broker finds it: with the first key."""
    name, domain = address.split("@")
    key = bearer("api.key")
    domains = [d["id"] for d in jmap(key, "x:Domain/get", ALL)[1]["list"] if d["name"] == domain]
    ids = jmap(key, "x:Account/query", {"filter": {"domainId": domains[0]}})[1]["ids"]
    return next(a["id"] for a in jmap(key, "x:Account/get", {"ids": ids})[1]["list"] if a["name"] == name)


def sign_in_refused(what, step):
    """A sign-in that must be refused, by the server's own word."""
    try:
        step()
        check(what, False, "it was accepted")
    except (imaplib.IMAP4.error, smtplib.SMTPAuthenticationError) as e:
        print(f"  note  {type(e).__name__}: {str(e)[:120]}")
        check(what, True)
    except (OSError, smtplib.SMTPException) as e:
        check(what, False, f"not asked: {type(e).__name__}: {e}")


def listed(text, *words):
    return [w for w in words if w in text]


def limits(address, password_file):
    settings, first = bearer("settings.key"), bearer("api.key")
    refuses = (401, 403)
    box = account_of(address)
    own = "Basic " + base64.b64encode(f"{address}:{secret(password_file)}".encode()).decode()
    reply = {"accountId": box, "ids": ["singleton"]}

    print("# The second key's own work")
    check("with the second key the mailbox's automatic reply is read", jmap(settings, "VacationResponse/get", reply)[0] == "VacationResponse/get")
    try:
        status, _ = ask("GET", "/jmap/session", settings, certificate=False)
        check("without the client certificate it reaches nothing", False, f"HTTP {status}")
    except (OSError, http.client.HTTPException):
        check("without the client certificate it reaches nothing", True)
    status, _ = ask("GET", "/jmap/session", settings)
    check("with it, it is signed in", status == 200, f"HTTP {status}")
    status, _ = ask("GET", "/jmap/session", settings, source="127.0.9.77")
    check("but not from another address of this machine", status in refuses, f"HTTP {status}")

    print("# Mail, folders, sending, scripts, contacts and calendars of the mailbox")
    at = {"accountId": box}
    for what, method, arguments in (
        ("list its messages", "Email/query", {}),
        ("read a message", "Email/get", {"ids": ["a"]}),
        ("read a conversation", "Thread/get", {"ids": ["a"]}),
        ("list its folders", "Mailbox/get", ALL),
        ("search its folders", "Mailbox/query", {}),
        ("put a message in it", "Email/set", {"create": {"n": {"mailboxIds": {"a": True}, "subject": "proof"}}}),
        ("delete a message", "Email/set", {"destroy": ["a"]}),
        ("delete a folder", "Mailbox/set", {"destroy": ["a"]}),
        ("send mail as it", "EmailSubmission/set", {"create": {"n": {"emailId": "a", "identityId": "a"}}}),
        ("see what it sent", "EmailSubmission/get", ALL),
        ("read its names as a sender", "Identity/get", ALL),
        ("read its Sieve scripts", "SieveScript/get", ALL),
        ("delete a Sieve script", "SieveScript/set", {"destroy": ["a"]}),
        ("read its address books", "AddressBook/get", ALL),
        ("read its calendars", "Calendar/get", ALL),
    ):
        why = refusal(jmap(settings, method, {**at, **arguments}))
        check(f"it cannot {what}: {method}", why in ("forbidden", "HTTP 403"), why or "it was done")

    print("# Accounts, credentials, roles, domains and settings")
    for what, method, arguments in (
        ("list accounts", "x:Account/get", ALL),
        ("change the mailbox's account", "x:Account/set", {"update": {box: {"description": "proof"}}}),
        ("read the mailbox's app passwords", "x:AppPassword/get", {**at, **ALL}),
        ("make one", "x:AppPassword/set", {**at, "create": {"n": {"description": "proof"}}}),
        ("read its API keys", "x:ApiKey/get", {**at, **ALL}),
        ("make one", "x:ApiKey/set", {**at, "create": {"n": {"description": "proof", "permissions": {"@type": "Inherit"}}}}),
        ("list roles", "x:Role/get", ALL),
        ("make a role", "x:Role/set", {"create": {"n": {"description": "proof"}}}),
        ("list domains", "x:Domain/get", ALL),
        ("make a domain", "x:Domain/set", {"create": {"n": {"name": "made-by-the-second-key.proof.test"}}}),
        ("see the mail that waits", "x:QueuedMessage/get", ALL),
        ("read the server's settings", "x:SystemSettings/get", {"ids": ["singleton"]}),
        ("turn Exchange on", "x:Exchange/set", {"update": {"singleton": {"enable": True}}}),
    ):
        answer = jmap(settings, method, arguments)
        why = refusal(answer)
        check(f"it cannot {what}: {method}", why in ("forbidden", "HTTP 403"), why or "it was done")
        if method == "x:Exchange/set" and not why:
            jmap(settings, method, {"update": {"singleton": {"enable": False}}})
    for path in ("/api/token/delivery", "/api/token/tracing", "/api/token/metrics", "/scim/v2/Users"):
        status, _ = ask("GET", path, settings)
        check(f"the management API refuses it: {path}", status in (*refuses, 404), f"HTTP {status}")

    print("# Exchange, which only a setting closes")
    soap = f"""<?xml version="1.0" encoding="utf-8"?>
<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/" xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types" xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages">
<soap:Header><t:RequestServerVersion Version="Exchange2013"/><t:ExchangeImpersonation><t:ConnectingSID><t:PrimarySmtpAddress>{address}</t:PrimarySmtpAddress></t:ConnectingSID></t:ExchangeImpersonation></soap:Header>
<soap:Body><m:GetFolder><m:FolderShape><t:BaseShape>AllProperties</t:BaseShape></m:FolderShape><m:FolderIds><t:DistinguishedFolderId Id="inbox"/></m:FolderIds></m:GetFolder></soap:Body>
</soap:Envelope>"""
    status, body = ask("POST", "/EWS/Exchange.asmx", settings, soap, {"Content-Type": "text/xml; charset=utf-8"})
    check("as the mailbox it cannot open the inbox over EWS: there is no such page", status == 404 and "Success" not in body, f"HTTP {status}")
    for path, query in (("/Microsoft-Server-ActiveSync", "?Cmd=FolderSync"), ("/mapi/emsmdb", "")):
        status, _, to = request("POST", path + query, settings, "")
        # A path of one part that it does not know, Stalwart sends on to the
        # same with a "/" after it. With Exchange on, both answer themselves.
        check(f"nor is there {path}", status == 404 or status == 302 and path.count("/") == 1 and to == path + "/", f"HTTP {status}, {to}")

    print("# Stored files by their id, and WebDAV")
    made_up = "/jmap/download/%s/%s/x?accept=text/plain"
    status, _ = ask("GET", made_up % (box, "cq7xsfqhqsv3ij0p2mx7l2dckwjjdcnrgk8ajqtqyd5rmkbaaaaae"), settings)
    print(f"  note  a made-up id of a stored file: HTTP {status}")
    check("a made-up id gives nothing", status != 200, f"HTTP {status}")
    try:
        name, found = jmap(own, "Email/query", {**at, "limit": 1})
        message = jmap(own, "Email/get", {**at, "ids": found["ids"], "properties": ["blobId"]})[1]["list"][0]["blobId"]
    except (KeyError, IndexError, TypeError) as e:
        check("the mailbox itself names one of its messages", False, type(e).__name__)
    else:
        check("the mailbox itself names one of its messages", True)
        status, body = ask("GET", made_up % (box, urllib.parse.quote(message, safe="")), settings)
        print(f"  note  that message, by the id only its owner is told: HTTP {status}, {len(body)} characters"
              f"{', the message itself' if 'Received:' in body else ''}")
    status, _ = ask("POST", f"/jmap/upload/{box}", settings, "proof", {"Content-Type": "text/plain"})
    print(f"  note  a file for upload put into the mailbox's account: HTTP {status}")
    find = {"Content-Type": "application/xml", "Depth": "0"}
    wanted = '<propfind xmlns="DAV:"><prop><displayname/><resourcetype/><C:calendar-user-address-set xmlns:C="urn:ietf:params:xml:ns:caldav"/></prop></propfind>'
    there = urllib.parse.quote(address, safe="")
    status, body = ask("PROPFIND", f"/dav/pal/{there}/", settings, wanted, find)
    print(f"  note  the mailbox's principal: HTTP {status}, it says {', '.join(listed(body, 'displayname', 'resourcetype', address)) or 'nothing'}")
    status, body = ask("PROPFIND", "/dav/pal/", settings, wanted, {**find, "Depth": "1"})
    check("it cannot list the principals", address not in body, f"HTTP {status}")
    for kind in ("cal", "card", "file"):
        status, body = ask("PROPFIND", f"/dav/{kind}/{there}/", settings, '<propfind xmlns="DAV:"><allprop/></propfind>', {**find, "Depth": "1"})
        check(f"nor look into /dav/{kind}/ of the mailbox", status in (*refuses, 404), f"HTTP {status}")

    print("# Mail programs")
    plain = ssl.create_default_context()
    plain.check_hostname, plain.verify_mode = False, ssl.CERT_NONE
    word = secret(f"{SECRETS}/settings.key")

    def imap(user):
        box = imaplib.IMAP4_SSL("127.0.0.1", 993, ssl_context=plain, timeout=60)
        box.login(user, word)

    def token(user):
        box = imaplib.IMAP4_SSL("127.0.0.1", 993, ssl_context=plain, timeout=60)
        box.authenticate("OAUTHBEARER", lambda _: f"n,a={user},\x01auth=Bearer {word}\x01\x01".encode())

    def smtp(user):
        with smtplib.SMTP_SSL("127.0.0.1", 465, timeout=60, context=plain) as s:
            s.login(user, word)

    for user, who in ((SETTINGS_ACCOUNT, "its own account"), (f"{address}%{SETTINGS_ACCOUNT}", "the mailbox%master form"), (address, "the mailbox")):
        sign_in_refused(f"IMAP refuses the key for {who}", lambda: imap(user))
        sign_in_refused(f"and as a token for {who}", lambda: token(user))
        sign_in_refused(f"SMTP refuses it for {who}", lambda: smtp(user))
    for port, what in ((110, "POP3"), (995, "POP3"), (4190, "ManageSieve")):
        try:
            socket.create_connection(("127.0.0.1", port), 5).close()
            check(f"no {what} on port {port}", False, "something listens there")
        except OSError:
            check(f"no {what} on port {port}", True)

    print("# The first key")
    check("with the first key the mailboxes are listed", jmap(first, "x:Account/get", {"ids": [box]})[0] == "x:Account/get")
    # Another account's own things do not exist for a key that may not act for it.
    own_things = ("forbidden", "accountNotFound", "accountNotSupportedByMethod", "HTTP 403")
    for what, method, arguments in (
        ("read the mailbox's automatic reply", "VacationResponse/get", reply),
        ("set it", "VacationResponse/set", {**at, "update": {"singleton": {"isEnabled": True, "textBody": "proof"}}}),
        ("read its senders", "x:SafeSender/get", {**at, **ALL}),
        ("set them", "x:BlockedSender/set", {**at, "create": {"n": {"address": "proof@example.org"}}}),
        ("read its rules", "x:MailRule/get", {**at, **ALL}),
    ):
        why = refusal(jmap(first, method, arguments))
        check(f"it cannot {what}: {method}", why in own_things, why or "it was done")
    check("and after all this the second key still does its work", jmap(settings, "VacationResponse/get", reply)[0] == "VacationResponse/get")


def end_reply(address):
    box = account_of(address)
    today = time.localtime()
    first, end = (time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(time.mktime((today.tm_year, today.tm_mon, day, 0, 0, 0, 0, 0, -1)) - less))
                  for day, less in ((today.tm_mday - 1, 0), (today.tm_mday, 1)))
    name, said = jmap(bearer("settings.key"), "VacationResponse/set", {"accountId": box, "update": {"singleton": {"fromDate": first, "toDate": end}}})
    check(f"the reply was for yesterday, {first} to {end}", name == "VacationResponse/set" and "singleton" in (said.get("updated") or {}), json.dumps([name, said])[:300])


def scripts_of(address, password_file):
    box = account_of(address)
    own = "Basic " + base64.b64encode(f"{address}:{secret(password_file)}".encode()).decode()
    return box, own


def own_script(address, password_file):
    box, own = scripts_of(address, password_file)
    status, body = ask("POST", f"/jmap/upload/{box}", own, "# the mailbox's own\r\nkeep;\r\n", {"Content-Type": "application/sieve"})
    if status == 403:
        print("  note  the mail server lets the mailbox upload nothing")
        sys.exit(3)
    check("the mailbox uploads a Sieve script of its own", status == 200, f"HTTP {status}")
    answer = jmap(own, "SieveScript/set", {"accountId": box, "create": {"n": {"name": "mine", "blobId": json.loads(body)["blobId"]}}, "onSuccessActivateScript": "#n"})
    if refusal(answer) == "forbidden":
        print("  note  the mail server lets the mailbox make no Sieve script of its own")
        sys.exit(3)
    check("and makes it the active one", bool(answer[1].get("created")) if isinstance(answer[1], dict) else False, json.dumps(answer)[:300])


def scripts(address, password_file):
    box, own = scripts_of(address, password_file)
    for script in jmap(own, "SieveScript/get", {"accountId": box, **ALL})[1]["list"]:
        print(script.get("name"), "active" if script.get("isActive") else "off", sep="\t")


def dead(key_file):
    status, _ = ask("GET", "/jmap/session", "Bearer " + secret(key_file))
    check("the key that was there before opens nothing any more", status == 401, f"HTTP {status}")


def exchange_on(setup_file):
    spec = importlib.util.spec_from_file_location("stalwart_setup", setup_file)
    setup = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(setup)
    if not setup.namespace_is_private():
        sys.exit("not in a network of its own (unshare --net)")
    subprocess.run(["/usr/sbin/ip", "link", "set", "lo", "up"], check=True)
    options = argparse.Namespace(binary="/usr/local/lib/sifruno/stalwart", config="/etc/stalwart/config.json", user="stalwart")
    with tempfile.TemporaryFile("w+") as log, setup.Server(options, log, recovery=True) as server:
        server.jmap().update("Exchange", "singleton", {"enable": True})
        check("someone turns Exchange on in the mail server", server.jmap().one("Exchange").get("enable") is True)


commands = {"dead": dead, "exchange-on": exchange_on, "limits": limits, "end-reply": end_reply, "own-script": own_script, "scripts": scripts}
if len(sys.argv) < 3 or sys.argv[1] not in commands:
    sys.exit(__doc__)
commands[sys.argv[1]](*sys.argv[2:])
sys.exit(fails > 0)
