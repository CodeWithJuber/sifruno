// The two directions of an open terminal, without a screen and without a
// server: the frames of the one long answer that shows what the shell prints
// (internal/termwire has the same format), and the numbered requests that type.
// Pure, so the rules are tested without a browser (terminal-wire.test.mjs).

// ---- What the server sends ------------------------------------------------------

// A frame: one byte that says its kind, two for its length, the content.
const header = 3;
const maxContent = 32 << 10;
const kinds = { alive: 0, shown: 3, ended: 4, quiet: 5, dropped: 6 } as const;
// The status bytes of a shell whose exit status is not known.
const noStatus = 0xffff;

export type TerminalFrame =
  | { kind: "shown"; bytes: Uint8Array }
  // Why the terminal ended, in the server's word, and the shell's exit status.
  | { kind: "ended"; reason: string; status?: number }
  // No key was pressed for a while: the seconds left, or 0 to take it back.
  | { kind: "quiet"; seconds: number }
  // A program did not take what was typed: the rest of it was thrown away, and
  // nothing is typed until Typing.dropped has answered.
  | { kind: "dropped" };

export class TerminalFrameError extends Error {}

// Cuts the pieces of the answer, which arrive in any size, into frames. It
// keeps at most one unfinished frame.
export class FrameReader {
  private kept: Uint8Array = new Uint8Array(0);

  push(piece: Uint8Array): TerminalFrame[] {
    let data = piece;
    if (this.kept.length > 0) {
      data = new Uint8Array(this.kept.length + piece.length);
      data.set(this.kept);
      data.set(piece, this.kept.length);
    }
    const frames: TerminalFrame[] = [];
    let at = 0;
    while (data.length - at >= header) {
      const size = (data[at + 1]! << 8) | data[at + 2]!;
      if (size > maxContent) throw new TerminalFrameError("a frame is too long");
      if (data.length - at - header < size) break;
      const frame = readFrame(data[at]!, data.subarray(at + header, at + header + size));
      if (frame) frames.push(frame);
      at += header + size;
    }
    this.kept = data.slice(at);
    return frames;
  }
}

function readFrame(kind: number, content: Uint8Array): TerminalFrame | undefined {
  switch (kind) {
    case kinds.alive:
      return undefined;
    case kinds.shown:
      return { kind: "shown", bytes: content };
    case kinds.quiet:
      if (content.length !== 2) break;
      return { kind: "quiet", seconds: (content[0]! << 8) | content[1]! };
    case kinds.dropped:
      if (content.length !== 0) break;
      return { kind: "dropped" };
    case kinds.ended: {
      const reason = String.fromCharCode(...content.subarray(2, 43));
      const status = (content[0]! << 8) | content[1]!;
      if (content.length > 42 || !/^[a-z_]+$/.test(reason) || (status > 255 && status !== noStatus)) break;
      return status === noStatus ? { kind: "ended", reason } : { kind: "ended", reason, status };
    }
  }
  throw new TerminalFrameError(`a frame of kind ${kind} is not one`);
}

// ---- What the page types ----------------------------------------------------------

// The most one request types, which is the server's limit (siteterminal.MaxTyped).
export const maxTyped = 16 << 10;
// The most of what a person typed that waits here. More is refused as a whole:
// half a paste is not begun. A paste that a program stops reading in the middle
// ends there (Typing.dropped).
export const maxWaiting = 1 << 20;
// The most of the screen's own answers that waits. A program can ask it for
// something without end, and must not fill the place of the keys.
export const maxAnswers = 16 << 10;
// How long to wait before the same request is sent again, when no answer came.
const waits = [300, 1000, 3000];

export interface TypedInput {
  // 1 for the first, one more for each after it. The server types the same
  // number once, so a request whose answer was lost can be sent again.
  sequence: number;
  data: Uint8Array;
  // Whether a person typed any of it. What the screen answers a program by
  // itself does not keep a terminal open.
  pressed: boolean;
  // Whether this is the first after the server dropped what was typed.
  resume: boolean;
  // The new size, or 0 and 0 when it did not change.
  columns: number;
  rows: number;
}

export interface TypingOptions {
  send: (input: TypedInput) => Promise<void>;
  // Whether a failed request never got an answer, so it is sent again.
  unanswered: (error: unknown) => boolean;
  // Typing stopped for good; nothing more is sent.
  failed: (error: unknown) => void;
  sleep?: (ms: number) => Promise<void>;
}

// Sends what is typed in order: one request at a time, and what is typed while
// it is on its way goes together in the next one.
export class Typing {
  private readonly options: TypingOptions;
  private waiting: { bytes: Uint8Array; pressed: boolean }[] = [];
  // How many bytes wait: a person's, and the screen's own answers.
  private typed = 0;
  private answers = 0;
  private resume = false;
  private size: { columns: number; rows: number } | undefined;
  private sequence = 0;
  private busy = false;
  private stopped = false;

  constructor(options: TypingOptions) { this.options = options; }

  // Types what a person typed or pasted. False when too much waits already:
  // nothing of data is typed then.
  type(data: Uint8Array): boolean {
    if (this.stopped || data.length === 0) return true;
    if (this.typed + data.length > maxWaiting) return false;
    this.typed += data.length;
    this.add(data, true);
    return true;
  }

  // Types what the screen answers a program by itself. An answer too many is
  // left out.
  answer(data: Uint8Array): void {
    if (this.stopped || data.length === 0 || this.answers + data.length > maxAnswers) return;
    this.answers += data.length;
    this.add(data, false);
  }

  private add(bytes: Uint8Array, pressed: boolean): void {
    this.waiting.push({ bytes, pressed });
    void this.run();
  }

  // The server dropped what a program did not take. What still waits here is
  // the rest of it, so it goes too; then the server is told to type again.
  dropped(): void {
    if (this.stopped) return;
    this.clear();
    this.resume = true;
    void this.run();
  }

  private clear(): void {
    this.waiting = [];
    this.typed = 0;
    this.answers = 0;
  }

  // Only the newest size is sent.
  resize(columns: number, rows: number): void {
    if (this.stopped) return;
    this.size = { columns, rows };
    void this.run();
  }

  stop(): void {
    this.stopped = true;
    this.clear();
    this.size = undefined;
  }

  private take(): TypedInput | undefined {
    if (this.stopped || (this.waiting.length === 0 && !this.size && !this.resume)) return undefined;
    const data = new Uint8Array(Math.min(this.typed + this.answers, maxTyped));
    let pressed = false;
    for (let at = 0; at < data.length;) {
      const first = this.waiting[0]!;
      const part = first.bytes.subarray(0, data.length - at);
      data.set(part, at);
      at += part.length;
      if (first.pressed) { pressed = true; this.typed -= part.length; } else this.answers -= part.length;
      if (part.length === first.bytes.length) this.waiting.shift(); else first.bytes = first.bytes.subarray(part.length);
    }
    const { columns, rows } = this.size ?? { columns: 0, rows: 0 };
    const resume = this.resume;
    this.size = undefined;
    this.resume = false;
    this.sequence += 1;
    return { sequence: this.sequence, data, pressed, resume, columns, rows };
  }

  private async run(): Promise<void> {
    if (this.busy) return;
    this.busy = true;
    try {
      for (let input = this.take(); input; input = this.take()) await this.deliver(input);
    } catch (error) {
      if (this.stopped) return;
      this.stop();
      this.options.failed(error);
    } finally {
      this.busy = false;
    }
  }

  private async deliver(input: TypedInput): Promise<void> {
    const sleep = this.options.sleep ?? ((ms: number) => new Promise<void>((done) => { setTimeout(done, ms); }));
    for (let attempt = 0; ; attempt++) {
      try {
        await this.options.send(input);
        return;
      } catch (error) {
        const wait = waits[attempt];
        if (this.stopped || wait === undefined || !this.options.unanswered(error)) throw error;
        await sleep(wait);
        if (this.stopped) throw error;
      }
    }
  }
}

// Pasted text as it may be typed: without the characters that begin an escape
// sequence. "\x1b[201~" in a copied text would end the paste for the program
// there, and what follows would run as if a person had typed it.
export const pasteText = (text: string): string => text.replaceAll("\x1b", "").replaceAll("\x9b", "");

// ---- What a screen may be --------------------------------------------------------

// The sizes the server takes (termwire.ValidSize).
export const clampSize = (columns: number, rows: number): { columns: number; rows: number } => ({
  columns: Math.min(1000, Math.max(2, Math.floor(columns) || 80)),
  rows: Math.min(500, Math.max(1, Math.floor(rows) || 24)),
});

// ---- Colours --------------------------------------------------------------------

// A colour as the browser computes it, as #rrggbb, which is what the terminal
// reads: "rgb(20, 47, 53)", or "color(srgb 0.1 0.2 0.3)" for a token that is
// mixed from two. What is see-through or in another colour space is fallback.
export function hexColor(computed: string, fallback: string): string {
  const rgb = /^rgba?\((\d{1,3})[ ,]+(\d{1,3})[ ,]+(\d{1,3})(?:[ ,/]+1(?:\.0+)?)?\)$/.exec(computed);
  const srgb = /^color\(srgb (\S+) (\S+) (\S+?)(?: \/ 1)?\)$/.exec(computed);
  const parts = rgb ? rgb.slice(1).map(Number) : srgb ? srgb.slice(1).map((part) => Math.round(Number(part) * 255)) : [];
  if (parts.length !== 3 || parts.some((part) => !(part >= 0 && part <= 255))) return fallback;
  return `#${parts.map((part) => part.toString(16).padStart(2, "0")).join("")}`;
}

// The sixteen colours programs name by number, for each theme. The first eight
// and their bright forms: black, red, green, yellow, blue, magenta, cyan, white.
export interface AnsiColors { normal: readonly string[]; bright: readonly string[] }
export const ansiColors: Record<"light" | "dark", AnsiColors> = {
  light: {
    normal: ["#142f35", "#b33838", "#1d6b3a", "#8a5a00", "#1f5fae", "#8a3f9e", "#087f6f", "#52666b"],
    bright: ["#52666b", "#9c2424", "#14552d", "#6f4800", "#174a8a", "#6e2f80", "#066357", "#142f35"],
  },
  dark: {
    normal: ["#496168", "#ffaca9", "#a5dba0", "#f2c46d", "#a3c9f7", "#e3b5f0", "#b9e5d5", "#dfe9e7"],
    bright: ["#bdd0cd", "#ffc7c5", "#c2ebbe", "#f8dba3", "#c4ddfb", "#efd2f7", "#d6f2e8", "#f4f8f7"],
  },
};
