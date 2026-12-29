// The app the container proof runs (container.qa.mjs puts it into the
// website's app-data): what it sees of its server, a WebSocket that answers,
// and a counter that takes any upload. It prints no value of a variable.
import { createHash } from "node:crypto";
import { appendFileSync, readFileSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";

const hash = (v) => createHash("sha256").update(v ?? "").digest("hex");
const writes = (path) => { try { writeFileSync(path, "x"); return "yes"; } catch (e) { return e.code; } };
const reaches = async (url) => { try { return `HTTP ${(await fetch(url, { signal: AbortSignal.timeout(8000) })).status}`; } catch (e) { return e.cause?.code ?? e.name; } };

const started = String(Date.now());
const server = createServer(async (req, res) => {
  const said = { app: "node " + process.version, version: process.env.APP_VERSION ?? "", started, path: req.url, "x-forwarded-for": req.headers["x-forwarded-for"] ?? "", "x-real-ip": req.headers["x-real-ip"] ?? "", "cf-connecting-ip": req.headers["cf-connecting-ip"] ?? "", "x-forwarded-proto": req.headers["x-forwarded-proto"] ?? "" };
  if (req.url === "/log") console.log("a line the proof asked for");
  if (req.url === "/exit") { res.end("ending"); setTimeout(() => process.exit(7), 200); return; }
  if (req.url === "/look") {
    said.key = hash(process.env.API_KEY);
    said.memory = process.constrainedMemory();
    said.uids = readFileSync("/proc/self/uid_map", "utf8").trim().split("\n").length + " " + readFileSync("/proc/self/uid_map", "utf8").trim().split(/\s+/)[2];
    said.writes = Object.fromEntries(["/x", "/usr/x", "/tmp/x", "/data/x"].map((p) => [p, writes(p)]));
    // MariaDB and phpMyAdmin of the server, and the app itself: this is how an answer looks.
    said.reaches = { 3306: await reaches("http://127.0.0.1:3306/"), 8090: await reaches("http://127.0.0.1:8090/"), own: await reaches(`http://127.0.0.1:${process.env.PORT}/`) };
  }
  if (req.method === "POST") {
    let bytes = 0;
    for await (const chunk of req) bytes += chunk.length;
    said.bytes = bytes;
  }
  res.setHeader("Content-Type", "application/json");
  res.end(JSON.stringify(said) + "\n");
});
server.on("upgrade", (req, socket) => {
  const accept = createHash("sha1").update(req.headers["sec-websocket-key"] + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11").digest("base64");
  socket.write(`HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ${accept}\r\n\r\n`);
  // One short masked text frame in, its text out again.
  socket.on("data", (d) => { const n = d[1] & 127, text = Buffer.from(d.subarray(6, 6 + n).map((b, i) => b ^ d[2 + (i % 4)])); socket.write(Buffer.concat([Buffer.from([0x81, n]), text])); });
  socket.on("error", () => {});
});
appendFileSync("/data/starts.txt", "started\n");
server.listen(Number(process.env.PORT), () => console.log(`listening on ${process.env.PORT}`));
process.on("SIGTERM", () => { console.log("told to stop"); process.exit(0); });
