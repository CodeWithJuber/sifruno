# get.hostlelo.com

This folder holds the Cloudflare Worker behind Sifruno's one-line installer:

```sh
curl -fsSL https://get.hostlelo.com | sudo bash
```

The Worker reads [`scripts/install/get.sh`](../../../scripts/install/get.sh) from GitHub at one pinned commit or release tag, and serves it as plain text. get.sh then downloads the release tarball from GitHub Releases, checks it and runs its `install.sh` (see [docs/installation.md](../../../docs/installation.md)). Cloudflare only hands out the script: the release itself never passes through it.

| File | What it is |
| --- | --- |
| `worker.mjs` | The Worker, with no dependencies. Tested by `scripts/cloudflare-get-worker.test.mjs`, which CI runs with the other `node --test` files. |
| `wrangler.toml` | Its name, the `get.hostlelo.com` Custom Domain and its four settings. It holds no account ID, token or other secret. |

## What it answers

| Request | Answer |
| --- | --- |
| `GET /` or `GET /get.sh` | get.sh as `text/plain`, cached for 5 minutes. The headers `x-sifruno-get-ref` and `x-sifruno-get-sha256` name the ref it came from and its SHA-256. |
| `HEAD` on the same paths | The same headers without the body. |
| Any other path | A 302 redirect to the installation guide. |
| Any other method | 405. |
| get.sh cannot be served | A short shell script that writes, on stderr, what happened, why and what to do, then exits 1. It installs nothing and is never cached. |

get.sh "cannot be served" when:

- the ref has no get.sh, for example because the tag does not exist yet;
- GitHub does not answer or answers with an error;
- the file GitHub sends is not a shell script;
- `GET_SH_SHA256` is set and the file's SHA-256 differs from it.

The Worker answers with a script rather than an HTTP error for a reason. With `curl -fsSL … | sudo bash`, an error status makes curl print one line and send nothing, and bash then runs an empty script and exits 0, so the server looks fine while nothing was installed.

## Settings

All four are plain variables in `wrangler.toml`. None of them is a secret.

| Variable | Meaning |
| --- | --- |
| `GITHUB_REPO` | The repository get.sh is read from: `CodeWithJuber/sifruno`. |
| `GET_SH_REF` | The full 40-digit commit SHA or the release tag (`vX.Y.Z`) to serve get.sh from. A branch such as `main` is refused, because anything pushed to it would run as root on the next server that installs. |
| `GET_SH_SHA256` | Optional. The SHA-256 of get.sh at that ref. When it is set, the Worker serves only a file with exactly that SHA-256. |
| `DOCS_URL` | Where other paths and the error script point: the installation guide. |

`GET_SH_REF` is set to `v0.1.0`, the first release. That is on purpose: get.sh installs the latest release whichever tag it is read from, so the pin stays until get.sh itself changes ([When the pin has to move](#when-the-pin-has-to-move)).

## Before you deploy

1. **Have a release.** The tag in `GET_SH_REF` must exist, and so must a published release for get.sh to install. A release is made by merging a "Release X.Y.Z" pull request, never by hand: see [CONTRIBUTING.md](../../../CONTRIBUTING.md#releases). get.sh asks GitHub for the latest one, so the one-liner installs whatever is published as latest.
2. **Check the zone.** The Cloudflare account must hold the `hostlelo.com` zone. `get.hostlelo.com` must have no DNS record yet: Cloudflare cannot put a Custom Domain on a name that has a CNAME record.
3. **Pin the script (recommended).** Set `GET_SH_REF` to the release tag, or to its full commit SHA. Set `GET_SH_SHA256` to the output of this command, run at that commit:

   ```sh
   sha256sum scripts/install/get.sh
   ```

   With both set, a changed file on GitHub, even under the same tag, gets the error script instead of running as root.

## Deploy with Wrangler

Wrangler is Cloudflare's command-line tool. It is not one of this repository's dependencies, so `npx` fetches it for the run; installing it is your decision. You need Node.js and a Cloudflare login that may edit Workers and the `hostlelo.com` zone.

```sh
cd deploy/cloudflare/get-hostlelo
npx wrangler login     # opens a browser; the token stays in your home folder, not here
npx wrangler deploy
```

`wrangler deploy` uploads `worker.mjs` with the variables in `wrangler.toml`. It also creates the Custom Domain `get.hostlelo.com`, with its DNS record and certificate. Because the file sets a route, the Worker gets no `workers.dev` address.

Do not put an account ID, API token or zone ID into `wrangler.toml`: the login picks the account. For CI, use the `CLOUDFLARE_API_TOKEN` and `CLOUDFLARE_ACCOUNT_ID` environment variables from a protected environment, never a file in Git.

## Or deploy from the dashboard

1. **Create the Worker.**
   1. Go to **Workers & Pages** and create a Worker named `get-hostlelo` from the "Hello World" starter.
   2. Open **Edit code**.
   3. Replace its code with `worker.mjs`, then select **Deploy**.
2. **Add the variables.** In the Worker's **Settings**, under **Variables and Secrets**, add `GITHUB_REPO`, `GET_SH_REF`, `GET_SH_SHA256` and `DOCS_URL` with the values from `wrangler.toml`. Add them as plain text, not as secrets, then select **Deploy**.
3. **Add the domain.** Under **Settings** > **Domains & Routes**, select **Add** > **Custom Domain** and enter `get.hostlelo.com`.
4. **Turn off workers.dev.** Turn off the `workers.dev` address and its Preview URLs.

A later `npx wrangler deploy` from this folder replaces values typed into the dashboard with the ones in `wrangler.toml`, so keep the file the source of truth.

## Check it

Run these from any computer:

```sh
curl -sI https://get.hostlelo.com
curl -fsSL https://get.hostlelo.com | sha256sum
curl -fsSL https://get.hostlelo.com | bash -s -- --help
```

- **The headers** should show `content-type: text/plain; charset=utf-8`, the ref in `x-sifruno-get-ref` and the SHA-256 in `x-sifruno-get-sha256`. If you see `x-sifruno-get-error: unavailable` instead, the Worker is serving the error script; its text says why.
- **The SHA-256** should match `sha256sum scripts/install/get.sh` at the pinned ref.
- **`--help`** only prints get.sh's options. It is safe to run anywhere, as any user.

On a fresh AlmaLinux 9 test server, run `curl -fsSL https://get.hostlelo.com | sudo bash -s -- --dry-run`. It checks the server, downloads and verifies the release, and shows the plan without changing anything.

## When the pin has to move

A new release alone does not need a new pin. Move it when `scripts/install/get.sh` has changed since the pinned tag in a way that matters to the person who runs the one-liner:

- **It must move** when the old script can no longer install the latest release: the names of the release's files, what is in the tarball or how it is checked has changed.
- **It must move** when a fault in the old script is fixed, above all in how it checks what it downloads.
- **It should move** at the next release when only its `--help` has changed. get.sh hands every option it does not know to the release's `install.sh`, so new installer options work with an old get.sh; its `--help` just does not list them.

To see what changed since the pinned tag:

```sh
git diff v0.1.0 -- scripts/install/get.sh
```

From v0.1.0 to v0.4.0, and on `main` since, only the help text has changed: `--dns` and `--email` are among the options it now lists.

## Update it

When a new get.sh should be served:

1. Change `GET_SH_REF` to the new tag or commit.
2. Change `GET_SH_SHA256` to the new file's SHA-256, or leave it empty.
3. Run `npx wrangler deploy` again.

The edge cache keeps the old file for up to 5 minutes.

To roll back, deploy the previous `GET_SH_REF` and `GET_SH_SHA256`, or run `npx wrangler rollback`.

## Alternative without code: a Redirect Rule

Cloudflare can send `get.hostlelo.com` to the raw file on GitHub with no Worker at all.

1. **Add a placeholder DNS record.** In the `hostlelo.com` zone, add an `AAAA` record named `get` with the content `100::` and **Proxied** turned on. `100::` is Cloudflare's placeholder for a name with no server behind it; the proxy answers before anything reaches it.
2. **Add the redirect.** Under **Rules**, create a **Redirect Rule** with these settings:
   - **When incoming requests match:** Hostname equals `get.hostlelo.com`.
   - **Then:** a static redirect to `https://raw.githubusercontent.com/CodeWithJuber/sifruno/v0.1.0/scripts/install/get.sh` (the pinned tag or commit), with status 302.

`curl -fsSL` follows the redirect, so the one-liner works the same. What you give up compared with the Worker:

- **No SHA-256 check.** The Worker can refuse a get.sh that changed on GitHub (`GET_SH_SHA256`); a redirect serves whatever the URL holds.
- **No clear failure.** Before the tag exists, or while GitHub has trouble, `curl -f` gets an error, bash runs an empty script and exits 0. The person sees one curl line and may think it worked.
- **No headers naming what was served.** You check the redirect's `location` instead.
- **Two places to update.** Changing the pinned ref means editing the rule in the dashboard rather than a reviewed file in this repository.

The redirect is a reasonable stopgap. The Worker is the better long-term answer.

## Security notes

- **What the Worker can change.** The Worker serves a script that runs as root. Whoever can deploy it, or change `GET_SH_REF`, decides what runs on every new server. Keep the Cloudflare account behind two-factor sign-in, and review changes to this folder like changes to get.sh.
- **What get.sh checks.** get.sh checks the release tarball against the `.sha256` file published next to it, and every file against the release's own `SHA256SUMS`. That catches damaged and swapped downloads. It does not stop someone who can publish a release on GitHub. Signing releases (for example with minisign or cosign) and checking the signature in get.sh would close that gap; it is not done yet.
- **For the most careful operators.** Download get.sh, read it, and run it with `--version TAG --sha256 HEX`, using a SHA-256 published somewhere you trust (see `get.sh --help`).
