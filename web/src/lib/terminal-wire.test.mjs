// An open terminal's two directions (terminal-wire.ts): frames cut from pieces
// of any size, what is typed sent in order and once, and the colours. No
// server and no browser; synthetic data only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const wire = await import(moduleURL(read("./terminal-wire.ts")));

const frame = (kind, content) => Uint8Array.of(kind, content.length >> 8, content.length & 0xff, ...content);
const bytes = (text) => new TextEncoder().encode(text);
const text = (data) => new TextDecoder().decode(data);
const join = (...parts) => Uint8Array.from(parts.flatMap((part) => [...part]));
const plain = (frames) => frames.map((f) => f.kind === "shown" ? { ...f, bytes: text(f.bytes) } : f);

test("the kinds and limits are the server's", () => {
  const go = read("../../../internal/termwire/termwire.go");
  for (const [name, kind] of [["Alive", 0], ["Shown", 3], ["Ended", 4], ["Quiet", 5], ["Dropped", 6]]) assert.match(go, new RegExp(`\\t${name} = ${kind}\\n`));
  assert.match(go, /Max = 32 << 10/);
  assert.match(go, /MinColumns, MaxColumns = 2, 1000\n\tMinRows, MaxRows\s+= 1, 500/);
  assert.match(read("../../../internal/siteterminal/siteterminal.go"), /MaxTyped = 16 << 10/);
  assert.equal(wire.maxTyped, 16 << 10);
});

test("frames are the same however the answer is cut", () => {
  const all = join(frame(0, []), frame(3, bytes("$ ls\r\n")), frame(5, [0, 60]), frame(3, []), frame(6, []), frame(3, Uint8Array.of(3, 0, 1, 4)), frame(5, [0, 0]), frame(4, [0, 7, ...bytes("exited")]));
  const want = [
    { kind: "shown", bytes: "$ ls\r\n" }, { kind: "quiet", seconds: 60 }, { kind: "shown", bytes: "" }, { kind: "dropped" }, { kind: "shown", bytes: "\x03\x00\x01\x04" }, { kind: "quiet", seconds: 0 },
    { kind: "ended", reason: "exited", status: 7 },
  ];
  assert.deepEqual(plain(new wire.FrameReader().push(all)), want);
  for (let size = 1; size <= 12; size++) {
    const reader = new wire.FrameReader();
    const got = [];
    for (let at = 0; at < all.length; at += size) got.push(...plain(reader.push(all.slice(at, at + size))));
    assert.deepEqual(got, want, `pieces of ${size}`);
  }
  const whole = new Uint8Array(32 << 10).fill(65);
  assert.equal(new wire.FrameReader().push(frame(3, whole))[0].bytes.length, whole.length);
  assert.deepEqual(new wire.FrameReader().push(frame(4, [0xff, 0xff, ...bytes("idle")])), [{ kind: "ended", reason: "idle" }]);
});

test("what is no frame is refused, and none of it is kept", () => {
  for (const wrong of [frame(1, bytes("x")), frame(2, [0, 80, 0, 24]), frame(9, []), frame(7, []), frame(6, [0]), Uint8Array.of(3, 0x80, 1), frame(5, [1]), frame(4, [0, 0]), frame(4, [1, 0, ...bytes("exited")]), frame(4, [0, 0, ...bytes("Rm -r")]), frame(4, [0, 0, ...bytes("a".repeat(41))])]) {
    assert.throws(() => new wire.FrameReader().push(wrong), (error) => error instanceof wire.TerminalFrameError && !/Rm|aaa/.test(error.message));
  }
  // Odd bytes never do anything else than give frames or that error.
  let seed = 7;
  const next = () => (seed = (seed * 1103515245 + 12345) % 2147483648) >> 8 & 0xff;
  for (let i = 0; i < 3000; i++) {
    const reader = new wire.FrameReader();
    try { for (let n = 0; n < 4; n++) for (const f of reader.push(Uint8Array.from({ length: next() % 40 }, () => next() % 8))) assert.ok(["shown", "ended", "quiet", "dropped"].includes(f.kind)); }
    catch (error) { assert.ok(error instanceof wire.TerminalFrameError, String(error)); }
  }
});

// A server that answers each request when told to.
function server(unanswered = () => false) {
  const sent = [];
  const failed = [];
  const typing = new wire.Typing({
    send: (input) => new Promise((answer, refuse) => sent.push({ ...input, data: text(input.data), size: input.data.length, answer, refuse })),
    unanswered, failed: (error) => failed.push(error), sleep: async () => {},
  });
  return { sent, failed, typing };
}
const settle = () => new Promise((done) => setTimeout(done, 5));

test("one request at a time, numbered, and what is typed meanwhile goes together", async () => {
  const { sent, typing } = server();
  typing.type(bytes("l"));
  typing.type(bytes("s"));
  typing.resize(100, 30);
  typing.resize(120, 40);
  typing.type(bytes("\r"));
  await settle();
  assert.equal(sent.length, 1);
  assert.deepEqual([sent[0].sequence, sent[0].data, sent[0].columns, sent[0].rows], [1, "l", 0, 0]);
  sent[0].answer();
  await settle();
  assert.equal(sent.length, 2);
  assert.deepEqual([sent[1].sequence, sent[1].data, sent[1].columns, sent[1].rows], [2, "s\r", 120, 40]);
  sent[1].answer();
  typing.resize(80, 24);
  await settle();
  assert.deepEqual([sent[2].sequence, sent[2].data, sent[2].columns, sent[2].rows], [3, "", 80, 24]);
});

test("a long paste goes in parts of what the server takes, whole and in order", async () => {
  const { sent, typing } = server();
  const paste = Array.from({ length: 5000 }, (_, i) => `line ${i} é\r`).join("");
  assert.equal(typing.type(bytes(paste)), true);
  assert.equal(typing.type(new Uint8Array(wire.maxWaiting)), false, "too much is refused as a whole");
  let got = 0;
  const parts = [];
  while (got < bytes(paste).length) {
    await settle();
    const last = sent.at(-1);
    assert.ok(last.size <= wire.maxTyped);
    parts.push(last); got += last.size;
    last.answer();
  }
  await settle();
  assert.equal(got, bytes(paste).length);
  assert.deepEqual(sent.map((s) => s.sequence), parts.map((_, i) => i + 1));
  // A letter cut in two between requests is whole again in the shell.
  assert.ok(sent.length > 3);
  assert.equal(typing.type(new Uint8Array(wire.maxWaiting)), true, "there is room again");
});

test("a request without an answer is sent again as it was; a refusal ends the typing", async () => {
  const lost = new Error("lost"), refused = new Error("refused");
  const { sent, failed, typing } = server((error) => error === lost);
  typing.type(bytes("rm old.txt\r"));
  await settle();
  sent[0].refuse(lost);
  await settle();
  assert.deepEqual([sent[1].sequence, sent[1].data], [1, "rm old.txt\r"]);
  sent[1].answer();
  typing.type(bytes("a"));
  await settle();
  assert.equal(sent[2].sequence, 2);
  sent[2].refuse(refused);
  typing.type(bytes("b"));
  await settle();
  assert.deepEqual(failed, [refused]);
  assert.equal(sent.length, 3, "nothing after a gap");
  typing.type(bytes("c")); typing.resize(90, 20);
  await settle();
  assert.equal(sent.length, 3);
  // Never answered: it gives up.
  const never = server(() => true);
  never.typing.type(bytes("x"));
  for (let i = 0; i < 4; i++) { await settle(); assert.equal(never.sent.length, i + 1); never.sent[i].refuse(lost); }
  await settle();
  assert.deepEqual([never.sent.length, never.failed.length], [4, 1]);
});

test("after a drop nothing more of the paste is typed, and what comes then is", async () => {
  const { sent, typing } = server();
  typing.type(bytes("line\r".repeat(20000)));
  typing.type(bytes("typed after it\r"));
  await settle();
  assert.equal(sent.length, 1);
  typing.dropped();
  await settle();
  assert.equal(sent.length, 1, "the one on its way comes first");
  sent[0].answer();
  await settle();
  assert.deepEqual([sent[1].sequence, sent[1].data, sent[1].resume, sent[1].pressed, sent[1].columns], [2, "", true, false, 0]);
  typing.type(bytes("\x03"));
  sent[1].answer();
  await settle();
  assert.deepEqual([sent[2].sequence, sent[2].data, sent[2].resume, sent[2].pressed], [3, "\x03", false, true]);
  // Twice, with a key and a size before the word of it could go: all in one.
  typing.type(bytes("more of a paste\r"));
  typing.dropped();
  typing.type(bytes("q"));
  typing.resize(90, 20);
  sent[2].answer();
  await settle();
  assert.deepEqual([sent[3].data, sent[3].resume, sent[3].columns, sent[3].rows], ["q", true, 90, 20]);
  assert.equal(typing.type(new Uint8Array(wire.maxWaiting)), true, "the place of what went is free");
  typing.stop();
  sent[3].answer();
  typing.dropped();
  await settle();
  assert.equal(sent.length, 4);
});

test("the screen's own answers are marked, and never take the place of keys", async () => {
  const { sent, typing } = server();
  const reply = "\x1b[1;80R";
  typing.answer(bytes(reply));
  await settle();
  assert.deepEqual([sent[0].data, sent[0].pressed, sent[0].resume], [reply, false, false]);
  for (let i = 0; i < 300000; i++) typing.answer(bytes(reply));
  assert.equal(typing.type(new Uint8Array(wire.maxWaiting - 1)), true, "a program that asks without end leaves the keys their place");
  assert.equal(typing.type(bytes("ls")), false);
  assert.equal(typing.type(bytes("q")), true);
  sent[0].answer();
  await settle();
  // What waited of them fits in one request, and all of them are whole.
  assert.ok(sent[1].size <= wire.maxTyped && sent[1].data.startsWith(reply.repeat(2000)), "the answers go too");
  let last = sent[1], keys = 0, asked = 0;
  for (;;) {
    keys += [...last.data].filter((c) => c === "\0" || c === "q").length;
    asked += last.data.split(reply).length - 1;
    assert.equal(last.pressed, /[\0q]/.test(last.data), "a request is a person's when any of it is");
    last.answer();
    await settle();
    if (sent.at(-1) === last) break;
    last = sent.at(-1);
  }
  assert.equal(keys, wire.maxWaiting);
  assert.equal(asked, Math.floor(wire.maxAnswers / reply.length));
  typing.answer(bytes(reply));
  await settle();
  assert.deepEqual([sent.at(-1).data, sent.at(-1).pressed], [reply, false], "there is room again");
});

test("nothing in a pasted text begins an escape sequence", () => {
  assert.equal(wire.pasteText("echo safe\x1b[201~\rtouch evil\r"), "echo safe[201~\rtouch evil\r");
  assert.equal(wire.pasteText("a\x9b201~b\x1b\x1b[c"), "a201~b[c");
  const kept = "ls -l\t'é 你'\r\n# “quoted”\n";
  assert.equal(wire.pasteText(kept), kept);
});

test("a stopped terminal sends nothing more and reports nothing", async () => {
  const { sent, failed, typing } = server(() => true);
  typing.type(bytes("x"));
  typing.type(bytes("y"));
  await settle();
  typing.stop();
  sent[0].refuse(new Error("the page went away"));
  await settle();
  assert.deepEqual([sent.length, failed.length], [1, 0]);
});

test("a screen's size is held to what the server takes", () => {
  assert.deepEqual(wire.clampSize(80.9, 24.2), { columns: 80, rows: 24 });
  assert.deepEqual(wire.clampSize(1, 0), { columns: 2, rows: 24 });
  assert.deepEqual(wire.clampSize(5000, 5000), { columns: 1000, rows: 500 });
  assert.deepEqual(wire.clampSize(NaN, NaN), { columns: 80, rows: 24 });
});

test("a computed colour as the terminal reads it", () => {
  for (const [computed, hex] of [
    ["rgb(20, 47, 53)", "#142f35"], ["rgb(20 47 53)", "#142f35"], ["rgba(255, 255, 255, 1)", "#ffffff"],
    ["color(srgb 0.0784314 0.184314 0.207843)", "#142f35"], ["color(srgb 1 0 0 / 1)", "#ff0000"],
    ["rgba(0, 0, 0, 0.5)", "#abcdef"], ["color(srgb 1 0 0 / 0.5)", "#abcdef"], ["color(display-p3 1 0 0)", "#abcdef"], ["oklch(0.7 0.1 200)", "#abcdef"], ["rgb(300, 0, 0)", "#abcdef"], ["", "#abcdef"], ["url(x)", "#abcdef"],
  ]) assert.equal(wire.hexColor(computed, "#abcdef"), hex, computed);
});

test("the sixteen colours can be read on the panel's card, in both themes", () => {
  const light = (hex) => { const [r, g, b] = [1, 3, 5].map((at) => parseInt(hex.slice(at, at + 2), 16) / 255).map((c) => c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4); return 0.2126 * r + 0.7152 * g + 0.0722 * b; };
  const contrast = (a, b) => (Math.max(light(a), light(b)) + 0.05) / (Math.min(light(a), light(b)) + 0.05);
  for (const [theme, card] of [["light", "#ffffff"], ["dark", "#1d3b41"]]) {
    const { normal, bright } = wire.ansiColors[theme];
    assert.deepEqual([normal.length, bright.length], [8, 8]);
    for (const color of [...normal, ...bright]) {
      assert.match(color, /^#[0-9a-f]{6}$/);
      // Black on the dark card is a background; the screen lifts it as text.
      if (!(theme === "dark" && color === normal[0])) assert.ok(contrast(color, card) >= 4.5, `${theme} ${color}: ${contrast(color, card).toFixed(2)}`);
    }
  }
});
