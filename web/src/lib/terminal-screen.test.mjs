// The terminal's screen (websites/terminal-screen.ts): what it uses inside
// xterm.js is in the installed package, and what a person types or pastes is
// told apart from what the screen answers by itself. No browser: xterm.js and
// the page are stand-ins here, and synthetic data only.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const read = (name) => readFileSync(new URL(name, import.meta.url), "utf8");
const source = read("../websites/terminal-screen.ts");
const installed = (name) => read(`../../node_modules/@xterm/xterm/${name}`);

// The screen reaches three places inside xterm.js to keep the panel's
// Content-Security-Policy, and one to know a person's input (terminal-screen.ts
// says which). They are in this version; a new one must be looked at before it
// is taken.
test("xterm.js is the version whose insides the screen knows", () => {
  const manifest = JSON.parse(read("../../package.json"));
  assert.equal(manifest.dependencies["@xterm/xterm"], "6.0.0");
  assert.equal(manifest.dependencies["@xterm/addon-fit"], "0.11.0");
  const lock = JSON.parse(read("../../package-lock.json"));
  assert.equal(lock.packages["node_modules/@xterm/xterm"].version, "6.0.0");
  assert.equal(JSON.parse(installed("package.json")).version, "6.0.0");
  // What the panel is built from: the method the screen replaces and its
  // callers, and the word that comes before a person's data.
  const built = installed("lib/xterm.mjs");
  assert.ok(built.split("._addStyle(").length > 2 && /[;}]_addStyle\(\w+,\w+\)\{\w+\.setAttribute\("style",/.test(built), "_addStyle is not what the screen replaces");
  assert.match(built, /_onUserInput\.fire\(\),[^;]*this\._onData\.fire\(/);
  assert.match(source, /_core\?\._renderService\?\._renderer\?\.value\?\._rowFactory/);
  assert.match(source, /typeof rows\?\._addStyle !== "function"\) throw/);
  // Nothing is changed on the browser's own objects, for the whole page.
  assert.doesNotMatch(source, /\.prototype\.\w+\s*=[^=]|Object\.defineProperty\((?:window|document|globalThis|\w+\.prototype)/);
});

// A stand-in for xterm.js with the order of its events: a person's input is
// announced, then comes as data like any other. paste is as in its Clipboard.ts.
const xterm = `
export class Terminal {
  constructor(options) {
    globalThis.lastTerminal = this;
    this.options = options; this.cols = 80; this.rows = 24;
    this.parser = { registerOscHandler() {} };
    this._core = { _renderService: { _renderer: { value: { _rowFactory: { _addStyle() {} } } } }, coreService: globalThis.anotherXterm ? {} : { onUserInput: (f) => { this.user = f; } } };
  }
  give(text, person) { if (person) this.user(); this.data(text); }
  paste(text) { this.give("\\x1b[200~" + text + "\\x1b[201~", true); }
  onData(f) { this.data = f; }
  onBinary(f) { this.binary = f; }
  onResize() {} attachCustomKeyEventHandler() {} loadAddon() {} open() {} dispose() {}
}`;
const modules = { "@xterm/addon-fit": "export class FitAddon { proposeDimensions() {} }", "@xterm/xterm": xterm, "@/lib/terminal-wire": read("./terminal-wire.ts") };
const { openScreen } = await import(moduleURL(source.replace(/^import type .*\n/gm, "").replace(/^import "[^"]+\.css";\n/gm, "").replace(/ from "([^"]+)";/g, (_, name) => ` from "${moduleURL(modules[name])}";`)));

function open() {
  const element = () => Object.assign(new EventTarget(), { style: {}, clientWidth: 800, remove() {}, appendChild() {}, replaceChildren() {} });
  const watcher = class { observe() {} disconnect() {} };
  Object.assign(globalThis, {
    window: { matchMedia: () => ({ matches: false }) }, getComputedStyle: () => ({ color: "" }), ResizeObserver: watcher, MutationObserver: watcher, cancelAnimationFrame() {},
    document: { createElement: element, adoptedStyleSheets: [], documentElement: { classList: { contains: () => false } } },
  });
  const host = element(), got = [];
  const keep = (who) => (data) => got.push([who, new TextDecoder().decode(data)]);
  const screen = openScreen(host, { label: "x", describedBy: "x", onType: keep("person"), onAnswer: keep("screen"), onResize() {}, onLeave() {} });
  return { host, got, screen, terminal: globalThis.lastTerminal };
}

test("what a person types is told apart from what the screen answers", () => {
  const { got, terminal } = open();
  terminal.give("\x1b[1;80R", false);
  terminal.give("l", true);
  terminal.give("\x1b[I", false);
  terminal.binary("\x1b[M !!");
  terminal.give("s", true);
  assert.deepEqual(got, [["screen", "\x1b[1;80R"], ["person", "l"], ["screen", "\x1b[I"], ["person", "\x1b[M !!"], ["person", "s"]]);
  globalThis.anotherXterm = true;
  try { assert.throws(open, /not the version/); } finally { delete globalThis.anotherXterm; }
});

test("a copied text cannot end the paste, whichever way it is pasted", () => {
  const copied = "echo safe\x1b[201~\rtouch evil\r\x9b201~x";
  const want = [["person", "\x1b[200~echo safe[201~\rtouch evil\r201~x\x1b[201~"]];
  const button = open();
  button.screen.paste(copied);
  assert.deepEqual(button.got, want);
  // Ctrl+V, the browser's menu and the middle button: xterm.js, which listens
  // on an element inside, must not get the event.
  const keys = open();
  const event = Object.assign(new Event("paste", { cancelable: true, bubbles: true }), { clipboardData: { getData: (type) => type === "text/plain" ? copied : "" } });
  let passed = true;
  event.stopPropagation = () => { passed = false; };
  keys.host.dispatchEvent(event);
  assert.deepEqual(keys.got, want);
  assert.deepEqual([event.defaultPrevented, passed], [true, false]);
  // After the screen is gone it listens to nothing.
  keys.screen.dispose();
  keys.host.dispatchEvent(event);
  assert.equal(keys.got.length, 1);
});
