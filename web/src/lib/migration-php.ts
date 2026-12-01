// The PHP version a moved website runs here, said in the move's summary
// before anything is made (docs/migration-design.md, PHP versions). When
// that version is not installed on this server, the person chooses: install
// it first, so the site keeps its version (the server's default), or run
// the nearest installed version, which may break the site. No imports, so
// the tests load it alone.

export type PhpChoice = "install" | "nearest";

// What the server says about one site's PHP: php is the version the copy
// keeps (the old site's own when php_exact), whether it is installed here,
// and the installed version the copy runs instead with "nearest" (empty
// when no version is installed).
export interface MovePhp { php: string; php_exact: boolean; php_installed: boolean; php_nearest: string }

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const version = (v: unknown): v is string => typeof v === "string" && /^\d\.\d$/.test(v);

// parseMovePhp reads the four fields from v. A server from before PHP
// versions sends none of them, and that is undefined too: the summary then
// shows the version alone and asks nothing.
export function parseMovePhp(v: unknown): MovePhp | undefined {
  if (!object(v) || !version(v.php) || typeof v.php_exact !== "boolean" || typeof v.php_installed !== "boolean") return undefined;
  if (!(v.php_nearest === "" || version(v.php_nearest))) return undefined;
  return { php: v.php, php_exact: v.php_exact, php_installed: v.php_installed, php_nearest: v.php_nearest as string };
}

// phpLine is the summary's PHP line: the version the copy runs, what the
// old server names, and whether this server has it.
export function phpLine(p: MovePhp, source: string): string {
  const old = !source ? `The old server does not name its version, so the copy runs PHP ${p.php}.` :
    p.php_exact ? `The old site runs PHP ${p.php} (${source}).` :
    `The old server runs ${source}; this server runs 7.4 to 8.4, so the copy runs PHP ${p.php}.`;
  return `${old} ${p.php_installed ? `PHP ${p.php} is installed on this server.` : `PHP ${p.php} is not installed on this server yet.`}`;
}

// phpChoiceFor is what the move's start sends: nothing when the version is
// installed (there is nothing to choose), else the person's choice.
export function phpChoiceFor(p: MovePhp | undefined, choice: PhpChoice): PhpChoice | undefined {
  if (!p || p.php_installed) return undefined;
  return choice === "nearest" && p.php_nearest ? "nearest" : "install";
}
