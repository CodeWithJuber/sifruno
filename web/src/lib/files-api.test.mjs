// Files client checks with synthetic answers and fetch responses; no server or state.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import test from "node:test";

const moduleURL = (source) => `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(source, { mode: "transform" })).toString("base64")}`;
const sitesURL = moduleURL(readFileSync(new URL("./sites-api.ts", import.meta.url), "utf8"));
const formatURL = moduleURL(readFileSync(new URL("./format.ts", import.meta.url), "utf8"));
const api = await import(moduleURL(readFileSync(new URL("./files-api.ts", import.meta.url), "utf8").replace('"./sites-api"', JSON.stringify(sitesURL)).replaceAll('"./format"', JSON.stringify(formatURL))));

const accountId = "0123456789abcdef0123456789abcdef";
const when = "2026-11-24T10:00:00.5Z";
const file = (change = {}) => ({ name: "index.php", type: "file", size: 12, mode: "0644", modified: when, version: "0123456789abcdef", ...change });
const folder = (change = {}) => ({ name: "wp-content", type: "folder", size: 0, mode: "0755", modified: when, ...change });
const session = { authenticated: true, csrf_token: "c".repeat(43), expires_at: "2026-11-24T10:15:00Z" };
const json = (value, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });

async function withFetch(mock, operation) {
  const original = globalThis.fetch; globalThis.fetch = mock;
  try { await operation(); } finally { globalThis.fetch = original; }
}

test("names and paths follow the server's rules", () => {
  for (const good of ["index.php", ".htaccess", "a b", "café.txt", "...", "x".repeat(255)]) assert.equal(api.checkName(good), undefined, good);
  for (const bad of ["", ".", "..", "a/b", "a\nb", "a\u0000b", "a\u007fb", "a\u0085b", "x".repeat(256), "é".repeat(128), "\ud800x"]) assert.ok(api.checkName(bad), JSON.stringify(bad));
  assert.equal(api.validPath(""), true);
  assert.equal(api.validPath("public_html/wp-content/uploads"), true);
  for (const bad of ["/etc", "../x", "a//b", "a/", "a/./b", "a/../b", "a\u0000", Array(65).fill("a").join("/"), "a/".repeat(400) + "b"]) assert.equal(api.validPath(bad), false, bad);
  assert.equal(api.joinPath("", "public_html"), "public_html");
  assert.equal(api.joinPath("public_html", "index.php"), "public_html/index.php");
  assert.equal(api.parentPath("public_html/wp-content"), "public_html");
  assert.equal(api.parentPath("public_html"), "");
  assert.equal(api.baseName("public_html/index.php"), "index.php");
  assert.deepEqual(api.pathTrail("public_html/wp-content"), [{ name: "Home folder", path: "" }, { name: "public_html", path: "public_html" }, { name: "wp-content", path: "public_html/wp-content" }]);
  assert.equal(api.wellFormed("a😀b"), true);
  assert.equal(api.wellFormed("a\ud83db"), false);
  assert.equal(api.wellFormed("\ude00"), false);
});

test("sizes, modes and dates read plainly", () => {
  // sizeLabel is lib/format's formatBytes now (format.test.mjs covers it).
  const point = new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 }).format(1.5);
  assert.equal(api.sizeLabel(0), "0\u00a0B");
  assert.equal(api.sizeLabel(1), "1\u00a0B");
  assert.equal(api.sizeLabel(1536), `${point}\u00a0KB`);
  assert.equal(api.sizeLabel(64 << 20), "64\u00a0MB");
  assert.equal(api.modeLabel("0644"), "rw-r--r--");
  assert.equal(api.modeLabel("0750"), "rwxr-x---");
  const p = api.permissionsOf("0640");
  assert.deepEqual(p.owner, { read: true, write: true, execute: false });
  assert.deepEqual(p.others, { read: false, write: false, execute: false });
  assert.equal(api.modeOf({ ...p, others: { read: true, write: false, execute: false } }), "0644");
  // setuid is shown, never set: permissions drop it.
  assert.equal(api.specialBits("4755"), true);
  assert.equal(api.modeOf(api.permissionsOf("4755")), "0755");
  assert.match(api.modifiedLabel(when, "en"), /2026/);
  assert.equal(api.modifiedLabel("not a date", "en"), "Unknown");
  const sorted = api.sortEntries([file({ name: "b.txt" }), folder({ name: "z" }), file({ name: "a10.txt" }), file({ name: "a9.txt" })], "en").map((e) => e.name);
  assert.deepEqual(sorted, ["z", "a9.txt", "a10.txt", "b.txt"]);
});

test("actions follow the entry and the site's state", () => {
  const all = api.actionsFor(file(), "public_html/index.php", true);
  assert.deepEqual(all, { open: false, edit: true, download: true, rename: true, move: true, permissions: true, remove: true });
  assert.equal(api.actionsFor(file({ size: api.maxTextBytes + 1 }), "a", true).edit, false);
  const link = api.actionsFor({ name: "shadow", type: "link", size: 0, mode: "0777", modified: when }, "shadow", true);
  assert.deepEqual(link, { open: false, edit: false, download: false, rename: true, move: true, permissions: false, remove: true });
  const readOnly = api.actionsFor(folder(), "public_html/wp-content", false);
  assert.deepEqual(readOnly, { open: true, edit: false, download: false, rename: false, move: false, permissions: false, remove: false });
  const own = api.actionsFor(folder({ name: "public_html" }), "public_html", true);
  assert.equal(own.remove || own.rename || own.move || own.permissions, false);
  // A folder the server reports locked (OpenLiteSpeed's .lsns) opens, and
  // nothing else.
  const lsns = api.actionsFor(folder({ name: ".lsns", locked: "OpenLiteSpeed's working folder." }), ".lsns", true);
  assert.deepEqual(lsns, { open: true, edit: false, download: false, rename: false, move: false, permissions: false, remove: false });
});

test("permissions read in words beside the mode", () => {
  assert.equal(api.modeWords("0644", "file"), "Owner can read and write; others can read");
  assert.equal(api.modeWords("0755", "folder"), "Owner can read, write and open; others can read and open");
  assert.equal(api.modeWords("0750", "folder"), "Owner can read, write and open; group can read and open; others have no access");
  assert.equal(api.modeWords("0600", "file"), "Owner can read and write; others have no access");
  assert.equal(api.modeWords("0700", "file"), "Owner can read, write and run; others have no access");
  assert.equal(api.modeWords("0444", "file"), "Owner can read; others can read");
  assert.equal(api.modeWords("0000", "file"), "No one has access");
  assert.equal(api.modeWords("0070", "folder"), "Owner has no access; group can read, write and open; others have no access");
  assert.equal(api.modeWords("0777", "link"), "Set by what the link points to");
});

test("answers outside the contract are refused", () => {
  assert.deepEqual(api.parseEntry(file()), file());
  assert.equal("extra" in api.parseEntry(file({ extra: 1 })), false);
  for (const bad of [file({ name: "../x" }), file({ name: "a/b" }), file({ type: "device" }), file({ size: -1 }), file({ size: 1.5 }), file({ mode: "644" }), file({ modified: "soon" }), file({ version: undefined }), file({ version: "XYZ" }), folder({ size: 4096 }), folder({ version: "0123456789abcdef" })]) {
    assert.equal(api.parseEntry(bad), undefined, JSON.stringify(bad));
  }
  // A lock's reason is one short line, kept as the server words it.
  assert.equal(api.parseEntry(folder({ name: ".lsns", locked: "OpenLiteSpeed's working folder." })).locked, "OpenLiteSpeed's working folder.");
  for (const locked of ["", 7, "x".repeat(301), "two\nlines"]) assert.equal(api.parseEntry(folder({ locked })), undefined, JSON.stringify(locked));
  assert.equal(api.parseFolder({ path: ".lsns", entries: [], skipped: 0, truncated: false, locked: "OpenLiteSpeed's working folder." }, ".lsns").locked, "OpenLiteSpeed's working folder.");
  const list = { $schema: "x", path: "public_html", entries: [file(), folder()], skipped: 1, truncated: false };
  assert.equal(api.parseFolder(list, "public_html").entries.length, 2);
  assert.equal("locked" in api.parseFolder(list, "public_html"), false);
  assert.equal(api.parseFolder(list, ""), undefined, "an answer about another folder");
  assert.equal(api.parseFolder({ ...list, entries: [file(), file()] }, "public_html"), undefined, "a name twice");
  assert.equal(api.parseFolder({ ...list, skipped: -1 }, "public_html"), undefined);
  const content = "<?php echo 'é';";
  const text = { path: "public_html/index.php", file: file({ size: new TextEncoder().encode(content).length }), content };
  assert.equal(api.parseFileText(text, "public_html/index.php").content, content);
  assert.equal(api.parseFileText({ ...text, file: file({ size: 3 }) }, "public_html/index.php"), undefined, "content and size disagree");
  assert.equal(api.parseFileText(text, "public_html/other.php"), undefined, "another file's content");
});

test("editor text is checked before it is sent", () => {
  assert.equal(api.checkText("<?php\necho 1;\n"), undefined);
  assert.ok(api.checkText("a\u0000b"));
  assert.ok(api.checkText("\ud800"));
  assert.ok(api.checkText("a".repeat(api.maxTextBytes + 1)));
});

test("a folder is listed with its path in the query, and refusals send nothing", async () => {
  const calls = [];
  await withFetch(async (url, init) => {
    calls.push([url, init.method]);
    return json({ path: "public_html/wp content", entries: [folder()], skipped: 0, truncated: false });
  }, async () => {
    const got = await api.listFolder(accountId, "public_html/wp content");
    assert.equal(got.entries[0].name, "wp-content");
    await assert.rejects(api.listFolder(accountId, "../etc"), (e) => e instanceof api.FilesApiError && e.status === 0 && /nothing was sent/.test(e.technical));
    await assert.rejects(api.listFolder("nope", ""), api.FilesApiError);
  });
  assert.deepEqual(calls, [[`/api/v1/websites/sites/${accountId}/files?path=public_html%2Fwp%20content`, "GET"]]);
});

test("a save sends the version it opened, with the session's CSRF token", async () => {
  const sent = [];
  await withFetch(async (url, init) => {
    sent.push({ url, init });
    if (url === "/api/v1/session") return json(session);
    return json(file({ version: "fedcba9876543210" }));
  }, async () => {
    const saved = await api.saveText(accountId, "public_html/index.php", "<?php echo 2;", "0123456789abcdef");
    assert.equal(saved.version, "fedcba9876543210");
  });
  const post = sent[1];
  assert.equal(post.url, `/api/v1/websites/sites/${accountId}/files/save`);
  assert.equal(post.init.method, "POST");
  assert.equal(post.init.headers["X-CSRF-Token"], session.csrf_token);
  assert.deepEqual(JSON.parse(post.init.body), { path: "public_html/index.php", content: "<?php echo 2;", expected_version: "0123456789abcdef" });
});

test("the server's explanation is passed on with its word under technical details", async () => {
  await withFetch(async (url) => {
    if (url === "/api/v1/session") return json(session);
    return json({ title: "Conflict", status: 409, detail: "The file changed after you opened it, so your version was not saved.", errors: [{ message: "account service: file operation failed: changed" }] }, 409);
  }, async () => {
    await assert.rejects(api.saveText(accountId, "a.txt", "x", "0123456789abcdef"), (e) => {
      assert.equal(e.message, "The file was not saved.");
      assert.match(e.why, /changed after you opened it/);
      assert.equal(e.next, "");
      assert.match(e.technical, /HTTP 409 \(Conflict\); account service: file operation failed: changed/);
      return true;
    });
  });
  // A token refusal carries {error, message}.
  await withFetch(async () => json({ error: "token_not_allowed", message: "An API token cannot use this part of the panel API." }, 403), async () => {
    await assert.rejects(api.listFolder(accountId, ""), (e) => /API token/.test(e.why));
  });
  // An answer the panel cannot read leaves a change's outcome open.
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({ name: "../x" }), async () => {
    await assert.rejects(api.makeFolder(accountId, "new"), (e) => e.message === "The panel could not confirm the change.");
  });
});

test("permissions and downloads", async () => {
  await assert.rejects(api.setPermissions(accountId, "a", "4755"), api.FilesApiError);
  assert.equal(api.downloadURL(accountId, "public_html/my file.zip"), `/api/v1/websites/sites/${accountId}/files/download?path=public_html%2Fmy%20file.zip`);
});

test("modifiedLabel builds one date formatter per locale, not one per name", () => {
  const Real = Intl.DateTimeFormat;
  let built = 0;
  Intl.DateTimeFormat = function (...args) { built += 1; return new Real(...args); };
  try {
    for (let i = 0; i < 2000; i += 1) api.modifiedLabel("2026-11-30T10:00:00Z", "en-GB");
  } finally {
    Intl.DateTimeFormat = Real;
  }
  assert.ok(built <= 1, `built ${built} formatters for 2000 names`);
});

// next is the admin's step and may name the server; customerNext is the part
// a customer's own login can do, and the screen adds who to ask.
test("a failure the server did not explain carries the admin's step and the customer's own step", async () => {
  const serverWords = /Sifruno|service log|server's load|account service|[Pp]anel helper/;
  const unexplained = (status) => async (url) => url === "/api/v1/session" ? json(session) : new Response("<html>error</html>", { status });
  await withFetch(unexplained(503), async () => {
    await assert.rejects(api.listFolder(accountId, ""), (e) => {
      assert.equal(e.why, "A part of the server that this needs is not available right now.");
      assert.match(e.next, /check the Sifruno services on this server/);
      assert.equal(e.customerNext, "Try again in a minute.");
      assert.match(e.technical, /returned HTTP 503; no detail from the server; HTTP 503 here usually means the account service is not running$/);
      assert.doesNotMatch(`${e.message} ${e.why} ${e.customerNext}`, serverWords);
      return true;
    });
    // A change's step is the same for both: look before trying again.
    await assert.rejects(api.makeFolder(accountId, "new"), (e) => e.next === "Reload the folder to see it as it is now, then try again." && e.customerNext === e.next);
  });
  await withFetch(unexplained(500), async () => {
    await assert.rejects(api.listFolder(accountId, ""), (e) => {
      assert.match(e.next, /check the Sifruno service log/);
      assert.equal(e.customerNext, "Try again.");
      return true;
    });
  });
  await withFetch(async () => { throw new TypeError("fetch failed"); }, async () => {
    await assert.rejects(api.listFolder(accountId, ""), (e) => {
      assert.match(e.next, /Check that Sifruno is running/);
      assert.equal(e.customerNext, "Check that this computer is online, then try again.");
      return true;
    });
  });
  await withFetch(async () => json({ entries: "none" }), async () => {
    await assert.rejects(api.listFolder(accountId, ""), (e) => /different versions/.test(e.next) && e.customerNext === "Reload the page.");
  });
});

test("a step that suits both readers has no separate customer step", async () => {
  // The panel's own words for a refusal: nothing in them names the server's parts.
  for (const status of [401, 403, 404, 409, 413]) {
    await withFetch(async () => new Response("", { status }), async () => {
      await assert.rejects(api.listFolder(accountId, ""), (e) => e.status === status && e.next !== "" && e.customerNext === undefined);
    });
  }
  // The server's own explanation is passed on as it is.
  await withFetch(async () => json({ title: "Service Unavailable", status: 503, detail: "The website is being restored. Try again when the restore has finished." }, 503), async () => {
    await assert.rejects(api.listFolder(accountId, ""), (e) => {
      assert.match(e.why, /being restored/);
      assert.equal(e.next, ""); assert.equal(e.customerNext, undefined);
      assert.doesNotMatch(e.technical, /no detail from the server/);
      return true;
    });
  });
});

// A move is the rename route with the same name in another folder
// (internal/api/website_files.go rename-website-file; internal/sitefiles rename).
test("a move checks what the panel can know before sending", () => {
  assert.equal(api.typedFolder(" /public_html/images/ "), "public_html/images");
  assert.equal(api.typedFolder("/"), "");
  assert.equal(api.typedFolder(""), "");
  assert.equal(api.typedFolder("a/../b"), undefined);
  assert.equal(api.typedFolder("a//b"), undefined);
  assert.equal(api.folderLabel(""), "the home folder");
  assert.equal(api.folderLabel("public_html/images"), "/public_html/images");
  const from = "public_html/photo.jpg";
  assert.match(api.checkMove(from, "public_html").why, /already in \/public_html/);
  assert.match(api.checkMove("public_html/wp-content", "public_html/wp-content/uploads").why, /inside wp-content itself/);
  assert.match(api.checkMove("public_html/wp-content", "public_html/wp-content").why, /inside wp-content itself/);
  // A sibling whose name starts the same is not inside it.
  assert.equal(api.checkMove("public_html/wp", "public_html/wp-content"), undefined);
  assert.match(api.checkMove(from, ".lsns").why, /locked/);
  assert.match(api.checkMove(from, ".lsns/tmp").why, /locked/);
  assert.match(api.checkMove(from, "x", undefined, "Kept by the platform.").why, /locked: Kept by the platform\./);
  const clash = api.checkMove(from, "public_html/images", new Set(["photo.jpg"]));
  assert.match(clash.why, /already has a file or folder named photo\.jpg/);
  assert.match(clash.next, /Choose another folder/);
  assert.equal(api.checkMove(from, "public_html/images", new Set(["other.jpg"])), undefined);
  assert.equal(api.checkMove(from, ""), undefined);
  assert.match(api.checkMove(from, Array(64).fill("a").join("/")).why, /too long or too deep/);
});

test("a move says what happens and what it changes", () => {
  assert.equal(api.moveSummary("photo.jpg", "public_html/images"), "Move photo.jpg to /public_html/images.");
  assert.equal(api.moveSummary("notes.txt", ""), "Move notes.txt to the home folder.");
  assert.deepEqual(api.moveEffects({ type: "file" }, "public_html/a.jpg", "public_html/images"), ["Links to it by its old address, in pages or code, stop working."]);
  assert.match(api.moveEffects({ type: "link" }, "a", "b")[0], /link itself moves/);
  assert.match(api.moveEffects({ type: "file" }, "public_html/a.zip", "backups").join(" "), /no longer serves it/);
  assert.match(api.moveEffects({ type: "file" }, "backups/a.zip", "public_html").join(" "), /website's address/);
});

test("a move sends the rename route with the same name in the new folder", async () => {
  const sent = [];
  await withFetch(async (url, init = {}) => {
    if (url === "/api/v1/session") return json(session);
    sent.push({ url, method: init.method, body: JSON.parse(init.body), csrf: init.headers["X-CSRF-Token"] });
    return json(file({ name: "photo.jpg" }));
  }, async () => {
    const entry = await api.moveEntry(accountId, "public_html/photo.jpg", "public_html/images/2026");
    assert.equal(entry.name, "photo.jpg");
  });
  assert.deepEqual(sent, [{ url: `/api/v1/websites/sites/${accountId}/files/rename`, method: "POST", body: { path: "public_html/photo.jpg", to: "public_html/images/2026/photo.jpg" }, csrf: "c".repeat(43) }]);
  // A clash the listing shows is refused before anything is sent.
  let calls = 0;
  await withFetch(async () => { calls += 1; return json(session); }, async () => {
    await assert.rejects(api.moveEntry(accountId, "public_html/photo.jpg", "public_html/images", { taken: new Set(["photo.jpg"]) }), (e) => {
      assert.equal(e.message, "Nothing was moved.");
      assert.match(e.technical, /nothing was sent/);
      return true;
    });
  });
  assert.equal(calls, 0);
  // The server's refusal is passed on in its own words.
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({ title: "Conflict", status: 409, detail: "A file or folder with that name is already there, so nothing was replaced. Choose another name, or delete the other one first." }, 409), async () => {
    await assert.rejects(api.moveEntry(accountId, "a.txt", "b"), (e) => e.message === "Nothing was moved." && /already there/.test(e.why) && e.status === 409);
  });
  // An answer under another name leaves the outcome open.
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json(file({ name: "other.txt" })), async () => {
    await assert.rejects(api.moveEntry(accountId, "a.txt", "b"), (e) => e.message === "The panel could not confirm the change.");
  });
});

// Extract (internal/api/website_files.go extract-website-archive): one POST,
// a count of what was written, and nothing sent when the panel can already
// tell the request is wrong.
const extracted = (change = {}) => ({ $schema: "http://localhost/schemas/WebsiteFileExtracted.json", path: "public_html/shop", new_folder: true, files: 214, folders: 31, replaced: 0, bytes: 1048576, links: 2, special: 0, unusable: 0, not_placed: 0, denied: 0, ...change });

test("an extract sends the archive, the folder and the overwrite choice", async () => {
  const sent = [];
  await withFetch(async (url, init = {}) => {
    if (url === "/api/v1/session") return json(session);
    sent.push({ url, method: init.method, body: JSON.parse(init.body), csrf: init.headers["X-CSRF-Token"] });
    return json(extracted({ path: JSON.parse(init.body).to }));
  }, async () => {
    const result = await api.extractArchive(accountId, "public_html/shop.zip", "public_html/shop", false);
    assert.deepEqual(result, { path: "public_html/shop", new_folder: true, files: 214, folders: 31, replaced: 0, bytes: 1048576, links: 2, special: 0, unusable: 0, not_placed: 0, denied: 0 });
    const home = await api.extractArchive(accountId, "site.tgz", "", true);
    assert.equal(home.path, "");
  });
  assert.deepEqual(sent[0], { url: `/api/v1/websites/sites/${accountId}/files/extract`, method: "POST", body: { path: "public_html/shop.zip", to: "public_html/shop", overwrite: false }, csrf: "c".repeat(43) });
  assert.deepEqual(sent[1].body, { path: "site.tgz", to: "", overwrite: true });
  // An extract may take as long as an upload: the server allows 16 minutes.
  assert.ok(api.extractTimeoutMs > 16 * 60 * 1000);
  assert.equal(api.whatFailed.extract, "Nothing was extracted.");
});

test("an extract the panel can already tell is wrong sends nothing", async () => {
  let calls = 0;
  await withFetch(async () => { calls += 1; return json(session); }, async () => {
    const cases = [
      ["not a website", "x", "a.zip", "a"],
      ["not an archive", accountId, "public_html/notes.txt", "public_html/notes"],
      ["a .gz alone", accountId, "dump.sql.gz", "dump"],
      ["no archive", accountId, "", "a"],
      ["the archive itself", accountId, "a.zip", "a.zip"],
      ["inside the archive", accountId, "a.zip", "a.zip/x"],
      ["a broken folder", accountId, "a.zip", "a//b"],
      ["outside the home", accountId, "a.zip", "/etc"],
      ["the locked folder", accountId, "a.zip", ".lsns/a"],
    ];
    for (const [why, id, path, to] of cases) {
      await assert.rejects(api.extractArchive(id, path, to, false), (e) => {
        assert.equal(e.message, "Nothing was extracted.", why);
        assert.ok(e.why.length > 20, why);
        assert.match(e.technical, /nothing was sent$/, why);
        return true;
      });
    }
    await assert.rejects(api.extractArchive(accountId, "public_html/notes.txt", "public_html", false), (e) => /\.zip, \.tar, \.tar\.gz and \.tgz/.test(e.why));
  });
  assert.equal(calls, 0);
});

test("an extract's refusal is passed on in the server's words", async () => {
  const detail = "Some files in the archive are already in that folder, so nothing was extracted and nothing was replaced. Tick \"Replace files that are already there\" to replace them, or extract into a new folder.";
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({ title: "Conflict", status: 409, detail, errors: [{ message: "account service: file operation failed: exists" }] }, 409), async () => {
    await assert.rejects(api.extractArchive(accountId, "public_html/shop.zip", "public_html", false), (e) => {
      assert.equal(e.message, "Nothing was extracted.");
      assert.equal(e.status, 409);
      assert.equal(e.why, detail);
      assert.equal(e.next, "");
      assert.match(e.technical, /^POST \/api\/v1\/websites\/sites\/[0-9a-f]{32}\/files\/extract returned HTTP 409 \(Conflict\); account service: file operation failed: exists$/);
      return true;
    });
  });
});

test("an extract's answer that does not add up leaves the outcome open", async () => {
  const bad = [
    extracted({ path: "public_html/other" }),
    extracted({ files: -1 }),
    extracted({ folders: 1.5 }),
    extracted({ replaced: 215 }),
    extracted({ bytes: "1" }),
    extracted({ new_folder: "yes" }),
    extracted({ links: undefined }),
    extracted({ denied: undefined }),
    extracted({ denied: -2 }),
    "Extracted",
    [],
  ];
  for (const value of bad) {
    await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json(value), async () => {
      await assert.rejects(api.extractArchive(accountId, "public_html/shop.zip", "public_html/shop", false), (e) => {
        assert.equal(e.message, "The panel could not confirm the change.", JSON.stringify(value));
        assert.equal(e.next, "Reload the folder to see it as it is now, then try again.");
        return true;
      });
    });
  }
  // Replaced files are only counted when replacing was asked for.
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json(extracted({ replaced: 3 })), async () => {
    await assert.rejects(api.extractArchive(accountId, "public_html/shop.zip", "public_html/shop", false), (e) => e.message === "The panel could not confirm the change.");
    assert.equal((await api.extractArchive(accountId, "public_html/shop.zip", "public_html/shop", true)).replaced, 3);
  });
});

// Compress (internal/api/website_files.go compress-website-files): one POST
// that packs a folder, or names ticked in one folder, into a new .zip beside
// them, and nothing sent when the panel can already tell the request is wrong.
const compressed = (change = {}) => ({ $schema: "http://localhost/schemas/WebsiteFileCompressed.json", path: "public_html/site.zip", files: 214, folders: 31, bytes: 40 << 20, size: 13002342, links: 2, special: 0, locked: 0, unusable: 0, ...change });

test("a compress sends the folder, or the ticked names, and the .zip", async () => {
  const sent = [];
  await withFetch(async (url, init = {}) => {
    if (url === "/api/v1/session") return json(session);
    sent.push({ url, method: init.method, body: JSON.parse(init.body), csrf: init.headers["X-CSRF-Token"] });
    return json(compressed({ path: JSON.parse(init.body).to }));
  }, async () => {
    const result = await api.compressFiles(accountId, "public_html/site", undefined, "public_html/site.zip");
    assert.deepEqual(result, { path: "public_html/site.zip", files: 214, folders: 31, bytes: 40 << 20, size: 13002342, links: 2, special: 0, locked: 0, unusable: 0 });
    const ticked = await api.compressFiles(accountId, "", ["public_html", "notes.txt"], "files.zip");
    assert.equal(ticked.path, "files.zip");
  });
  assert.deepEqual(sent[0], { url: `/api/v1/websites/sites/${accountId}/files/compress`, method: "POST", body: { path: "public_html/site", to: "public_html/site.zip" }, csrf: "c".repeat(43) });
  assert.deepEqual(sent[1].body, { path: "", names: ["public_html", "notes.txt"], to: "files.zip" });
  // A compress may take as long as an extract: the server allows 16 minutes.
  assert.ok(api.compressTimeoutMs > 16 * 60 * 1000);
  assert.equal(api.whatFailed.compress, "Nothing was compressed.");
  assert.equal(api.maxCompressNames, 1000);
  assert.equal(api.maxCompressNameBytes, 32 << 10);
});

test("a compress the panel can already tell is wrong sends nothing", async () => {
  let calls = 0;
  const most = Array.from({ length: 1000 }, (_, i) => `n${i}`);
  await withFetch(async () => { calls += 1; return json(session); }, async () => {
    const cases = [
      ["not a website", "x", "public_html/site", undefined, "public_html/site.zip"],
      ["not a .zip", accountId, "public_html/site", undefined, "public_html/site.tar.gz"],
      ["no name before .zip", accountId, "public_html/site", undefined, "public_html/site/.zip/x"],
      ["not beside the folder", accountId, "public_html/site", undefined, "site.zip"],
      ["inside the folder", accountId, "public_html/site", undefined, "public_html/site/site.zip"],
      ["the folder itself", accountId, "public_html/site.zip", undefined, "public_html/site.zip"],
      ["the home", accountId, "", undefined, "home.zip"],
      ["not among the ticked", accountId, "public_html", ["a"], "a.zip"],
      ["nothing ticked", accountId, "public_html", [], "public_html/a.zip"],
      ["an empty name", accountId, "public_html", [""], "public_html/a.zip"],
      ["a path as a name", accountId, "public_html", ["a/b"], "public_html/a.zip"],
      ["a name twice", accountId, "public_html", ["a", "a"], "public_html/a.zip"],
      ["the .zip ticked", accountId, "public_html", ["a.zip"], "public_html/a.zip"],
      ["too many ticked", accountId, "public_html", [...most, "one more"], "public_html/a.zip"],
      ["too many bytes", accountId, "public_html", Array.from({ length: 200 }, (_, i) => `${"x".repeat(200)}${i}`), "public_html/a.zip"],
      ["the locked folder", accountId, ".lsns/tmp", undefined, ".lsns/tmp.zip"],
      ["ticked in the locked folder", accountId, ".lsns", ["tmp"], ".lsns/tmp.zip"],
      ["outside the home", accountId, "../x", undefined, "x.zip"],
    ];
    for (const [why, id, path, names, to] of cases) {
      await assert.rejects(api.compressFiles(id, path, names, to), (e) => {
        assert.equal(e.message, "Nothing was compressed.", why);
        assert.ok(e.why.length > 20, why);
        assert.match(e.technical, /nothing was sent$/, why);
        return true;
      });
    }
    await assert.rejects(api.compressFiles(accountId, "public_html/site", undefined, "public_html/site.tar"), (e) => /end in \.zip/.test(e.why));
  });
  assert.equal(calls, 0);
  // The most names a compress takes are sent.
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json(compressed({ path: "public_html/a.zip" })), async () => {
    assert.equal((await api.compressFiles(accountId, "public_html", most, "public_html/a.zip")).files, 214);
  });
});

test("a compress's refusal is passed on in the server's words", async () => {
  const detail = "A file or folder with the .zip's name is already there, or one was made with that name while the files were compressed, so no .zip was made and nothing was replaced. Choose another name for the .zip.";
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({ title: "Conflict", status: 409, detail, errors: [{ message: "account service: file operation failed: exists" }] }, 409), async () => {
    await assert.rejects(api.compressFiles(accountId, "public_html/site", undefined, "public_html/site.zip"), (e) => {
      assert.equal(e.message, "Nothing was compressed.");
      assert.equal(e.status, 409);
      assert.equal(e.why, detail);
      assert.equal(e.next, "");
      assert.match(e.technical, /^POST \/api\/v1\/websites\/sites\/[0-9a-f]{32}\/files\/compress returned HTTP 409 \(Conflict\); account service: file operation failed: exists$/);
      return true;
    });
  });
});

test("a compress's answer that does not add up leaves the outcome open", async () => {
  const bad = [
    compressed({ path: "public_html/other.zip" }),
    compressed({ files: -1 }),
    compressed({ folders: 1.5 }),
    compressed({ bytes: "1" }),
    compressed({ size: 21 }),
    compressed({ links: undefined }),
    compressed({ unusable: undefined }),
    compressed({ locked: 2 }),
    compressed({ locked: 1 }),
    "Compressed",
    [],
  ];
  for (const value of bad) {
    await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json(value), async () => {
      await assert.rejects(api.compressFiles(accountId, "public_html/site", undefined, "public_html/site.zip"), (e) => {
        assert.equal(e.message, "The panel could not confirm the change.", JSON.stringify(value));
        assert.equal(e.next, "Reload the folder to see it as it is now, then try again.");
        return true;
      });
    });
  }
  // .lsns is counted only when it was ticked in the home.
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json(compressed({ path: "files.zip", locked: 1 })), async () => {
    assert.equal((await api.compressFiles(accountId, "", ["public_html", ".lsns"], "files.zip")).locked, 1);
  });
});

// Copy (internal/api/website_files.go copy-website-files): one POST that
// copies names ticked in one folder into another, and nothing sent when the
// panel can already tell the request is wrong.
const copied = (change = {}) => ({ $schema: "http://localhost/schemas/WebsiteFileCopied.json", to: "backup", files: 2, folders: 1, bytes: 19, links: 1, special: 0, unusable: 0, ...change });

test("a copy sends the folder, the ticked names and the destination", async () => {
  const sent = [];
  await withFetch(async (url, init = {}) => {
    if (url === "/api/v1/session") return json(session);
    sent.push({ url, method: init.method, body: JSON.parse(init.body), csrf: init.headers["X-CSRF-Token"] });
    return json(copied({ to: JSON.parse(init.body).to }));
  }, async () => {
    const result = await api.copyFiles(accountId, "public_html", ["blog"], "backup");
    assert.deepEqual(result, { to: "backup", files: 2, folders: 1, bytes: 19, links: 1, special: 0, unusable: 0 });
    assert.equal((await api.copyFiles(accountId, "public_html/blog", ["index.php", "css"], "")).to, "");
  });
  assert.deepEqual(sent[0], { url: `/api/v1/websites/sites/${accountId}/files/copy`, method: "POST", body: { path: "public_html", names: ["blog"], to: "backup" }, csrf: "c".repeat(43) });
  assert.deepEqual(sent[1].body, { path: "public_html/blog", names: ["index.php", "css"], to: "" });
  assert.ok(api.copyTimeoutMs > 16 * 60 * 1000);
  assert.equal(api.whatFailed.copy, "Nothing was copied.");
});

test("a copy the panel can already tell is wrong sends nothing", async () => {
  let calls = 0;
  const most = Array.from({ length: 1000 }, (_, i) => `n${i}`);
  await withFetch(async () => { calls += 1; return json(session); }, async () => {
    const cases = [
      ["not a website", "x", "public_html", ["blog"], "backup"],
      ["nothing ticked", accountId, "public_html", [], "backup"],
      ["an empty name", accountId, "public_html", [""], "backup"],
      ["a path as a name", accountId, "public_html", ["a/b"], "backup"],
      ["a name twice", accountId, "public_html", ["a", "a"], "backup"],
      ["too many ticked", accountId, "public_html", [...most, "one more"], "backup"],
      ["the same folder", accountId, "public_html", ["blog"], "public_html"],
      ["into itself", accountId, "public_html", ["blog"], "public_html/blog"],
      ["into its own folder", accountId, "public_html", ["blog"], "public_html/blog/css"],
      ["out of .lsns", accountId, ".lsns", ["tmp"], "backup"],
      ["into .lsns", accountId, "public_html", ["blog"], ".lsns/tmp"],
      [".lsns ticked in the home", accountId, "", [".lsns"], "backup"],
      ["a .lsns into the home", accountId, "public_html/old", [".lsns"], ""],
      ["outside the home", accountId, "public_html", ["blog"], "../x"],
    ];
    for (const [why, id, path, names, to] of cases) {
      await assert.rejects(api.copyFiles(id, path, names, to), (e) => {
        assert.equal(e.message, "Nothing was copied.", why);
        assert.ok(e.why.length > 20, why);
        assert.match(e.technical, /nothing was sent$/, why);
        return true;
      });
    }
  });
  assert.equal(calls, 0);
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json(copied({ files: 1000 })), async () => {
    assert.equal((await api.copyFiles(accountId, "public_html", most, "backup")).files, 1000);
  });
});

test("a copy's refusal is passed on in the server's words", async () => {
  const detail = 'Nothing was copied and nothing was replaced: "notes.txt" is already in the folder you chose. Rename or delete it there first, or copy into another folder.';
  await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json({ title: "Conflict", status: 409, detail, errors: [{ message: "account service: file operation failed: exists" }] }, 409), async () => {
    await assert.rejects(api.copyFiles(accountId, "public_html", ["notes.txt"], "backup"), (e) => {
      assert.equal(e.message, "Nothing was copied.");
      assert.equal(e.status, 409);
      assert.equal(e.why, detail);
      assert.match(e.technical, /files\/copy returned HTTP 409 \(Conflict\); account service: file operation failed: exists$/);
      return true;
    });
  });
});

test("a copy's answer that does not add up leaves the outcome open", async () => {
  const bad = [copied({ to: "other" }), copied({ files: -1 }), copied({ folders: 1.5 }), copied({ bytes: "1" }), copied({ links: undefined }),
    copied({ files: 0, folders: 0, links: 0 }), copied({ files: 0, bytes: 5 }), "Copied", []];
  for (const value of bad) {
    await withFetch(async (url) => url === "/api/v1/session" ? json(session) : json(value), async () => {
      await assert.rejects(api.copyFiles(accountId, "public_html", ["blog"], "backup"), (e) => {
        assert.equal(e.message, "The panel could not confirm the change.", JSON.stringify(value));
        return true;
      });
    });
  }
});

test("a place without a Try again asks a busy website's folder again, a few times", async () => {
  const folder = { path: "", entries: [], skipped: 0, truncated: false };
  const answers = (list, asked) => async () => { asked.n++; const next = list.shift(); if (next instanceof Error) throw next; return new Response(JSON.stringify(next === 200 ? folder : { title: "x", status: next, detail: "The website is busy." }), { status: next }); };
  const waits = [1, 1, 1];
  for (const [list, asked, status] of [
    [[409, 503, 200], 3, 200], // busy, no answer, then the folder
    [[new TypeError("offline"), 200], 2, 200],
    [[409, 409, 409, 409, 200], 4, 409], // the last failure is told
    [[404, 200], 1, 404], // not a matter of waiting
    [[401, 200], 1, 401],
  ]) {
    const seen = { n: 0 };
    await withFetch(answers([...list], seen), async () => {
      if (status === 200) assert.deepEqual((await api.listFolderAgain(accountId, "", { waits })).entries, []);
      else await assert.rejects(api.listFolderAgain(accountId, "", { waits }), (e) => e instanceof api.FilesApiError && e.status === status);
    });
    assert.equal(seen.n, asked, list.join());
  }
  // Closing the dialog ends the wait, and nothing more is asked.
  const seen = { n: 0 }; const controller = new AbortController();
  await withFetch(answers([409, 200], seen), async () => {
    const waiting = api.listFolderAgain(accountId, "", { waits: [60_000], signal: controller.signal });
    setTimeout(() => controller.abort(), 20);
    await assert.rejects(waiting);
  });
  assert.equal(seen.n, 1);
});
