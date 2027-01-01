#!/usr/bin/env python3
"""The world outside the mail server, for mail-auto.guest.sh: its DNS and the
mail server of outside.example.org, in a network namespace of the dev VM.

mail-auto.outside.py ADDRESS MAILBOX_FILE

DNS on ADDRESS, port 53: outside.example.org takes its mail at ADDRESS and
sends it from 127.0.9.1 alone (SPF), so a letter in its name from 127.0.9.2 is
a forged one. Every other name does not exist, so nothing leaves the VM.
SMTP on ADDRESS, port 25: takes every letter and adds it to MAILBOX_FILE, as
one line of JSON.
"""
import ipaddress
import json
import socketserver
import struct
import sys
import threading

address, mailbox = sys.argv[1:]
HOME, SERVER, TAKES = "outside.example.org", "mx.outside.example.org", "in.outside.example.org"
A, PTR, MX, TXT = 1, 12, 15, 16


def name(text):
    return b"".join(bytes([len(part)]) + part.encode() for part in text.split(".")) + b"\0"


def text(value):
    return bytes([len(value)]) + value.encode()


SPF = text("v=spf1 ip4:127.0.9.1 ~all")
RECORDS = {
    HOME: {A: ipaddress.ip_address("127.0.9.1").packed, MX: struct.pack("!H", 10) + name(TAKES), TXT: SPF},
    SERVER: {A: ipaddress.ip_address("127.0.9.1").packed, TXT: SPF},
    TAKES: {A: ipaddress.ip_address(address).packed},
    f"_dmarc.{HOME}": {TXT: text("v=DMARC1; p=none")},
    "1.9.0.127.in-addr.arpa": {PTR: name(SERVER)},
}


def answer(query):
    """The answer to one question, or None for what is no question."""
    if len(query) < 17 or query[2] & 0x80:
        return None
    parts, at = [], 12
    while query[at]:
        parts.append(query[at + 1:at + 1 + query[at]].decode("ascii", "replace").lower())
        at += 1 + query[at]
    kind = struct.unpack("!H", query[at + 1:at + 3])[0]
    asked = ".".join(parts)
    found = RECORDS.get(asked, {}).get(kind)
    # A name that others stand below exists too.
    exists = any(known == asked or known.endswith("." + asked) for known in RECORDS)
    flags = 0x8180 | (query[2] & 1) << 8 | (0 if exists else 3)
    reply = query[:2] + struct.pack("!HHHHH", flags, 1, 1 if found else 0, 0, 0) + query[12:at + 5]
    if found:
        reply += b"\xc0\x0c" + struct.pack("!HHIH", kind, 1, 60, len(found)) + found
    return reply


class Udp(socketserver.BaseRequestHandler):
    def handle(self):
        try:
            said = answer(self.request[0])
        except (IndexError, struct.error):
            return
        if said:
            self.request[1].sendto(said, self.client_address)


class Tcp(socketserver.StreamRequestHandler):
    def handle(self):
        size = self.rfile.read(2)
        while len(size) == 2:
            said = answer(self.rfile.read(struct.unpack("!H", size)[0]))
            if not said:
                return
            self.wfile.write(struct.pack("!H", len(said)) + said)
            size = self.rfile.read(2)


class Smtp(socketserver.StreamRequestHandler):
    timeout = 120

    def say(self, line):
        self.wfile.write(line.encode() + b"\r\n")

    def handle(self):
        sender, to = "", []
        self.say(f"220 {TAKES} ESMTP")
        for line in self.rfile:
            line = line.decode("utf-8", "replace").strip()
            verb = line.upper()
            if verb == "DATA":
                self.say("354 go on")
                letter = []
                for part in self.rfile:
                    if part == b".\r\n":
                        break
                    letter.append(part[1:] if part.startswith(b".") else part)
                with lock, open(mailbox, "a", encoding="utf-8") as f:
                    f.write(json.dumps({"from": sender, "to": to, "letter": b"".join(letter).decode("utf-8", "replace")}) + "\n")
                self.say("250 taken")
                sender, to = "", []
            elif verb.startswith("QUIT"):
                self.say("221 bye")
                return
            else:
                if verb.startswith("MAIL FROM:"):
                    sender = line[10:].split(">")[0].strip(" <")
                elif verb.startswith("RCPT TO:"):
                    to.append(line[8:].split(">")[0].strip(" <"))
                self.say("250 fine")


class Server(socketserver.ThreadingTCPServer):
    allow_reuse_address = daemon_threads = True


lock = threading.Lock()
servers = [socketserver.ThreadingUDPServer((address, 53), Udp), Server((address, 53), Tcp), Server((address, 25), Smtp)]
for server in servers[1:]:
    threading.Thread(target=server.serve_forever, daemon=True).start()
servers[0].serve_forever()
