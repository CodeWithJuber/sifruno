#!/usr/bin/env python3
"""A mail program and an outside mail server for email.guest.sh,
mail-auto.guest.sh, migrate-mail.guest.sh and webmail.guest.sh.

email.client.py --host NAME [--at ADDRESS] [--ca FILE] COMMAND ...

Prints what the server answered and exits 0 when it accepted, 1 when it
refused, 2 when it could not be asked. The mail server is 127.0.0.1, or
ADDRESS, another one of this machine's (the server then sees that one as the
sender's too); NAME is the name its certificate is checked against.
Passwords are read from files, never from the arguments.
"""
import argparse
import datetime
import email
import email.policy
import email.utils
import hashlib
import imaplib
import json
import re
import smtplib
import socket
import ssl
import sys
import time

parser = argparse.ArgumentParser()
parser.add_argument("--host", required=True)
parser.add_argument("--at", default="127.0.0.1", help="the address of this machine to connect to")
parser.add_argument("--ca", help="authority to trust; without it the certificate is only read, not checked")
sub = parser.add_subparsers(dest="command", required=True)
p = sub.add_parser("deliver", help="as another mail server, on port 25")
p.add_argument("sender")
p.add_argument("to")
p.add_argument("--subject", default="hello")
p.add_argument("--mib", type=int, default=0, help="size of the message")
p.add_argument("--servers", type=int, default=0, help="from this many mail servers, each with an address of its own")
p.add_argument("--first", type=int, default=1, help="the number of the first of them")
p.add_argument("--count", type=int, default=1, help="messages from each server")
p.add_argument("--name-only", action="store_true", help="names the address and sends nothing")
p.add_argument("--header", action="append", default=[], help="one more line of the letter's head, as 'Name: value'; repeat for several")
p = sub.add_parser("submit", help="as a mail program, signed in")
p.add_argument("user")
p.add_argument("password_file")
p.add_argument("to")
p.add_argument("--sender")
p.add_argument("--port", type=int, default=465)
p.add_argument("--subject", default="submitted")
p.add_argument("--count", type=int, default=1)
p.add_argument("--header", action="append", default=[], help="as for deliver")
p.add_argument("--names", help="the address in the letter's To, when it is another one than the letter goes to")
p = sub.add_parser("read", help="sign in over IMAP and list the subjects")
p.add_argument("user")
p.add_argument("password_file")
p.add_argument("--headers", action="store_true")
p = sub.add_parser("link", help="sign in over IMAP and print the setup link, or the one for a new password, in the newest message with the subject")
p.add_argument("user")
p.add_argument("password_file")
p.add_argument("--subject", default="Set up your website panel login")
p = sub.add_parser("dump", help="sign in over IMAP and print a line for each message: folder, SHA-256, flags, date")
p.add_argument("user")
p.add_argument("password_file")
p = sub.add_parser("mail", help="sign in over IMAP and print a line for each folder and for each message in it")
p.add_argument("user")
p.add_argument("password_file")
p = sub.add_parser("letters", help="sign in over IMAP and print each message in the inbox and in Junk as a line of JSON")
p.add_argument("user")
p.add_argument("password_file")
p = sub.add_parser("add", help="add an old message to the inbox over IMAP, then try to read and to delete it")
p.add_argument("user")
p.add_argument("password_file")
p.add_argument("--subject", default="old")
p = sub.add_parser("certificate", help="the certificate a port shows")
p.add_argument("--port", type=int, default=993)
sub.add_parser("before-tls", help="what 587 offers before TLS")
p = sub.add_parser("expand", help="ask, signed in, where a forwarder's mail goes (EXPN)")
p.add_argument("user")
p.add_argument("password_file")
p.add_argument("address")
args = parser.parse_args()

if args.ca:
    tls = ssl.create_default_context(cafile=args.ca)
else:
    tls = ssl.create_default_context()
    tls.check_hostname, tls.verify_mode = False, ssl.CERT_NONE

real = socket.getaddrinfo
socket.getaddrinfo = lambda host, *a, **k: real(args.at if host == args.host else host, *a, **k)


def secret(path):
    with open(path, encoding="utf-8") as f:
        return f.read().rstrip("\n")


def message(sender, to, subject, mib=0, headers=()):
    # A bounce has no sender, but its letter does.
    sender = sender or "mailer-daemon@mx.outside.example.org"
    domain = sender.split("@")[1]
    head = (f"From: {sender}\r\nTo: {to}\r\nSubject: {subject}\r\nMessage-ID: <{time.time_ns()}@{domain}>\r\n"
            f"Date: {email.utils.formatdate()}\r\n" + "".join(line + "\r\n" for line in headers) + "\r\n")
    return head + "hello\r\n" + ("x" * 72 + "\r\n") * (mib * 1024 * 1024 // 74)


def deliver():
    # All of 127.0.0.0/8 is this machine; the mail server sees a sender each.
    servers = [(f"127.0.9.{args.first + n}", 0) for n in range(args.servers)] or [None]
    for server in servers:
        with smtplib.SMTP(args.host, 25, timeout=120, local_hostname="mx.outside.example.org", source_address=server) as s:
            s.starttls(context=tls)
            s.ehlo()
            for _ in range(args.count):
                if args.name_only:
                    s.mail(args.sender)
                    code, answer = s.rcpt(args.to)
                    if code != 250:
                        raise smtplib.SMTPResponseException(code, answer)
                    s.rset()
                else:
                    s.sendmail(args.sender, [args.to], message(args.sender, args.to, args.subject, args.mib, args.header))
    return "accepted"


def submit():
    sender = args.sender or args.user
    if args.port == 465:
        s = smtplib.SMTP_SSL(args.host, 465, timeout=120, context=tls)
    else:
        s = smtplib.SMTP(args.host, args.port, timeout=120)
        s.starttls(context=tls)
    with s:
        s.login(args.user, secret(args.password_file))
        for _ in range(args.count):
            s.sendmail(sender, [args.to], message(sender, args.names or args.to, args.subject, headers=args.header))
    return "accepted"


def read():
    box = imaplib.IMAP4_SSL(args.host, 993, ssl_context=tls, timeout=120)
    box.login(args.user, secret(args.password_file))
    fields = "SUBJECT" + (" DKIM-SIGNATURE AUTHENTICATION-RESULTS" if args.headers else "")
    out = []
    for folder in ("INBOX", "Junk Mail"):
        ok, _ = box.select(f'"{folder}"', readonly=True)
        if ok != "OK":
            continue
        for number in box.search(None, "ALL")[1][0].split():
            raw = box.fetch(number, f"(BODY.PEEK[HEADER.FIELDS ({fields})])")[1][0][1].decode()
            out.append(f"{folder}: " + " ".join(raw.split()))
    box.logout()
    return "\n".join(out) or "no messages"


def link():
    """The setup link, or the one for a new password, in the newest message with the subject."""
    box = imaplib.IMAP4_SSL(args.host, 993, ssl_context=tls, timeout=120)
    box.login(args.user, secret(args.password_file))
    found = "no link"
    for folder in ("INBOX", "Junk Mail"):
        ok, _ = box.select(f'"{folder}"', readonly=True)
        numbers = box.search(None, "SUBJECT", f'"{args.subject}"')[1][0].split() if ok == "OK" else []
        for number in numbers:
            raw = email.message_from_bytes(box.fetch(number, "(BODY.PEEK[])")[1][0][1])
            here = re.search(r"https://\S+/(?:setup|new-password)#\S+", raw.get_payload(decode=True).decode())
            found = here.group(0) if here else found
    box.logout()
    return found


def dump():
    box = imaplib.IMAP4_SSL(args.host, 993, ssl_context=tls, timeout=600)
    box.login(args.user, secret(args.password_file))
    for line in box.list()[1]:
        folder = line.decode().rsplit(' "/" ', 1)[1].strip('"')
        ok, count = box.select(f'"{folder}"', readonly=True)
        for first in range(1, int(count[0]) + 1 if ok == "OK" else 1, 200):
            for part in box.fetch(f"{first}:{first + 199}", "(FLAGS INTERNALDATE BODY.PEEK[])")[1]:
                if not isinstance(part, tuple):
                    continue
                said = part[0].decode()
                date = datetime.datetime.strptime(re.search(r'INTERNALDATE "([^"]+)"', said).group(1).strip(), "%d-%b-%Y %H:%M:%S %z")
                flags = " ".join(sorted(re.search(r"FLAGS \(([^)]*)\)", said).group(1).lower().split()))
                print(folder, hashlib.sha256(part[1]).hexdigest(), flags, int(date.timestamp()), sep="\t")
    box.logout()
    return "end"


def mail():
    """Every folder with its flags, and each message's subject, sender,
    recipient and attachments (name and SHA-256) as a person would read them."""
    box = imaplib.IMAP4_SSL(args.host, 993, ssl_context=tls, timeout=120)
    box.login(args.user, secret(args.password_file))
    for line in box.list()[1]:
        flags, folder = re.fullmatch(r'\(([^)]*)\) "/" "?([^"]*)"?', line.decode()).groups()
        print("folder", folder, flags, sep="\t")
        ok, _ = box.select(f'"{folder}"', readonly=True)
        for number in box.search(None, "ALL")[1][0].split() if ok == "OK" else []:
            m = email.message_from_bytes(box.fetch(number, "(BODY.PEEK[])")[1][0][1], policy=email.policy.default)
            files = [f"{a.get_filename()} {hashlib.sha256(a.get_payload(decode=True)).hexdigest()}" for a in m.iter_attachments()]
            print("message", folder, m["subject"], m["from"], m["to"], "; ".join(files), sep="\t")
    box.logout()
    return "end"


def letters():
    """What a person sees of each message, and what the mail server wrote on it."""
    box = imaplib.IMAP4_SSL(args.host, 993, ssl_context=tls, timeout=120)
    box.login(args.user, secret(args.password_file))
    for folder in ("INBOX", "Junk Mail"):
        ok, _ = box.select(f'"{folder}"', readonly=True)
        for number in box.search(None, "ALL")[1][0].split() if ok == "OK" else []:
            m = email.message_from_bytes(box.fetch(number, "(BODY.PEEK[])")[1][0][1], policy=email.policy.default)
            body = m.get_body(("plain",))
            print(json.dumps({"folder": folder, "from": str(m["from"] or ""), "to": str(m["to"] or ""), "subject": str(m["subject"] or ""),
                              "auto": str(m["auto-submitted"] or ""), "spam": str(m["x-spam-score"] or ""), "why": str(m["x-spam-result"] or ""),
                              "status": str(m["x-spam-status"] or ""), "return": str(m["return-path"] or ""),
                              "headers": sorted({name.lower() for name in m.keys()}),
                              "text": body.get_content() if body else ""}))
    box.logout()
    return "end"


def add():
    # Each try has a connection of its own: Stalwart ends the connection of
    # a key that asks for what it may not do.
    def tried(step):
        box = imaplib.IMAP4_SSL(args.host, 993, ssl_context=tls, timeout=120)
        box.login(args.user, secret(args.password_file))
        try:
            return "OK" if step(box)[0] == "OK" else "refused"
        except imaplib.IMAP4.abort:
            return "refused"

    old = message("someone@outside.example.org", args.user, args.subject).encode()
    added = tried(lambda box: box.append("INBOX", "(\\Seen)", None, old))
    read_it = tried(lambda box: (box.select("INBOX"), box.fetch("1", "(BODY.PEEK[])"))[1])
    deleted = tried(lambda box: (box.select("INBOX"), box.store("1", "+FLAGS", "(\\Deleted)"))[1])
    return f"add {added}, read {read_it}, delete {deleted}"


def certificate():
    with socket.create_connection((args.host, args.port), timeout=60) as raw, tls.wrap_socket(raw, server_hostname=args.host) as s:
        return hashlib.sha256(s.getpeercert(binary_form=True)).hexdigest()


def before_tls():
    with smtplib.SMTP(args.host, 587, timeout=60) as s:
        s.ehlo()
        return " ".join(sorted(s.esmtp_features))


def expand():
    with smtplib.SMTP_SSL(args.host, 465, timeout=60, context=tls) as s:
        s.login(args.user, secret(args.password_file))
        code, answer = s.docmd("EXPN", args.address)
    if code != 250:
        raise smtplib.SMTPResponseException(code, answer)
    return answer.decode()


try:
    print({"deliver": deliver, "submit": submit, "read": read, "link": link, "dump": dump, "mail": mail, "letters": letters, "add": add, "certificate": certificate, "before-tls": before_tls, "expand": expand}[args.command]())
except smtplib.SMTPRecipientsRefused as e:
    print("; ".join(f"{code} {text.decode()}" for code, text in e.recipients.values()))
    sys.exit(1)
except (smtplib.SMTPResponseException,) as e:
    print(e.smtp_code, e.smtp_error.decode())
    sys.exit(1)
except imaplib.IMAP4.error as e:
    print("IMAP:", e)
    sys.exit(1)
except (OSError, smtplib.SMTPException) as e:
    print(f"not asked: {type(e).__name__}: {e}")
    sys.exit(2)
