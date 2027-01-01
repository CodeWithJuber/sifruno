#!/usr/bin/python3 -I
"""Sets up and checks Sifruno's mail server, Stalwart, for install.sh --email.

  setup   Brings Stalwart's settings to the ones below and makes the
          broker's two API keys. install.sh runs it as root, with the service
          stopped, inside a network namespace of its own (unshare --net).
  check   Asks the running service, as the broker does, whether its
          management port takes the saved keys and refuses a caller without
          the client certificate, and whether Exchange is off.

Stalwart keeps its settings in its database, and only an administrator may
change them. Its one way in without an administrator account is the recovery
mode: a start with an administrator named in the environment. That
administrator bypasses everything, and Stalwart honours the same variable in
a normal start too, so it exists here only: in a namespace whose loopback no
other process can reach, with a random password that is neither printed nor
put on a command line, and gone when the server stops. The service's own unit
never has the variable.

Stalwart makes its built-in roles, the web interface's entry and the spam
rules at its first normal start, so setup takes two rounds: settings, a normal
start (without the administrator, still inside the namespace), then the rest.
Every step looks at what is there and changes only what differs, so a round
that was interrupted is finished by the next run. It deletes no domain, no
mailbox and no message.

Python's standard library only: AlmaLinux 9 has /usr/bin/python3 in every
install that has dnf.
"""

import argparse
import base64
import http.client
import ipaddress
import json
import os
import re
import secrets
import signal
import socket
import ssl
import subprocess
import sys
import tempfile
import time

PANEL_DOMAIN = "panel.sifruno.internal"
MANAGEMENT_NAME = "stalwart.sifruno.internal"
MANAGEMENT_PORT = 18054
ACCOUNT = "sifruno-broker"
ROLE = "Sifruno panel"
KEY_DESCRIPTION = "sifruno broker"
THROTTLE = "Sifruno: messages an hour from one sending domain"
FORWARDED = "Sifruno: messages an hour from outside passed on to one receiving domain"
FLOOD = "Sifruno: messages an hour from one server outside to one address"
TAGGED = "Sifruno: messages an hour from one server outside to the +word addresses of one domain"
RECOVERY_PORT = 18099
SECOND = 1000
HOUR = 3600 * SECOND
DAY = 24 * HOUR

# What the broker's role adds to the built-in User role. Stalwart lets a
# caller give an account only permissions the caller holds itself, which is
# why it needs User's. ActionCreate with ReloadTlsCertificates lets it load
# a renewed certificate and run no other action.
#
# Needs human review: the four QueuedMessage rights are for the mail queue
# (internal/hostaccounts/mailqueue_linux.go), to list what waits to leave the
# server, try it again and remove it. In Stalwart 1.4.0 "Get" has a second
# effect: it also opens a waiting message's stored text to whoever knows its
# blob id (jmap/src/blob/download.rs:347), and the same right tells that id
# when it is asked for. So the limit is the broker's: it asks for the
# envelope's fields by name, never for blobId, and has no download. Stalwart
# has no narrower right for a list without the text.
BROKER_PERMISSIONS = (
    ["sysDomain" + v for v in ("Get", "Query", "Create", "Update", "Destroy")]
    + ["sysAccount" + v for v in ("Get", "Query", "Create", "Update", "Destroy")]
    + ["sysMailingList" + v for v in ("Get", "Query", "Create", "Update", "Destroy")]
    + ["sysDkimSignature" + v for v in ("Get", "Query", "Destroy")]
    + ["sysQueuedMessage" + v for v in ("Get", "Query", "Update", "Destroy")]
    + ["sysActionCreate", "actionReloadTlsCertificates"]
)

# The second account, for one thing: a mailbox's automatic reply, its lists of
# senders and its mail rules (internal/hostaccounts/mailsettings_linux.go).
# Stalwart lets an account change these of another one only when it may
# impersonate it. That right is not in the role above, and no other right of
# that role is here.
#
# Needs human review. These are all its rights, and not User's. Each stands
# with the line of Stalwart 1.4.0's source that asks for it (crates/...).
#
# What the key can do with them, from this server and with the broker's client
# certificate only:
#   - read and change every mailbox's reply, senders and rules. A rule can
#     throw mail away, move it, or answer it. It cannot pass mail on: that
#     asks for a right to Sieve scripts too, which is left out on purpose.
#   - put a file for upload into any account (http/src/request.rs:289), and
#     fetch a stored one whose full id it knows (jmap/src/blob/download.rs:334);
#     no method here tells it the id of a message.
#   - read a mailbox's name and addresses from its WebDAV principal
#     (dav/src/common/propfind/request.rs:69), which asks for no right.
# It cannot list or read mail or folders, send, sign in to IMAP, POP3, SMTP or
# ManageSieve, or see or change accounts, roles, keys, domains or settings:
# each of those asks for a right that is not here.
#
# WHAT THIS KEY COULD DO IF EXCHANGE WERE ON: everything a mailbox's owner
# can, in every mailbox. Exchange's impersonation asks for "impersonate" alone
# and then works with the mailbox's own rights
# (exchange/src/ews/impersonation.rs:65 and 83). No right left out of this
# role stops that. Stalwart has Exchange off unless it is turned on, and
# keep_exchange_off() below keeps it so. Do not turn it on while this role
# exists.
SETTINGS_ACCOUNT = "sifruno-settings"
SETTINGS_ROLE = "Sifruno mailbox settings"
SETTINGS_KEY_DESCRIPTION = "sifruno mailbox settings"
SETTINGS_PERMISSIONS = (
    "authenticate",                # common/src/auth/authentication.rs:76
    "impersonate",                 # common/src/auth/access_token.rs:656, for jmap/src/api/access.rs:105 and 108
    "jmapVacationResponseGet",     # jmap/src/api/auth.rs:65
    "jmapVacationResponseUpdate",  # jmap/src/api/auth.rs:133
    "sysSafeSenderGet",            # registry/src/schema/properties_impl.rs:8436
    "sysSafeSenderCreate",         # registry/src/schema/properties_impl.rs:8742
    "sysSafeSenderDestroy",        # registry/src/schema/properties_impl.rs:9136
    "sysBlockedSenderGet",         # registry/src/schema/properties_impl.rs:8330
    "sysBlockedSenderCreate",      # registry/src/schema/properties_impl.rs:8636
    "sysBlockedSenderDestroy",     # registry/src/schema/properties_impl.rs:9030
    "sysMailRuleGet",              # registry/src/schema/properties_impl.rs:8379
    "sysMailRuleCreate",           # registry/src/schema/properties_impl.rs:8685
    "sysMailRuleDestroy",          # registry/src/schema/properties_impl.rs:9079
)


class SetupError(Exception):
    pass


class KeyRefused(SetupError):
    pass


class Forbidden(SetupError):
    pass


class ExchangeOn(SetupError):
    pass


def expression(value):
    return {"match": {}, "else": value}


def listeners(tls):
    """The five ports, IPv4 only like the websites. No POP3, no ManageSieve
    and no public web port."""
    return {
        "smtp": {"protocol": "smtp", "bind": {"0.0.0.0:25": True}, "implicitTls": False},
        "submissions": {"protocol": "smtp", "bind": {"0.0.0.0:465": True}, "implicitTls": True},
        "submission": {"protocol": "smtp", "bind": {"0.0.0.0:587": True}, "implicitTls": False},
        "imaps": {"protocol": "imap", "bind": {"0.0.0.0:993": True}, "implicitTls": True},
        "management": {
            "protocol": "http",
            "bind": {"127.0.0.1:%d" % MANAGEMENT_PORT: True},
            "useTls": True,
            "implicitTls": True,
            "tlsClientAuth": {"@type": "Required", "caCertificates": file_value(tls, "ca.pem")},
        },
    }


def singletons(options):
    """The settings that are there from the start: object -> wanted fields."""
    never, off = expression("disable"), expression("false")
    return {
        # Bans last for ever unless a period is set. A mistyped password in a
        # phone locks its whole office out for an hour at most; a scanner is
        # kept out for a day. A new Stalwart shuts a server out after 35
        # unknown addresses a day: a newsletter service that writes to all
        # websites here names more, and would lose its mail to every one.
        "Security": {
            "abuseBanRate": {"count": 200, "period": HOUR},
            "authBanPeriod": HOUR,
            "abuseBanPeriod": HOUR,
            "loiterBanPeriod": DAY,
            "scanBanPeriod": DAY,
        },
        # Reports to other servers would leave from an address nobody signs
        # for, and their refusals count against this server. Bounces are not
        # reports; they name the mail host.
        "ReportSettings": {"outboundReportDomain": options.mail_host},
        "DmarcReportSettings": {"aggregateSendFrequency": never, "failureSendFrequency": off},
        "TlsReportSettings": {"sendFrequency": never},
        "SpfReportSettings": {"sendFrequency": off},
        "DkimReportSettings": {"sendFrequency": off},
        # Country and network tables: four files a day from GitHub, held in
        # memory, that nothing here uses.
        "Asn": {"@type": "Disabled"},
        # Stalwart answers EXPN to whoever signed in: any mailbox on the
        # server could read where any website's forwarders send their mail.
        "MtaExtensions": {"expn": off},
        # Ten a connection is what a new Stalwart takes. The eleventh of a
        # website's newsletter failed, and other servers had to come back. The
        # limits per hour below are what stops a flood.
        "MtaStageData": {"maxMessages": expression("1000")},
        # A digest of every message would go to a public server.
        "SpamPyzor": {"enable": False},
        # Stalwart copies its database itself, while it runs. It never
        # removes a copy: the stalwart-backups timer keeps the number down.
        "DataRetention": {
            "backupTarget": {"@type": "FileSystem", "path": options.backups},
            "backupSchedule": {"@type": "Daily", "hour": 3, "minute": 0},
            "backupVerify": "size",
        },
    }


def file_value(tls, name):
    return {"@type": "File", "filePath": os.path.join(tls, name)}


def differs(want, have):
    """Whether a wanted value is not what Stalwart holds. Stalwart adds its
    defaults to nested objects, so only the wanted fields count, except in
    its sets ({"value": true}), which must be equal."""
    if isinstance(want, dict):
        if not isinstance(have, dict):
            return True
        if not want or all(v is True for v in want.values()):
            return {k for k, v in have.items() if v} != set(want)
        return any(differs(v, have.get(k)) for k, v in want.items())
    return want != have


class Jmap:
    """Calls to Stalwart's management API. It answers HTTP 200 to a refused
    change too, so every answer is looked at."""

    def __init__(self, connect, authorization):
        self.connect, self.authorization = connect, authorization

    def call(self, method, arguments):
        connection = self.connect()
        try:
            connection.request(
                "POST",
                "/jmap/",
                json.dumps({
                    "using": ["urn:ietf:params:jmap:core", "urn:stalwart:jmap"],
                    "methodCalls": [["x:" + method, arguments, "c"]],
                }),
                {"Content-Type": "application/json", "Authorization": self.authorization},
            )
            answer = connection.getresponse()
            body = answer.read()
        finally:
            connection.close()
        if answer.status == 401:
            raise KeyRefused("Stalwart refused the sign-in for %s" % method)
        if answer.status != 200:
            raise SetupError("Stalwart answered HTTP %d to %s" % (answer.status, method))
        responses = json.loads(body).get("methodResponses") or []
        if len(responses) != 1 or responses[0][0] != "x:" + method:
            kind = SetupError
            if len(responses) == 1 and responses[0][0] == "error" and responses[0][1].get("type") == "forbidden":
                kind = Forbidden
            raise kind("Stalwart refused %s: %s" % (method, json.dumps(responses)[:600]))
        result = responses[0][1]
        for refused in ("notCreated", "notUpdated", "notDestroyed"):
            if result.get(refused):
                raise SetupError("Stalwart refused %s: %s" % (method, json.dumps(result[refused])[:600]))
        return result

    def all(self, kind, **more):
        return self.call(kind + "/get", dict(more, ids=None)).get("list") or []

    def one(self, kind):
        found = self.call(kind + "/get", {"ids": ["singleton"]}).get("list") or []
        if not found:
            raise SetupError("Stalwart has no %s settings" % kind)
        return found[0]

    def create(self, kind, value, **more):
        made = self.call(kind + "/set", dict(more, create={"n": value})).get("created") or {}
        if "id" not in (made.get("n") or {}):
            raise SetupError("Stalwart did not say that it made the %s" % kind)
        return made["n"]

    def update(self, kind, ident, fields):
        done = self.call(kind + "/set", {"update": {ident: fields}}).get("updated") or {}
        if ident not in done:
            raise SetupError("Stalwart did not say that it changed the %s" % kind)

    def destroy(self, kind, idents, **more):
        if idents:
            done = self.call(kind + "/set", dict(more, destroy=idents)).get("destroyed") or []
            if set(done) != set(idents):
                raise SetupError("Stalwart did not say that it removed the %s" % kind)


def bring(jmap, kind, have, want):
    """Changes the fields of an object that differ; answers whether any did."""
    fields = {k: v for k, v in want.items() if differs(v, have.get(k))}
    if fields:
        # A field with variants is replaced whole.
        if "@type" in fields:
            fields = dict(want)
        jmap.update(kind, have["id"], fields)
    return bool(fields)


# What can hold up mail on a new Stalwart 1.3.2 and 1.4.0, read from a fresh
# server of each. This is one address with many websites behind it; Stalwart's
# numbers suit a server for one organisation.
#
# Changed, for the reason that stands with each:
#   25 messages an hour from one sender's domain to one address: off
#   5 connections a second from one address: not for this server's own
#   the bans below: never for this server's own address
#   35 unknown addresses a day, then shut out: 200 an hour
#   10 messages a connection: 1,000
#   100,000 messages or 10 GiB in the queue: with a share for each website
#     and each address
#   50 messages leaving at a time: 500
#
# Kept, since no ordinary mail is lost or held up for long by them:
#   5 connections a second from one server outside: it comes back by itself
#   100 recipients a message: a mail server sends the rest in a second one, a
#     mail program says so
#   5 unknown addresses and 3 wrong passwords a connection, 5 seconds each
#   100 wrong passwords a day from one address, then shut out for an hour: an
#     office whose phone keeps an old password cannot reach its mailboxes for
#     that long; mail from elsewhere goes on
#   30 unreadable commands or 150 connections of over ten minutes a day, then
#     shut out for a day: no mail server does either
#   10 minutes and 250 MB a connection, 5 minutes of silence, 100 MB a message
#     and 75 MB for a mailbox, 50 servers on the way (a loop)
#   25 messages at a time into the mailboxes here, 16 bounces, 8 reports: a
#     silent server holds up other bounces at most
#   16 IMAP connections and 2,000 requests a minute for one mailbox, 8,192
#     connections in all; the limits for HTTP, which only the broker uses
# There is no limit on mail that leaves and no greylisting until one is set.
#
# Stalwart makes its own limits at its first normal start, and only for a kind
# that has none yet. Those that count here are therefore set by name below, so
# that a new server and one set up long ago have the same.

# A new Stalwart takes 25 messages an hour from one sender's domain to one
# address, on every port and over all sending servers together. That is
# ordinary mail: Gmail's to a busy mailbox, a contact form's to the website's
# owner. All bounces count as one domain, and an address that is only named
# counts too, so anyone could keep a provider's mail from a mailbox.
PER_SENDER = "Sender address to recipient throttle"
# Every website here sends its mail from the server's own address, which
# Stalwart takes for one sender outside. It would close all but five
# connections a second to it, and would shut the address out for an hour once
# one website had written to 36 addresses that do not exist, or had tried 100
# wrong passwords. The mail of all the others would stop with it. The bans
# protected no password from a website here: loopback never gets one.
PER_SECOND = "Sender IP throttle"
OWN_ADDRESS = "Sifruno: this server's own address"
# All websites share one queue: 100,000 messages or 10 GiB. Once it is full,
# Stalwart refuses everyone's mail, also mail that comes in, and a message
# can wait three days. So one website has a fifth of it, about what leaves in
# those days at 300 an hour, and one address a tenth of its size: mail for a
# full mailbox waits in it as well. The rcpt in the first match is needed:
# Stalwart 1.3.2 and 1.4.0 pass a rule over that has a sender's key and names
# none.
WHOLE_QUEUE = "Global queue quota"
WEBSITE_SHARE = "Sifruno: one website's mail in the queue"
ADDRESS_SHARE = "Sifruno: mail in the queue for one address"
# 50 messages leave at a time, and one waits up to five minutes for a server
# that says nothing: 50 of those from one website held up everyone's. That
# many more than one website sends in an hour cost about 40 MB of memory.
SLOTS = 500


def shares(jmap):
    """The queue all share, and what one website or one address may take of it."""
    for description, keys, match, messages, size in (
        (WHOLE_QUEUE, (), None, 100000, 10 << 30),
        (WEBSITE_SHARE, ("senderDomain",), "source == 'authenticated' && !is_empty(rcpt)", 20000, 2 << 30),
        (ADDRESS_SHARE, ("rcpt",), "!is_empty(rcpt)", None, 1 << 30),
    ):
        want = {
            "enable": True,
            "description": description,
            "key": {key: True for key in keys},
            "messages": messages,
            "size": size,
        }
        if match:
            want["match"] = expression(match)
        present = [q for q in jmap.all("MtaQueueQuota") if q.get("description") == description]
        if present:
            bring(jmap, "MtaQueueQuota", present[0], want)
        else:
            jmap.create("MtaQueueQuota", want)
    for queue in jmap.all("MtaVirtualQueue"):
        if queue.get("name") == "remote":
            bring(jmap, "MtaVirtualQueue", queue, {"threadsPerNode": SLOTS})


def own_limits(jmap, own_ips):
    """Turns off the limit that holds up ordinary mail, and keeps this server's
    own address from being shut out."""
    for throttle in jmap.all("MtaInboundThrottle"):
        if throttle.get("description") == PER_SENDER:
            bring(jmap, "MtaInboundThrottle", throttle, {"enable": False})

    # Entries the administrator made stay, and one of ours goes with the
    # address it names.
    allowed = jmap.all("AllowedIp")
    for ip in own_ips:
        if not any(a.get("address") == ip for a in allowed):
            jmap.create("AllowedIp", {"address": ip, "reason": OWN_ADDRESS})
    jmap.destroy("AllowedIp", [a["id"] for a in allowed
                               if a.get("reason") == OWN_ADDRESS and a.get("address") not in own_ips])


def keep_exchange_off(jmap):
    """Stalwart can speak Exchange's protocols (EWS, ActiveSync, MAPI). Nothing
    here uses them, and while they are on, the key for the mailboxes' settings
    opens every mailbox (SETTINGS_PERMISSIONS says how). So they are written
    off in every run, also where nobody has set anything, and read back."""
    jmap.update("Exchange", "singleton", {"enable": False})
    if jmap.one("Exchange").get("enable") is not False:
        raise SetupError("Stalwart did not turn Exchange off. While it is on, one of the broker's keys "
                         "could open every mailbox")


def service_account(jmap, domain, name, role, key_description, key_file, new_key):
    """An account only the broker uses: its role, the account with that role
    and nothing else, no password, and one API key from this server only. A
    run that was cut off anywhere in it is finished by the next. Answers
    whether it made a key."""
    found = [r for r in jmap.all("Role") if r.get("description") == role["description"]]
    if found:
        role_id = found[0]["id"]
        have = found[0].get("enabledPermissions") or {}
        added = sorted(p for p in role["enabledPermissions"] if not have.get(p))
        if bring(jmap, "Role", found[0], role) and added:
            print("The broker's role in the mail server got: " + ", ".join(added))
    else:
        role_id = jmap.create("Role", role)["id"]

    account = {
        "roles": {"@type": "Custom", "roleIds": {role_id: True}},
        "permissions": {"@type": "Inherit"},
    }
    idents = jmap.call("Account/query", {"filter": {"domainId": domain}}).get("ids") or []
    found = [a for a in (jmap.call("Account/get", {"ids": idents}).get("list") or [] if idents else [])
             if a.get("name") == name]
    if found:
        account_id = found[0]["id"]
        bring(jmap, "Account", found[0], account)
    else:
        account_id = jmap.create("Account", dict(
            account, name=name, domainId=domain, credentials={}, **{"@type": "User"}))["id"]

    keys = [k["id"] for k in jmap.all("ApiKey", accountId=account_id)]
    if not new_key and keys and os.path.exists(key_file):
        return False
    made = jmap.create("ApiKey", {
        "description": key_description,
        "permissions": {"@type": "Inherit"},
        "allowedIps": {"127.0.0.1": True},
    }, accountId=account_id)
    if not made.get("secret"):
        raise SetupError("Stalwart gave no API key")
    write_secret(key_file, made["secret"] + "\n")
    jmap.destroy("ApiKey", keys, accountId=account_id)
    return True


def converge(jmap, options):
    """One round. Answers what is still missing: things Stalwart makes at a
    normal start."""
    missing = []

    for kind, want in singletons(options).items():
        bring(jmap, kind, jmap.one(kind), want)
    keep_exchange_off(jmap)
    own_limits(jmap, options.own_ips)
    shares(jmap)

    # The service's own log goes to the journal, not to a folder of files.
    tracers = jmap.all("Tracer")
    ours = [t for t in tracers if t.get("@type") == "Journal"][:1]
    if ours:
        bring(jmap, "Tracer", ours[0], {"enable": True, "level": "info"})
    else:
        jmap.create("Tracer", {"@type": "Journal", "enable": True, "level": "info"})
    jmap.destroy("Tracer", [t["id"] for t in tracers if t not in ours])

    # Both certificates are files. mail.pem holds the chain and the key.
    certificates = {}
    for name, chain, key in (("mgmt", "mgmt.pem", "mgmt.key"), ("mail", "mail.pem", "mail.pem")):
        want = {"certificate": file_value(options.tls, chain), "privateKey": file_value(options.tls, key)}
        found = [c for c in jmap.all("Certificate") if not differs(want, c)]
        certificates[name] = (found or [jmap.create("Certificate", want)])[0]["id"]

    # Stalwart's own domain for the panel, never a customer's: the default
    # domain cannot be deleted. Switched off, it takes no mail.
    domains = [d for d in jmap.all("Domain") if d.get("name") == PANEL_DOMAIN]
    if domains:
        domain = domains[0]["id"]
        bring(jmap, "Domain", domains[0], {"enable": False})
    else:
        manual = {"@type": "Manual"}
        domain = jmap.create("Domain", {
            "name": PANEL_DOMAIN, "enable": False, "aliases": {},
            "certificateManagement": manual, "dkimManagement": manual, "dnsManagement": manual,
        })["id"]
    bring(jmap, "SystemSettings", jmap.one("SystemSettings"), {
        "defaultHostname": options.mail_host,
        "defaultDomainId": domain,
        "defaultCertificateId": certificates["mail"],
    })

    wanted = listeners(options.tls)
    present = {}
    for listener in jmap.all("NetworkListener"):
        if listener.get("name") in wanted and listener["name"] not in present:
            present[listener["name"]] = listener
        else:
            jmap.destroy("NetworkListener", [listener["id"]])
    for name, want in wanted.items():
        if name in present:
            bring(jmap, "NetworkListener", present[name], want)
        else:
            jmap.create("NetworkListener", dict(want, name=name))

    # Mail that signed-in senders of one domain send out: 300 messages an
    # hour. Mail from outside that a forwarder sends out again has the
    # outside sender's domain, which a spammer makes up anew for each
    # message, so it is counted by the domain that receives it: 1,000 an
    # hour, for the whole server. More than that waits in the queue; nothing
    # is refused.
    #
    # In front of it, so that a flood of one forwarder does not use up those
    # 1,000 for all websites: one server outside names one address 200 times
    # an hour. Above that it is told to come back later. Stalwart cannot tell
    # a forwarder from a mailbox here, and it counts an address that is named
    # without any mail sent. Without the sending server in the key, anyone
    # could therefore hold up all mail for any mailbox. Mail for team+word@
    # reaches team@, and each word would count as an address of its own, so
    # those are counted together for a domain.
    here = ", ".join("'%s'" % ip for ip in ["127.0.0.1"] + options.own_ips)
    throttles = [
        ("MtaInboundThrottle", PER_SECOND, ("remoteIp",), "!contains([%s], remote_ip)" % here, 5, SECOND),
        ("MtaOutboundThrottle", THROTTLE, ("senderDomain",), "source == 'authenticated'", 300, HOUR),
        ("MtaOutboundThrottle", FORWARDED, ("rcptDomain",), "(source == 'unauthenticated' || source == 'dmarc_pass') && !is_local_domain(rcpt_domain)", 1000, HOUR),
        ("MtaInboundThrottle", FLOOD, ("rcpt", "remoteIp"), "local_port == 25", 200, HOUR),
        ("MtaInboundThrottle", TAGGED, ("rcptDomain", "remoteIp"), "local_port == 25 && contains(rcpt, '+')", 200, HOUR),
    ]
    for kind, description, keys, match, count, period in throttles:
        throttle = {
            "enable": True,
            "description": description,
            "key": {key: True for key in keys},
            "match": expression(match),
            "rate": {"count": count, "period": period},
        }
        present = [t for t in jmap.all(kind) if t.get("description") == description]
        if present:
            bring(jmap, kind, present[0], throttle)
        else:
            jmap.create(kind, throttle)

    # The spam filter's rules come from the release install.sh pinned and
    # checked. The import is a task of its own, which runs at a normal start.
    spam = jmap.one("SpamSettings")
    rules_url = "file://" + options.rules
    have_rules = bool(jmap.call("SpamRule/query", {"limit": 1}).get("ids"))
    tasks = [t for t in jmap.all("Task")
             if t.get("@type") == "SpamFilterMaintenance" and t.get("maintenanceType") == "updateRules"]
    waiting = [t for t in tasks if (t.get("status") or {}).get("@type") in ("Pending", "Retry")]
    if have_rules and not waiting and differs(rules_url, spam.get("spamFilterRulesUrl")):
        waiting = [jmap.create("Task", {
            "@type": "SpamFilterMaintenance",
            "maintenanceType": "updateRules",
            "status": {"@type": "Pending", "due": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())},
        })]
    bring(jmap, "SpamSettings", spam, {"enable": True, "spamFilterRulesUrl": rules_url})
    jmap.destroy("Task", [t["id"] for t in tasks if t not in waiting])
    if waiting or not have_rules:
        missing.append("the spam filter's rules")
    # The rules bring four lists, of up to 100 MB each, that Stalwart would
    # fetch from other sites all day.
    for lookup in jmap.all("HttpLookup"):
        bring(jmap, "HttpLookup", lookup, {"enable": False})

    # Stalwart makes the web interface's entry again at every start when
    # there is none, so it stays, switched off.
    for application in jmap.all("Application"):
        bring(jmap, "Application", application, {"enable": False})

    # Outgoing mail leaves over IPv4, the address DNS records name.
    routes = [r for r in jmap.all("MtaRoute") if r.get("@type") == "Mx"]
    for route in routes:
        bring(jmap, "MtaRoute", route, {"ipLookupStrategy": "v4Only"})
    if not routes:
        missing.append("the delivery route")

    users = jmap.one("Authentication").get("defaultUserRoleIds") if jmap.all("Role") else None
    if not users:
        return missing + ["the built-in roles"]
    # Every new key is made in the same round.
    for name, role, rights, roles, description, key_file, purpose in (
        (ACCOUNT, ROLE, BROKER_PERMISSIONS, users, KEY_DESCRIPTION, options.key_file, ""),
        (SETTINGS_ACCOUNT, SETTINGS_ROLE, SETTINGS_PERMISSIONS, {}, SETTINGS_KEY_DESCRIPTION, options.settings_key_file,
         ", for the mailboxes' automatic replies and spam"),
    ):
        want = {
            "description": role,
            "roleIds": roles,
            "enabledPermissions": {p: True for p in rights},
            "disabledPermissions": {},
        }
        if service_account(jmap, domain, name, want, description, key_file, options.new_key):
            print("API key made for the broker%s: %s (root, 0600)" % (purpose, key_file))
    options.new_key = False
    return missing


def write_secret(path, text):
    handle, temporary = tempfile.mkstemp(dir=os.path.dirname(path), prefix=".new-")
    try:
        with os.fdopen(handle, "w") as out:
            out.write(text)
            out.flush()
            os.fsync(out.fileno())
        os.rename(temporary, path)
    except BaseException:
        os.unlink(temporary)
        raise


class Server:
    """Stalwart as its own user, inside this namespace."""

    def __init__(self, options, log, recovery):
        self.options, self.log, self.recovery = options, log, recovery

    def __enter__(self):
        environment = {"PATH": "/usr/bin:/usr/sbin", "HOME": "/"}
        self.password = None
        if self.recovery:
            # Hexadecimal: Stalwart takes a password that begins with "_", as
            # one in 64 of token_urlsafe's do, for a hash, and refuses it.
            self.password = secrets.token_hex(32)
            environment.update(
                STALWART_RECOVERY_MODE="1",
                STALWART_RECOVERY_MODE_BIND="127.0.0.1",
                STALWART_RECOVERY_MODE_PORT=str(RECOVERY_PORT),
                STALWART_RECOVERY_ADMIN="admin:" + self.password,
            )
        self.process = subprocess.Popen(
            ["/usr/bin/setpriv", "--reuid=" + self.options.user, "--regid=" + self.options.user,
             "--clear-groups", "--no-new-privs", "--inh-caps=-all", "--bounding-set=-all",
             "--pdeathsig=TERM", "--", self.options.binary, "--config", self.options.config],
            env=environment, cwd="/", stdin=subprocess.DEVNULL, stdout=self.log, stderr=self.log,
            umask=0o077, start_new_session=True)
        try:
            self.wait_for(RECOVERY_PORT if self.recovery else MANAGEMENT_PORT)
        except BaseException:
            self.stop()
            raise
        return self

    def wait_for(self, port):
        for _ in range(600):
            if self.process.poll() is not None:
                raise SetupError("Stalwart stopped right after its start (exit status %s)" % self.process.returncode)
            try:
                socket.create_connection(("127.0.0.1", port), 5).close()
                return
            except OSError:
                time.sleep(0.3)
        raise SetupError("Stalwart did not open port %d in three minutes" % port)

    def jmap(self):
        token = base64.b64encode(("admin:" + self.password).encode()).decode()
        return Jmap(lambda: http.client.HTTPConnection("127.0.0.1", RECOVERY_PORT, timeout=120), "Basic " + token)

    def stop(self):
        if self.process.poll() is None:
            self.process.send_signal(signal.SIGTERM)
            try:
                self.process.wait(120)
            except subprocess.TimeoutExpired:
                self.process.kill()
                self.process.wait()

    def __exit__(self, *_):
        self.stop()


def namespace_is_private():
    """Only loopback, and nothing listens on it: this is not the server's
    own network."""
    names = [name for _, name in socket.if_nameindex()]
    with open("/proc/self/net/tcp", encoding="ascii") as sockets:
        return names == ["lo"] and len(sockets.readlines()) == 1


def setup(options):
    if not namespace_is_private():
        raise SetupError("setup runs in a network namespace of its own only (unshare --net)")
    subprocess.run(["/usr/sbin/ip", "link", "set", "lo", "up"], check=True)
    # In this namespace only: Stalwart's user may open port 25 here.
    with open("/proc/sys/net/ipv4/ip_unprivileged_port_start", "w", encoding="ascii") as limit:
        limit.write("0")
    with tempfile.TemporaryFile("w+") as log:
        try:
            missing = []
            for attempt in range(5):
                with Server(options, log, recovery=True) as server:
                    missing = converge(server.jmap(), options)
                if not missing:
                    return
                with Server(options, log, recovery=False):
                    # Time for the tasks of a first start.
                    time.sleep(3 + 10 * attempt)
            raise SetupError("Stalwart did not make " + " and ".join(missing))
        except SetupError as error:
            log.seek(0)
            plain = (re.sub("\x1b\\[[0-9;]*m", "", line).rstrip() for line in log)
            lines = [line[:300] for line in plain if " INFO " not in line and "RECOVERY" not in line]
            raise SetupError("\n    ".join([str(error)] + lines[-12:])) from error


def check(options):
    def connect(certificate=True):
        context = ssl.create_default_context(cafile=os.path.join(options.mail_dir, "ca.pem"))
        if certificate:
            context.load_cert_chain(os.path.join(options.mail_dir, "client.pem"),
                                    os.path.join(options.mail_dir, "client.key"))
        raw = socket.create_connection(("127.0.0.1", MANAGEMENT_PORT), 30)
        connection = http.client.HTTPConnection("127.0.0.1", MANAGEMENT_PORT, timeout=30)
        try:
            connection.sock = context.wrap_socket(raw, server_hostname=MANAGEMENT_NAME)
        except BaseException:
            raw.close()
            raise
        return connection

    # With TLS 1.3 the refusal arrives with the first answer.
    try:
        stranger = connect(certificate=False)
        try:
            stranger.request("GET", "/")
            status = stranger.getresponse().status
        finally:
            stranger.close()
    except (OSError, http.client.HTTPException):
        status = None
    if status is not None:
        raise SetupError("The management port answered a caller without the client certificate (HTTP %d)" % status)

    def caller(name):
        with open(os.path.join(options.mail_dir, name), encoding="ascii") as key:
            return Jmap(connect, "Bearer " + key.read().strip())

    if not any(d.get("name") == PANEL_DOMAIN for d in caller("api.key").all("Domain")):
        raise SetupError("The API key works, but Stalwart does not list the domain %s" % PANEL_DOMAIN)

    # The second key does its own job, here on its own account, and none of
    # the first one's.
    settings = caller("settings.key")
    settings.all("SafeSender")
    for kind in ("Domain", "Account", "Role"):
        try:
            settings.all(kind)
        except Forbidden:
            continue
        raise SetupError("The API key for the mailboxes' settings can also read x:%s" % kind)

    # Asked without a key, as a stranger: a server that speaks Exchange wants
    # a sign-in here, and one that does not has no such page.
    connection = connect()
    try:
        connection.request("POST", "/EWS/Exchange.asmx", "", {"Content-Type": "text/xml"})
        status = connection.getresponse().status
    finally:
        connection.close()
    if status != 404:
        raise ExchangeOn("Exchange is on in the mail server (HTTP %d): one of the broker's keys could open every mailbox" % status)


def addresses(text):
    """The server's own IPv4 addresses, with commas between them. They go into
    a rule Stalwart evaluates, so nothing else gets through."""
    return [str(ipaddress.IPv4Address(ip)) for ip in text.split(",") if ip]


def main():
    parser = argparse.ArgumentParser(description="Sets up and checks Stalwart for Sifruno's install.sh")
    commands = parser.add_subparsers(dest="command", required=True)
    one = commands.add_parser("setup")
    for name in ("binary", "config", "user", "tls", "mail-host", "rules", "backups", "key-file", "settings-key-file"):
        one.add_argument("--" + name, required=True)
    one.add_argument("--own-ips", type=addresses, default=[])
    one.add_argument("--new-key", action="store_true")
    two = commands.add_parser("check")
    two.add_argument("--mail-dir", required=True)
    options = parser.parse_args()
    os.umask(0o077)
    try:
        {"setup": setup, "check": check}[options.command](options)
    except KeyRefused as error:
        print(error, file=sys.stderr)
        return 3
    except ExchangeOn as error:
        print(error, file=sys.stderr)
        return 4
    except (SetupError, OSError, http.client.HTTPException, ValueError, subprocess.SubprocessError) as error:
        print("%s: %s" % (type(error).__name__, error) if not isinstance(error, SetupError) else error, file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
