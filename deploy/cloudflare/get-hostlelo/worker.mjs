// get.hostlelo.com: serves Sifruno's one-line installer, scripts/install/get.sh,
// so that `curl -fsSL https://get.hostlelo.com | sudo bash` runs it.
//
// The Worker holds no secret and stores nothing. It reads get.sh from GitHub
// at the commit or release tag GET_SH_REF (wrangler.toml), never at a branch,
// and serves it as plain text. With GET_SH_SHA256 set, it serves only a file
// with that SHA-256. Its response headers name the ref and the SHA-256 it
// served, so `curl -sI https://get.hostlelo.com` shows what a server would run.
//
// When it cannot serve get.sh, it answers with a short shell script that says
// why and exits 1. `curl -fsSL ... | sudo bash` would otherwise print only
// curl's status line, and bash would run an empty script and succeed.
//
// Paths: / and /get.sh serve the script; every other path redirects to the
// installation guide. No dependencies: tested with node --test
// (scripts/cloudflare-get-worker.test.mjs).

export const SCRIPT_PATH = "scripts/install/get.sh";
const SCRIPT_PATHS = new Set(["/", "/get.sh"]);
const MAX_SCRIPT_BYTES = 256 * 1024;
const EDGE_CACHE_SECONDS = 300;
const DEFAULT_REPO = "CodeWithJuber/sifruno";

const REPO_RE = /^[A-Za-z0-9-]{1,39}\/[A-Za-z0-9._-]{1,100}$/;
// A full commit SHA, or a release tag such as v0.1.0 or v0.2.0-rc.1. A branch
// name such as main is refused: anything pushed to it would run as root on
// every server that installs next.
const COMMIT_RE = /^[0-9a-f]{40}$/;
const TAG_RE = /^v[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.]+)?$/;
const SHA256_RE = /^[0-9a-f]{64}$/;

// readConfig checks the Worker's variables and says what is wrong, if
// anything, in words the error script can show.
export function readConfig(env = {}) {
  const repo = String(env.GITHUB_REPO || DEFAULT_REPO);
  const ref = String(env.GET_SH_REF || "");
  const sha256 = String(env.GET_SH_SHA256 || "").toLowerCase();
  const docs = String(env.DOCS_URL || `https://github.com/${DEFAULT_REPO}/blob/main/docs/installation.md`);
  if (!REPO_RE.test(repo)) {
    return { ok: false, docs: safeDocs(docs), reason: "The Worker's GITHUB_REPO is not an owner/name pair." };
  }
  if (!COMMIT_RE.test(ref) && !TAG_RE.test(ref)) {
    return {
      ok: false,
      docs: safeDocs(docs),
      reason: "The Worker's GET_SH_REF is not a full commit SHA or a release tag such as v0.1.0, so it serves nothing.",
    };
  }
  if (sha256 !== "" && !SHA256_RE.test(sha256)) {
    return { ok: false, docs: safeDocs(docs), reason: "The Worker's GET_SH_SHA256 is not 64 hexadecimal digits." };
  }
  return {
    ok: true,
    repo,
    ref,
    sha256,
    docs: safeDocs(docs),
    scriptURL: `https://raw.githubusercontent.com/${repo}/${ref}/${SCRIPT_PATH}`,
  };
}

function safeDocs(docs) {
  return /^https:\/\/[^\s'"`\\]+$/.test(docs) ? docs : `https://github.com/${DEFAULT_REPO}/blob/main/docs/installation.md`;
}

function hex(buffer) {
  return [...new Uint8Array(buffer)].map((b) => b.toString(16).padStart(2, "0")).join("");
}

// errorScript is what a server runs when the Worker cannot serve get.sh: it
// says why on stderr and exits 1, so nothing is installed. Every text in it
// comes from this file or from a value readConfig checked.
export function errorScript(reason, docs) {
  return [
    "#!/bin/sh",
    "# get.hostlelo.com could not serve Sifruno's installer. This script installs nothing.",
    "cat >&2 <<'SIFRUNO_GET_ERROR'",
    "get.hostlelo.com: Sifruno's installer is not available right now, so nothing was installed.",
    `  Why: ${reason}`,
    `  What to do: try again in a few minutes. To install now, build the release yourself and run its install.sh, as ${docs} describes.`,
    "SIFRUNO_GET_ERROR",
    "exit 1",
    "",
  ].join("\n");
}

function textHeaders(extra = {}) {
  return {
    "content-type": "text/plain; charset=utf-8",
    "x-content-type-options": "nosniff",
    ...extra,
  };
}

function unavailable(request, reason, docs) {
  const body = errorScript(reason, docs);
  return new Response(request.method === "HEAD" ? null : body, {
    status: 200,
    headers: textHeaders({ "cache-control": "no-store", "x-sifruno-get-error": "unavailable" }),
  });
}

export async function handle(request, env = {}, fetchImpl = fetch) {
  const url = new URL(request.url);
  if (request.method !== "GET" && request.method !== "HEAD") {
    return new Response("get.hostlelo.com answers GET and HEAD only.\n", {
      status: 405,
      headers: textHeaders({ allow: "GET, HEAD", "cache-control": "no-store" }),
    });
  }
  const config = readConfig(env);
  if (!SCRIPT_PATHS.has(url.pathname)) {
    return new Response(null, { status: 302, headers: { location: config.docs, "cache-control": "public, max-age=3600" } });
  }
  if (!config.ok) return unavailable(request, config.reason, config.docs);

  let upstream;
  try {
    upstream = await fetchImpl(config.scriptURL, {
      headers: { accept: "text/plain" },
      redirect: "follow",
      cf: { cacheEverything: true, cacheTtl: EDGE_CACHE_SECONDS },
    });
  } catch {
    return unavailable(request, "GitHub, where the installer is kept, did not answer.", config.docs);
  }
  if (upstream.status === 404) {
    return unavailable(
      request,
      `GitHub has no installer at ${config.ref}. Sifruno may have no published release yet.`,
      config.docs,
    );
  }
  if (!upstream.ok) {
    return unavailable(request, `GitHub answered HTTP ${upstream.status} for the installer.`, config.docs);
  }
  const body = new Uint8Array(await upstream.arrayBuffer());
  if (body.byteLength === 0 || body.byteLength > MAX_SCRIPT_BYTES || body[0] !== 0x23 || body[1] !== 0x21) {
    return unavailable(request, "The file GitHub sent is not the installer script.", config.docs);
  }
  const sha256 = hex(await crypto.subtle.digest("SHA-256", body));
  if (config.sha256 && sha256 !== config.sha256) {
    return unavailable(
      request,
      `The installer at ${config.ref} does not have the SHA-256 the Worker was set to serve (GET_SH_SHA256).`,
      config.docs,
    );
  }
  return new Response(request.method === "HEAD" ? null : body, {
    status: 200,
    headers: textHeaders({
      "cache-control": `public, max-age=${EDGE_CACHE_SECONDS}`,
      "content-disposition": 'inline; filename="get.sh"',
      "x-sifruno-get-ref": config.ref,
      "x-sifruno-get-sha256": sha256,
    }),
  });
}

export default {
  fetch(request, env) {
    return handle(request, env);
  },
};
