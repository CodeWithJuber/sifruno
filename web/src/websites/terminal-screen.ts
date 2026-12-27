import { FitAddon } from "@xterm/addon-fit";
import { Terminal } from "@xterm/xterm";
import type { ITheme } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { ansiColors, clampSize, hexColor, pasteText } from "@/lib/terminal-wire";

// The terminal's screen: xterm.js, with the panel's colours and inside the
// panel's rules. Loaded when a terminal is opened, not before (SiteTerminal.tsx
// imports it then), so the rest of the panel does not carry it.
//
// What a website's program prints is not trusted. It can draw in the screen
// and nothing else: no link (OSC 8), no title (OSC 0 to 2), no writing to the
// clipboard (OSC 52), no resizing of the window.

export interface TerminalScreen {
  size: () => { columns: number; rows: number };
  // Resolves when there is room for more: the caller then reads on. A program
  // that prints faster than the screen can show is slowed down by this.
  show: (bytes: Uint8Array) => Promise<void>;
  paste: (text: string) => void;
  selection: () => string;
  focus: () => void;
  // The terminal ended: what it showed stays, and nothing can be typed.
  end: () => void;
  dispose: () => void;
}

export interface TerminalScreenOptions {
  // What the screen is called, and the id of the text that says how to leave it.
  label: string;
  describedBy: string;
  // What a person typed or pasted, and what the screen answers a program that
  // asks it something: its colours, the cursor's place, whether it has the focus.
  onType: (bytes: Uint8Array) => void;
  onAnswer: (bytes: Uint8Array) => void;
  onResize: (columns: number, rows: number) => void;
  // The person asked to leave the screen with the keyboard.
  onLeave: () => void;
}

const encoder = new TextEncoder();
// Bytes that are no text, such as a mouse's position: one character is one byte.
const bytesOf = (text: string) => Uint8Array.from(text, (letter) => letter.charCodeAt(0) & 0xff);

// How much may wait to be drawn before show waits.
const roomBytes = 256 << 10;

// ---- The Content-Security-Policy ------------------------------------------------
//
// The panel allows styles from its own files only (style-src 'self'), and that
// stays. xterm.js makes <style> elements and sets style attributes, which the
// browser then refuses. Both have a way that the policy allows: a style sheet
// made by a script, and an element's style object. Three places need it:
//
//   DomRenderer makes its elements with the document of the option
//   documentOverride, so ruledDocument below is that option.
//   Viewport makes its <style> with the page's own document whatever the option
//   says (6.0.0), but it puts it into an element that ruledDocument made. So the
//   sheet is taken there, in appendChild, and the <style> never gets into
//   the page.
//   DomRendererRowFactory is given the page's own document too, and sets the
//   style attribute in one method, _addStyle, which ruleRows replaces on this
//   terminal's own object. This name is xterm's own and may change, so the
//   version is pinned, lib/terminal-screen.test.mjs looks for it in the
//   installed package, and a screen without it does not open.
//
// Nothing of the browser's own objects is changed for the rest of the page.

class Sheets {
  private readonly made = new Map<HTMLStyleElement, CSSStyleSheet>();

  // From now on the element's text goes into a sheet of the page.
  take(element: HTMLStyleElement): void {
    if (this.made.has(element)) return;
    const sheet = new CSSStyleSheet();
    sheet.replaceSync(element.textContent ?? "");
    this.made.set(element, sheet);
    document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet];
    Object.defineProperty(element, "textContent", { configurable: true, get: () => "", set: (text: string) => { sheet.replaceSync(text); } });
    element.remove = () => { this.drop(element); };
  }

  private drop(element: HTMLStyleElement): void {
    const sheet = this.made.get(element);
    this.made.delete(element);
    document.adoptedStyleSheets = document.adoptedStyleSheets.filter((other) => other !== sheet);
  }

  dropAll(): void {
    for (const element of [...this.made.keys()]) this.drop(element);
  }
}

// The page's document, except that no <style> gets into the elements it makes.
function ruledDocument(sheets: Sheets): Document {
  const createElement = (name: string): HTMLElement => {
    const element = document.createElement(name);
    if (element instanceof HTMLStyleElement) { sheets.take(element); return element; }
    element.appendChild = <T extends Node>(child: T): T => {
      if (child instanceof HTMLStyleElement) { sheets.take(child); return child; }
      return Node.prototype.appendChild.call(element, child) as T;
    };
    return element;
  };
  return new Proxy(document, {
    get(target, key) {
      if (key === "createElement") return createElement;
      const value: unknown = Reflect.get(target, key, target);
      return typeof value === "function" ? value.bind(target) as unknown : value;
    },
  });
}

interface RowFactory { _addStyle?: (element: HTMLElement, style: string) => void }
interface Inside {
  _core?: {
    _renderService?: { _renderer?: { value?: { _rowFactory?: RowFactory } } };
    coreService?: { onUserInput?: (listener: () => void) => unknown };
  };
}
const anotherVersion = "xterm.js is not the version this screen was made for";

function ruleRows(terminal: Terminal): void {
  const rows = (terminal as unknown as Inside)._core?._renderService?._renderer?.value?._rowFactory;
  if (typeof rows?._addStyle !== "function") throw new Error(anotherVersion);
  rows._addStyle = (element, style) => { element.style.cssText += `${style};`; };
}

// ---- Keys and answers -------------------------------------------------------------

// xterm.js gives what a person typed and what it answers a program by itself in
// one event, onData. Just before that it says inside itself when it was a
// person. A program can ask for ever, so the two are told apart here: only keys
// keep a terminal open. This name is xterm's own too.
function listen(terminal: Terminal, options: TerminalScreenOptions): void {
  const inside = (terminal as unknown as Inside)._core?.coreService;
  if (typeof inside?.onUserInput !== "function") throw new Error(anotherVersion);
  let person = false;
  inside.onUserInput(() => { person = true; });
  terminal.onData((text) => {
    const typed = person;
    person = false;
    (typed ? options.onType : options.onAnswer)(encoder.encode(text));
  });
  // Where the mouse is, for a program that asked for it in the old form.
  terminal.onBinary((text) => { options.onType(bytesOf(text)); });
}

// ---- Colours --------------------------------------------------------------------

// The panel's tokens as the browser computes them for this element, in the
// theme that is on.
function themeOf(host: HTMLElement): ITheme {
  const dark = document.documentElement.classList.contains("dark");
  const probe = document.createElement("span");
  probe.hidden = true;
  host.appendChild(probe);
  const color = (value: string, fallback: string) => {
    probe.style.color = value;
    return hexColor(getComputedStyle(probe).color, fallback);
  };
  const background = color("var(--card)", dark ? "#1d3b41" : "#ffffff");
  const foreground = color("var(--foreground)", dark ? "#f4f8f7" : "#142f35");
  const selection = color("color-mix(in srgb, var(--primary) 30%, var(--card))", dark ? "#4c6e6d" : "#b5d9d4");
  const slider = color("var(--input)", dark ? "#899ea0" : "#738487");
  const theme: ITheme = {
    background, foreground, cursor: color("var(--primary)", foreground), cursorAccent: background,
    selectionBackground: selection, selectionInactiveBackground: selection, selectionForeground: foreground,
    scrollbarSliderBackground: slider, scrollbarSliderHoverBackground: foreground, scrollbarSliderActiveBackground: foreground,
  };
  probe.remove();
  const { normal, bright } = ansiColors[dark ? "dark" : "light"];
  [theme.black, theme.red, theme.green, theme.yellow, theme.blue, theme.magenta, theme.cyan, theme.white] = normal;
  [theme.brightBlack, theme.brightRed, theme.brightGreen, theme.brightYellow, theme.brightBlue, theme.brightMagenta, theme.brightCyan, theme.brightWhite] = bright;
  return theme;
}

// ---- The screen -----------------------------------------------------------------

export function openScreen(host: HTMLElement, options: TerminalScreenOptions): TerminalScreen {
  const sheets = new Sheets();
  const terminal = new Terminal({
    documentOverride: ruledDocument(sheets),
    // The panel's font-mono stack.
    fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", "Courier New", monospace',
    fontSize: host.clientWidth < 480 ? 12 : 14,
    fontWeightBold: 600,
    cursorBlink: !window.matchMedia("(prefers-reduced-motion: reduce)").matches,
    // A program may print any colour on any other: keep text readable.
    minimumContrastRatio: 4.5,
    scrollback: 5000,
    // On for everyone: a person who needs it cannot be asked to find a switch.
    screenReaderMode: true,
    logLevel: "off",
    theme: themeOf(host),
  });
  const fit = new FitAddon();
  terminal.loadAddon(fit);
  for (const refused of [0, 1, 2, 8, 52]) terminal.parser.registerOscHandler(refused, () => true);
  const cleanups: (() => void)[] = [];
  const dispose = () => {
    for (const cleanup of cleanups.splice(0)) cleanup();
    terminal.dispose();
    sheets.dropAll();
    host.replaceChildren();
  };
  try {
    terminal.open(host);
    ruleRows(terminal);
    listen(terminal, options);
  } catch (error) {
    dispose();
    throw error;
  }
  terminal.textarea?.setAttribute("aria-label", options.label);
  terminal.textarea?.setAttribute("aria-describedby", options.describedBy);

  terminal.onResize(({ cols, rows }) => { options.onResize(cols, rows); });
  terminal.attachCustomKeyEventHandler((event) => {
    const down = event.type === "keydown";
    if (event.key === "Enter" && event.ctrlKey && event.shiftKey) {
      event.preventDefault();
      if (down) options.onLeave();
      return false;
    }
    if (!event.ctrlKey || event.altKey || event.metaKey) return true;
    const key = event.key.toLowerCase();
    // Left to the browser, which then sends its own copy or paste event. With
    // nothing selected Ctrl+C is the program's: it interrupts.
    if (key === "v") return false;
    if (key === "c" && event.shiftKey) {
      // The browser has its own use for these keys, so the copy is asked for.
      event.preventDefault();
      if (down && terminal.hasSelection()) document.execCommand("copy");
      return false;
    }
    return !(key === "c" && terminal.hasSelection());
  });
  // The browser's own paste (Ctrl+V, the menu, the middle button) comes here
  // before xterm.js sees it, and goes the same way as the Paste button.
  const paste = (text: string) => { if (text) terminal.paste(pasteText(text)); };
  const pasted = (event: ClipboardEvent) => {
    event.preventDefault();
    event.stopPropagation();
    paste(event.clipboardData?.getData("text/plain") ?? "");
  };
  host.addEventListener("paste", pasted, { capture: true });
  cleanups.push(() => { host.removeEventListener("paste", pasted, { capture: true }); });
  // The next Ctrl+C interrupts again.
  const copied = () => { window.setTimeout(() => { terminal.clearSelection(); }, 0); };
  host.addEventListener("copy", copied);
  cleanups.push(() => { host.removeEventListener("copy", copied); });

  const measure = () => {
    const proposed = fit.proposeDimensions();
    if (!proposed) return;
    const { columns, rows } = clampSize(proposed.cols, proposed.rows);
    if (columns !== terminal.cols || rows !== terminal.rows) terminal.resize(columns, rows);
  };
  measure();
  let frame = 0;
  const watcher = new ResizeObserver(() => { cancelAnimationFrame(frame); frame = requestAnimationFrame(measure); });
  watcher.observe(host);
  cleanups.push(() => { watcher.disconnect(); cancelAnimationFrame(frame); });
  const themes = new MutationObserver(() => { terminal.options.theme = themeOf(host); });
  themes.observe(document.documentElement, { attributes: true, attributeFilter: ["class"] });
  cleanups.push(() => { themes.disconnect(); });

  let waiting = 0;
  let room: (() => void) | undefined;
  return {
    size: () => clampSize(terminal.cols, terminal.rows),
    show: (bytes) => {
      waiting += bytes.length;
      terminal.write(bytes, () => {
        waiting -= bytes.length;
        if (waiting < roomBytes) { room?.(); room = undefined; }
      });
      return waiting < roomBytes ? Promise.resolve() : new Promise((resolve) => { room = resolve; });
    },
    paste,
    selection: () => terminal.getSelection(),
    focus: () => { terminal.focus(); },
    end: () => { terminal.options.disableStdin = true; terminal.options.cursorBlink = false; },
    dispose,
  };
}
