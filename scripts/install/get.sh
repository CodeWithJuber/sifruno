#!/usr/bin/env bash
# Sifruno's one-line installer for a fresh AlmaLinux 9 server (x86_64). It
# downloads a Sifruno release from GitHub, checks it, and runs the release's
# own install.sh as root:
#
#   curl -fsSL https://get.hostlelo.com | sudo bash
#   curl -fsSL https://get.hostlelo.com | sudo bash -s -- --panel-host panel.example.com --acme-email you@your-domain
#
# Or download it, read it, then run it:
#
#   curl -fsSL -o get.sh https://get.hostlelo.com
#   less get.sh
#   sudo bash get.sh --dry-run
#
# get.hostlelo.com serves this file from GitHub at a pinned commit or tag
# (deploy/cloudflare/get-hostlelo). Options it does not know go to
# install.sh unchanged (docs/installation.md); --help lists both.
#
# What it does, in order, and nothing else:
#   1. Checks the server: root, AlmaLinux 9, x86_64, and curl, sha256sum,
#      tar and gzip. A minimal image without tar or gzip gets them from dnf
#      first, except with --dry-run, which changes nothing.
#   2. Finds the release: the latest one published on GitHub, the tag
#      --version names, or the tarball --release-url names.
#   3. Downloads sifruno-linux-amd64.tar.gz and its .sha256 over HTTPS only
#      (TLS 1.2 or newer) into a new folder only root can open.
#   4. Checks the tarball's SHA-256 before unpacking it (and against
#      --sha256 too, when given), and that every entry sits in
#      sifruno-linux-amd64/ as a plain file or folder.
#   5. Unpacks it and checks every file against the release's SHA256SUMS.
#   6. Runs the release's install.sh with the options given, then removes
#      the folder, also when something fails.
#
# All the work is in functions, and the last line calls main inside braces,
# so a download cut off part-way runs nothing.
#
# For tests only, never on a server: SIFRUNO_GET_OS_RELEASE names a file to
# read in place of /etc/os-release, and SIFRUNO_GET_FUNCTIONS_ONLY=1 loads
# the functions without running main (docs/proofs/one-line-install/run.sh).
set -euo pipefail

settings() {
  REPO=CodeWithJuber/sifruno
  NAME=sifruno-linux-amd64
  ASSET="$NAME.tar.gz"
  API_LATEST="https://api.github.com/repos/$REPO/releases/latest"
  DOWNLOAD_BASE="https://github.com/$REPO/releases/download"
  RELEASES="https://github.com/$REPO/releases"
  DOCS="https://github.com/$REPO/blob/main/docs/installation.md"
  ONE_LINER="curl -fsSL https://get.hostlelo.com | sudo bash"
  OS_RELEASE="${SIFRUNO_GET_OS_RELEASE:-/etc/os-release}"
  VERSION="${SIFRUNO_VERSION:-}"
  RELEASE_URL="${SIFRUNO_RELEASE_URL:-}"
  WANT_SHA256="${SIFRUNO_SHA256:-}"
  DRY_RUN=no
  PASS=()
  WORK=""
  TAR_URL=""
  SUM_URL=""
  LABEL=""
}

usage() {
  cat <<'USAGE'
Sifruno's one-line installer for a fresh AlmaLinux 9 server (x86_64).

  curl -fsSL https://get.hostlelo.com | sudo bash
  curl -fsSL https://get.hostlelo.com | sudo bash -s -- [OPTIONS]
  sudo bash get.sh [OPTIONS]

It downloads the latest Sifruno release from GitHub over HTTPS, checks its
SHA-256 and every file in it against the release's SHA256SUMS, and runs the
release's install.sh as root.

Options for get.sh:
  --version TAG       install the release with this tag, such as v0.1.0,
                      instead of the latest one (or SIFRUNO_VERSION=TAG)
  --release-url URL   install the tarball at this https:// address instead;
                      its checksum must be at URL.sha256 (or
                      SIFRUNO_RELEASE_URL=URL)
  --sha256 HEX        also require the tarball's SHA-256 to be HEX, as
                      published somewhere you trust (or SIFRUNO_SHA256=HEX)
  -h, --help          show this help

Every other option goes to install.sh unchanged:
  --panel-host NAME   also serve the panel over HTTPS on port 8443 for this
                      host name or IP (several: comma-separated)
  --acme-email ADDR   turn on Let's Encrypt certificates for websites and the
                      panel; accepts the certificate authority's terms
  --public-ip ADDR    this server's public IPv4 address, for DNS records
  --dns               also host DNS zones here, with PowerDNS
  --dns-ns1 NAME      with --dns, the zones' first and second name servers
  --dns-ns2 NAME      (both, each pointed at this server)
  --dns-second ADDR   with --dns and both names, the public IPv4 address of a
                      second name server
  --email             also host email here, with the Stalwart mail server and
                      webmail
  --mail-host NAME    with --email, the mail server's host name, such as
                      mail.example.com, pointed at this server
  --containers        also let an admin run an app in a container on a website
  --waf               also install the web application firewall; it stays off
                      until an admin turns it on
  --no-start          install everything, but leave the Sifruno units off
  --no-firewall       leave firewalld as it is
  --protect-signins   install a firewall if there is none, and block addresses
                      that keep failing to sign in
  --dry-run           check the server and print the plan; change nothing

Guide: https://github.com/CodeWithJuber/sifruno/blob/main/docs/installation.md
USAGE
}

say() { printf '== %s\n' "$*"; }

# An error says what happened, why, and what to do next, as install.sh's do.
die() { # die WHAT WHY TODO [TECHNICAL-DETAILS]
  printf '\nget.sh: %s\n  Why: %s\n  What to do: %s\n' "$1" "$2" "$3" >&2
  [ -z "${4:-}" ] || printf '  Technical details: %s\n' "$4" >&2
  exit 1
}

usage_error() {
  printf 'get.sh: %s\nRun get.sh --help to see the options.\n' "$1" >&2
  exit 2
}

parse_args() {
  while [ $# -gt 0 ]; do
    case "$1" in
      --version | --release-url | --sha256)
        [ $# -ge 2 ] || usage_error "$1 needs a value."
        set_option "$1" "$2"
        shift 2
        ;;
      --version=* | --release-url=* | --sha256=*)
        set_option "${1%%=*}" "${1#*=}"
        shift
        ;;
      -h | --help) usage; exit 0 ;;
      --) shift; PASS+=("$@"); break ;;
      *) PASS+=("$1"); shift ;;
    esac
  done
  local arg
  for arg in ${PASS[@]+"${PASS[@]}"}; do
    [ "$arg" != --dry-run ] || DRY_RUN=yes
  done
  if [ -n "$VERSION" ] && ! [[ "$VERSION" =~ ^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$ ]]; then
    usage_error "--version takes a release tag such as v0.1.0, not: $VERSION"
  fi
  if [ -n "$RELEASE_URL" ] && ! [[ "$RELEASE_URL" =~ ^https://[A-Za-z0-9.-]+(:[0-9]+)?/[^[:space:]]+$ ]]; then
    usage_error "--release-url takes an https:// address of a release tarball, not: $RELEASE_URL"
  fi
  if [ -n "$VERSION" ] && [ -n "$RELEASE_URL" ]; then
    usage_error "Give --version or --release-url, not both."
  fi
  WANT_SHA256="${WANT_SHA256,,}"
  if [ -n "$WANT_SHA256" ] && ! [[ "$WANT_SHA256" =~ ^[0-9a-f]{64}$ ]]; then
    usage_error "--sha256 takes the tarball's SHA-256 as 64 hexadecimal digits, not: $WANT_SHA256"
  fi
}

set_option() { # set_option OPTION VALUE
  case "$1" in
    --version) VERSION="$2" ;;
    --release-url) RELEASE_URL="$2" ;;
    --sha256) WANT_SHA256="$2" ;;
  esac
}

# ---------------------------------------------------------------- checks

check_root() {
  if [ "$(id -u)" -ne 0 ]; then
    die "This is not running as root (you are $(id -un))." \
      "Sifruno's installer adds packages, a system user, systemd units and host policy, which only root can do." \
      "Run it as root: $ONE_LINER (or sudo bash get.sh)."
  fi
}

# The value of KEY in an os-release file, without quotes. The file is read,
# never run.
os_field() { # os_field FILE KEY
  awk -v key="$2" 'index($0, key "=") == 1 { print substr($0, length(key) + 2); exit }' "$1" |
    sed -e 's/^"\(.*\)"$/\1/' -e "s/^'\(.*\)'\$/\1/"
}

check_system() {
  local id version name arch
  if [ ! -r "$OS_RELEASE" ]; then
    die "This server has no $OS_RELEASE, so get.sh cannot tell which system it runs." \
      "Sifruno installs on AlmaLinux 9 only, and that file names the system." \
      "Install on a fresh AlmaLinux 9 server."
  fi
  id="$(os_field "$OS_RELEASE" ID)"
  version="$(os_field "$OS_RELEASE" VERSION_ID)"
  name="$(os_field "$OS_RELEASE" PRETTY_NAME)"
  if [ "$id" != almalinux ] || [ "${version%%.*}" != 9 ]; then
    die "This server runs ${name:-an unknown system}, not AlmaLinux 9." \
      "Sifruno's repositories, packages and host policy are built and tested for AlmaLinux 9 only." \
      "Install on a fresh AlmaLinux 9 server. To try the panel on another Linux machine, build it from source: $DOCS#run-from-source-on-your-own-machine"
  fi
  arch="$(uname -m)"
  if [ "$arch" != x86_64 ]; then
    die "This machine is $arch, not x86_64." \
      "The release holds linux-amd64 programs, and LiteSpeed's repository is x86_64." \
      "Use an x86_64 (amd64) server."
  fi
  echo "ok: running as root on ${name:-AlmaLinux $version}, x86_64"
}

check_tools() {
  local tool
  local -a missing=()
  for tool in curl sha256sum mktemp; do
    if ! command -v "$tool" >/dev/null 2>&1; then
      die "This server has no $tool." \
        "get.sh downloads the release with curl and checks it with sha256sum." \
        "Run dnf -y install curl coreutils, then run get.sh again."
    fi
  done
  for tool in tar gzip; do
    command -v "$tool" >/dev/null 2>&1 || missing+=("$tool")
  done
  if [ "${#missing[@]}" -eq 0 ]; then
    echo "ok: curl, sha256sum, tar and gzip are here"
    return 0
  fi
  if [ "$DRY_RUN" = yes ] || ! command -v dnf >/dev/null 2>&1; then
    die "This server has no ${missing[*]}." \
      "The release is a .tar.gz file, and minimal images such as Linode's AlmaLinux 9 come without tar.$([ "$DRY_RUN" = no ] || printf ' A dry run changes nothing, so get.sh does not install them.')" \
      "Run dnf -y install ${missing[*]}, then run get.sh again."
  fi
  say "Installing ${missing[*]} with dnf: the release is a .tar.gz file, and this minimal image has no ${missing[*]}"
  if ! dnf -y -q install "${missing[@]}"; then
    die "dnf could not install ${missing[*]}." \
      "get.sh needs them to unpack the release." \
      "Read dnf's message above, fix the cause (often the network or a repository), and run get.sh again."
  fi
}

# --------------------------------------------------------------- download

make_workdir() {
  umask 077
  WORK="$(mktemp -d "${TMPDIR:-/tmp}/sifruno-get.XXXXXXXX")" ||
    die "get.sh could not make a temporary folder in ${TMPDIR:-/tmp}." \
      "It downloads and unpacks the release there." \
      "Check that ${TMPDIR:-/tmp} exists and has free space, then run get.sh again."
  trap cleanup EXIT
  # The installer may still be putting the release from before back: bash runs
  # these once it has ended, so the folder it works from stays until then.
  trap 'exit 129' HUP
  trap 'exit 130' INT
  trap 'exit 143' TERM
}

cleanup() {
  if [ -n "$WORK" ] && [ -d "$WORK" ]; then
    rm -rf -- "$WORK"
  fi
}

# fetch URL FILE [CURL-OPTIONS...]: downloads URL into FILE over HTTPS only,
# also after a redirect, and prints the final HTTP status: 000 when no
# answer came. curl's own message, if any, is in $WORK/curl.err.
fetch() {
  local url="$1" out="$2"
  shift 2
  curl --proto '=https' --tlsv1.2 --globoff --location --silent --show-error \
    --connect-timeout 20 --retry 3 "$@" \
    --output "$out" --write-out '%{http_code}' -- "$url" 2>"$WORK/curl.err" || true
}

curl_said() { tail -n 1 "$WORK/curl.err" 2>/dev/null || true; }

# The first "tag_name" in a GitHub release's JSON, as it is written.
release_tag_from_json() { # release_tag_from_json FILE
  { grep -o '"tag_name"[[:space:]]*:[[:space:]]*"[^"]*"' "$1" || true; } |
    head -n 1 | sed 's/.*"\([^"]*\)"$/\1/'
}

latest_tag() {
  local code json="$WORK/latest.json"
  say "Asking GitHub for the latest Sifruno release"
  code="$(fetch "$API_LATEST" "$json" -H 'Accept: application/vnd.github+json' -H 'X-GitHub-Api-Version: 2022-11-28')"
  case "$code" in
    200) ;;
    404)
      die "Sifruno has no published release on GitHub yet." \
        "get.sh installs a release from $RELEASES, and GitHub has none there." \
        "Build the release yourself and install it as the guide describes (\"Build the release\", then \"Install\"): $DOCS. This command works once the first release is published."
      ;;
    403 | 429)
      die "GitHub refused to say which release is the latest (HTTP $code)." \
        "GitHub limits how often one address may use its API without signing in, and this server's address has reached that limit." \
        "Wait an hour, or name the release: $ONE_LINER -s -- --version TAG, with a TAG from $RELEASES."
      ;;
    000)
      die "get.sh could not reach api.github.com." \
        "No HTTPS answer came, so it cannot find the latest release." \
        "Check this server's DNS, its network and its clock (HTTPS needs the right time), then run get.sh again." \
        "$(curl_said)"
      ;;
    *)
      die "GitHub answered HTTP $code when asked for the latest release." \
        "get.sh needs that answer to find the release." \
        "Run get.sh again in a few minutes, or name the release with --version TAG, with a TAG from $RELEASES."
      ;;
  esac
  VERSION="$(release_tag_from_json "$json")"
  if ! [[ "$VERSION" =~ ^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$ ]]; then
    die "GitHub's answer names no release tag get.sh can use." \
      "get.sh builds the download address from the tag." \
      "Name the release with --version TAG, with a TAG from $RELEASES." \
      "tag_name: ${VERSION:-none}"
  fi
}

resolve_release() {
  if [ -n "$RELEASE_URL" ]; then
    TAR_URL="$RELEASE_URL"
    LABEL="the release at $RELEASE_URL"
  else
    [ -n "$VERSION" ] || latest_tag
    TAR_URL="$DOWNLOAD_BASE/$VERSION/$ASSET"
    LABEL="Sifruno $VERSION"
  fi
  SUM_URL="$TAR_URL.sha256"
}

download() { # download URL FILE WHAT
  local code said
  code="$(fetch "$1" "$2")"
  if [ "$code" = 200 ] && [ -s "$2" ]; then
    return 0
  fi
  said="$(curl_said)"
  case "$code" in
    200)
      die "The server sent an empty $3." \
        "The download was cut short or the file is empty." \
        "Run get.sh again in a few minutes." \
        "$1"
      ;;
    404)
      die "There is no $3 at $1 (HTTP 404)." \
        "That release has no such file, or the tag or address is wrong." \
        "Check the tag at $RELEASES (or the address you gave), then run get.sh again."
      ;;
    000)
      die "get.sh could not download the $3." \
        "No HTTPS answer came: the connection or its certificate check failed." \
        "Check this server's DNS, its network and its clock (HTTPS needs the right time), then run get.sh again." \
        "$1${said:+: $said}"
      ;;
    *)
      die "Downloading the $3 failed (HTTP $code)." \
        "The server did not hand out the file over HTTPS." \
        "Run get.sh again in a few minutes." \
        "$1${said:+: $said}"
      ;;
  esac
}

# ------------------------------------------------------------------ verify

# The tarball must match the one line build-release.sh writes next to it,
# "<sha256>  sifruno-linux-amd64.tar.gz", before anything reads it.
verify_tarball() { # verify_tarball TARBALL SUMFILE
  local want="" name="" got lines
  lines="$(grep -c . "$2" || true)"
  read -r want name <"$2" || true
  name="${name#\*}"
  if [ "$lines" != 1 ] || ! [[ "$want" =~ ^[0-9a-f]{64}$ ]] || [ "$name" != "$ASSET" ]; then
    die "The checksum file of $LABEL is not the one line a release has." \
      "A release's .sha256 holds one line: the tarball's SHA-256 and the name $ASSET. Without it the download cannot be checked, so get.sh stopped before unpacking anything." \
      "Run get.sh again. If it fails again, install from a release you build yourself ($DOCS)." \
      "$SUM_URL"
  fi
  got="$(sha256sum "$1" | cut -d' ' -f1)"
  if [ "$got" != "$want" ]; then
    die "The downloaded tarball does not match its SHA-256, so get.sh stopped before unpacking it." \
      "The download was damaged or cut short, or the file is not the one the release published." \
      "Run get.sh again. If it fails again, do not install it; report it privately: https://github.com/$REPO/security/advisories/new" \
      "expected $want, got $got, from $TAR_URL"
  fi
  if [ -n "$WANT_SHA256" ] && [ "$got" != "$WANT_SHA256" ]; then
    die "The downloaded tarball does not match the SHA-256 you gave with --sha256, so get.sh stopped before unpacking it." \
      "It matches the release's own .sha256 file, but not the value you trust, so the release may not be the one you meant." \
      "Check the value and the release tag. Do not install a tarball whose SHA-256 differs from the published one." \
      "expected $WANT_SHA256, got $got, from $TAR_URL"
  fi
  echo "ok: the tarball's SHA-256 is $got, as its .sha256 file says${WANT_SHA256:+ and as --sha256 asked}"
}

# Every entry of the tarball sits in sifruno-linux-amd64/ and is a plain file
# or folder, as build-release.sh packs it.
check_entries() { # check_entries TARBALL
  local listing="$WORK/entries"
  if ! tar -tzf "$1" >"$listing" 2>"$WORK/tar.err"; then
    die "tar cannot read the downloaded tarball." \
      "It matched its checksum, so the release itself is damaged." \
      "Install from a release you build yourself ($DOCS)." \
      "$(tail -n 1 "$WORK/tar.err")"
  fi
  # Each check reads a file, not a pipe: with pipefail, a grep -q that stops
  # early could hide what it found behind the writer's SIGPIPE.
  if grep -Evq "^$NAME(/|\$)" "$listing" || grep -Eq '(^|/)\.\.(/|$)' "$listing"; then
    die "The tarball holds entries outside $NAME/." \
      "A release unpacks into $NAME/ only, so this is not one get.sh will unpack." \
      "Install from a release you build yourself ($DOCS)." \
      "$(grep -Ev "^$NAME(/|\$)" "$listing" | head -n 1)"
  fi
  tar -tvzf "$1" >"$WORK/entries-long" 2>/dev/null
  if grep -q '^[^-d]' "$WORK/entries-long"; then
    die "The tarball holds a link or a special file." \
      "A release holds plain files and folders only, and install.sh refuses anything else." \
      "Install from a release you build yourself ($DOCS)."
  fi
}

unpack() { # unpack TARBALL DIR
  mkdir -- "$2"
  # Root unpacks the tarball's own modes (--same-permissions): the panel's
  # UI files must stay readable by the panel's user once installed.
  if ! tar -xzf "$1" -C "$2" --no-same-owner --same-permissions 2>"$WORK/tar.err"; then
    die "tar could not unpack the release." \
      "The folder it unpacks into may be full." \
      "Check the free space in ${TMPDIR:-/tmp} (df -h), then run get.sh again." \
      "$(tail -n 1 "$WORK/tar.err")"
  fi
}

# Every file in the unpacked release is listed in its SHA256SUMS with the
# right checksum, and every listed file is there, as install.sh checks again.
verify_tree() { # verify_tree DIR
  local dir="$1" listed present count
  if [ ! -f "$dir/SHA256SUMS" ] || [ ! -f "$dir/install.sh" ]; then
    die "The release has no SHA256SUMS or no install.sh." \
      "get.sh runs only an install.sh whose release it can check file by file." \
      "Install from a release you build yourself ($DOCS)."
  fi
  if grep -Evq '^[0-9a-f]{64}  [^/]' "$dir/SHA256SUMS" ||
    grep -Eq '^[0-9a-f]{64}  (.*/)?\.\.(/|$)' "$dir/SHA256SUMS"; then
    die "The release's SHA256SUMS has a line get.sh does not accept." \
      "Each line must be a SHA-256 and a path inside the release." \
      "Install from a release you build yourself ($DOCS)."
  fi
  if ! (cd "$dir" && sha256sum --check --strict --quiet SHA256SUMS) >"$WORK/sums.err" 2>&1; then
    die "A file in the release does not match its SHA256SUMS." \
      "The tarball matched its checksum, so the release was damaged before it was published." \
      "Do not install it. Install from a release you build yourself ($DOCS)." \
      "$(head -n 1 "$WORK/sums.err")"
  fi
  listed="$(cut -c67- "$dir/SHA256SUMS" | LC_ALL=C sort)"
  present="$(cd "$dir" && find . -type f ! -path ./SHA256SUMS -printf '%P\n' | LC_ALL=C sort)"
  if [ "$listed" != "$present" ] || ! grep -qx '[0-9a-f]\{64\}  install.sh' "$dir/SHA256SUMS"; then
    die "The release's files and its SHA256SUMS list differ." \
      "Every file the installer copies, install.sh included, must be one SHA256SUMS lists." \
      "Do not install it. Install from a release you build yourself ($DOCS)."
  fi
  count="$(wc -l <"$dir/SHA256SUMS")"
  echo "ok: all $count files match the release's SHA256SUMS"
}

# --------------------------------------------------------------------- run

run_installer() { # run_installer DIR
  local rc=0
  say "Running the release's install.sh${PASS[*]:+ with: ${PASS[*]}}"
  echo
  (cd "$1" && umask 022 && bash ./install.sh ${PASS[@]+"${PASS[@]}"}) || rc=$?
  if [ "$rc" -eq 20 ]; then
    # install.sh's WENT_BACK: it put the release from before back and said why.
    printf '\nget.sh: this server is back on the release from before. get.sh removes the downloaded release now.\n' >&2
  elif [ "$rc" -ne 0 ]; then
    printf '\nget.sh: install.sh ended with exit status %s. Its messages above say what happened and what to do.\n' "$rc" >&2
    printf 'get.sh removes the downloaded release now. Once you have fixed the cause, run the same command again.\n' >&2
  fi
  return "$rc"
}

main() {
  settings
  parse_args "$@"
  say "Sifruno's installer checks this server, downloads the release, verifies it and runs its install.sh"
  check_root
  check_system
  check_tools
  make_workdir
  resolve_release
  say "Downloading $LABEL"
  download "$TAR_URL" "$WORK/$ASSET" "release tarball"
  download "$SUM_URL" "$WORK/$ASSET.sha256" "checksum file"
  verify_tarball "$WORK/$ASSET" "$WORK/$ASSET.sha256"
  check_entries "$WORK/$ASSET"
  unpack "$WORK/$ASSET" "$WORK/release"
  verify_tree "$WORK/release/$NAME"
  run_installer "$WORK/release/$NAME"
}

# The braces make bash read this whole line before it runs any of it: a
# download cut off anywhere before the closing brace runs nothing at all.
{ [ "${SIFRUNO_GET_FUNCTIONS_ONLY:-}" = 1 ] || main "$@"; }
