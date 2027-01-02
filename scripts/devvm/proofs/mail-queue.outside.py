#!/usr/bin/env python3
"""The world outside the mail server, for mail-queue.guest.sh: its DNS and one
mail server, in a network namespace of the dev VM.

mail-queue.outside.py ADDRESS NOBODY FOLDER

DNS on ADDRESS, port 53: later.example.org takes its mail at ADDRESS and
unreachable.example.org at NOBODY, where no machine is. Every other name does
not exist, so nothing leaves the VM.
SMTP on ADDRESS, port 25: answers "451 4.7.1" to every recipient until the
file FOLDER/accept exists, then takes the letter and adds its recipients to
FOLDER/taken, a line each. What is in the letter is not kept.
"""
import ipaddress
import os
import socketserver
import struct
import sys
import threading

address, nobody, folder = sys.argv[1:]
A, MX = 1, 15
ANSWER = "451 4.7.1 Come back later, says the proof"


def name(text):
    return b"".join(bytes([len(part)]) + part.encode() for part in text.split(".")) + b"\0"


RECORDS = {
    "later.example.org": {MX: struct.pack("!H", 10) + name("in.later.example.org")},
    "in.later.example.org": {A: ipaddress.ip_address(address).packed},
    "unreachable.example.org": {MX: struct.pack("!H", 10) + name("in.unreachable.example.org")},
    "in.unreachable.example.org": {A: ipaddress.ip_address(nobody).packed},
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
        to = []
        self.say("220 in.later.example.org ESMTP")
        for line in self.rfile:
            line = line.decode("utf-8", "replace").strip()
            verb = line.upper()
            if verb == "DATA":
                self.say("354 go on")
                for part in self.rfile:
                    if part == b".\r\n":
                        break
                with lock, open(os.path.join(folder, "taken"), "a", encoding="utf-8") as f:
                    f.writelines(one + "\n" for one in to)
                self.say("250 taken")
                to = []
            elif verb.startswith("QUIT"):
                self.say("221 bye")
                return
            elif verb.startswith("RCPT TO:"):
                if os.path.exists(os.path.join(folder, "accept")):
                    to.append(line[8:].split(">")[0].strip(" <"))
                    self.say("250 fine")
                else:
                    self.say(ANSWER)
            else:
                self.say("250 fine")


class Server(socketserver.ThreadingTCPServer):
    allow_reuse_address = daemon_threads = True


lock = threading.Lock()
servers = [socketserver.ThreadingUDPServer((address, 53), Udp), Server((address, 53), Tcp), Server((address, 25), Smtp)]
for server in servers[1:]:
    threading.Thread(target=server.serve_forever, daemon=True).start()
servers[0].serve_forever()
