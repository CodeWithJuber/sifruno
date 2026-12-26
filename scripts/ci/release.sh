#!/usr/bin/env bash
# What the Release workflow (.github/workflows/release.yml) asks before it
# builds a release, and the notes it publishes with one. CONTRIBUTING.md
# ("Releases") has the steps for the person who cuts a release.
#
#   bash scripts/ci/release.sh due
#     Prints vX.Y.Z when package.json carries version X.Y.Z and there is no
#     tag vX.Y.Z: main holds a release that is not made yet. Prints nothing
#     when the tag exists, which is so between two releases.
#
#   bash scripts/ci/release.sh check vX.Y.Z
#     Passes when the tag is a release tag newer than every release tag there
#     is, the commit checked out is a commit of main with no changed files,
#     CHANGELOG.md has a section "## [X.Y.Z]" with at least one entry and no
#     entry left under "## [Unreleased]", and package.json and
#     web/package.json carry version X.Y.Z. Otherwise it prints each thing
#     that is wrong, why it matters and what to do, and exits 1.
#
#     It guards against mistakes. It cannot stop someone who may push to the
#     repository, since a run uses the copy of this script in its own commit:
#     the rulesets and the release environment's reviewer do that
#     (CONTRIBUTING.md, "Releases").
#
#   bash scripts/ci/release.sh notes vX.Y.Z TARBALL.sha256
#     Prints the release's notes in Markdown: the changelog's section for
#     the version, then the commit checked out and the tarball's SHA-256
#     (the first word of TARBALL.sha256).
#
# SIFRUNO_RELEASE_REPO is the checkout to read (default: the one this script
# is in) and SIFRUNO_RELEASE_MAIN the ref a release must be part of (default:
# origin/main). The tests set both.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO="${SIFRUNO_RELEASE_REPO:-$(cd "$HERE/../.." && pwd)}"
MAIN="${SIFRUNO_RELEASE_MAIN:-origin/main}"
PROJECT=https://github.com/CodeWithJuber/sifruno
# The form internal/version and scripts/install/build-release.sh take, less
# leading zeros: version.Compare reads v0.02.0 as v0.2.0, while sort -V puts
# it after v0.1.9, so such a tag could be published and never offered.
number='(0|[1-9][0-9]{0,3})'
release_tag="^v${number}[.]${number}[.]${number}\$"

# GitHub refuses release notes longer than 125,000 characters.
notes_limit=100000

usage() {
  echo 'usage: release.sh due | release.sh check vX.Y.Z | release.sh notes vX.Y.Z TARBALL.sha256' >&2
  exit 2
}

problems=0
problem() { # problem WHAT WHY WHAT-TO-DO
  printf 'release.sh: %s\n  Why: %s\n  What to do: %s\n' "$1" "$2" "$3" >&2
  problems=1
}

# section VERSION prints the lines under "## [VERSION]" in CHANGELOG.md, up
# to the next "## " heading, without the blank lines around them.
section() {
  awk -v want="## [$1]" '
    substr($0, 1, 3) == "## " { inside = (substr($0, 1, length(want)) == want); next }
    inside { lines[++n] = $0 }
    END {
      first = 1
      while (first <= n && lines[first] ~ /^[ \t]*$/) first++
      last = n
      while (last >= first && lines[last] ~ /^[ \t]*$/) last--
      for (i = first; i <= last; i++) print lines[i]
    }
  ' "$REPO/CHANGELOG.md"
}

# package_version FILE prints the top-level "version" of a package.json as
# npm writes it (two spaces, one key a line).
package_version() {
  awk -F'"' '/^  "version": "/ { print $4; exit }' "$1"
}

due() {
  local version tag
  version="$(package_version "$REPO/package.json")"
  tag="v$version"
  if ! [[ "$tag" =~ $release_tag ]]; then
    problem "package.json says version \"$version\", which cannot be released." \
      "A release's number is MAJOR.MINOR.PATCH, such as 1.2.3, and the package file says which one main holds." \
      "Run \"npm version X.Y.Z --no-git-tag-version\" in the repository's root and again in web/, with the last release's number or the next one's."
    exit 1
  fi
  git -C "$REPO" show-ref --verify --quiet "refs/tags/$tag" || printf '%s\n' "$tag"
}

check() {
  local tag="$1" version others highest body file found changed
  if ! [[ "$tag" =~ $release_tag ]]; then
    problem "\"$tag\" is not a release tag." \
      "A release tag is vMAJOR.MINOR.PATCH, such as v1.2.3. The panel's Updates page and the updater take no other form." \
      "Tag the release in that form."
    exit 1
  fi
  version="${tag#v}"

  others="$(git -C "$REPO" tag --list 'v*' | grep -E "$release_tag" | grep -vxF -- "$tag" || true)"
  highest="$(printf '%s\n' "$others" | sort -V | tail -n 1)"
  if [ -n "$highest" ] && [ "$(printf '%s\n%s\n' "$highest" "$tag" | sort -V | tail -n 1)" != "$tag" ]; then
    problem "$tag is not newer than $highest, which is already tagged." \
      "A server updates only to a newer release, and a release published now would be listed as the latest one for new servers." \
      "Use a version after ${highest#v}."
  fi

  if ! git -C "$REPO" rev-parse --verify --quiet "$MAIN^{commit}" >/dev/null; then
    problem "This checkout has no $MAIN to compare with." \
      "A release is built only from a commit of main, and the check needs main's history to see that." \
      "Fetch main with its whole history, then run the check again."
  elif ! git -C "$REPO" merge-base --is-ancestor HEAD "$MAIN"; then
    problem "The commit checked out ($(git -C "$REPO" rev-parse --short HEAD)) is not part of $MAIN." \
      "A release is built only from a commit of main, where each change was reviewed and passed the source checks." \
      "Delete the tag, then tag a commit of main."
  fi
  changed="$(git -C "$REPO" status --porcelain --untracked-files=no)"
  if [ -n "$changed" ]; then
    problem "The checkout has changed files that the commit does not hold." \
      "A release holds exactly what its tag's commit holds." \
      "Run the check on a clean checkout of the tag."
  fi

  body="$(section "$version")"
  if ! grep -q '^- ' <<<"$body"; then
    problem "CHANGELOG.md has no section \"## [$version]\" with an entry." \
      "That section is the release's notes, and the panel's Updates page links to them." \
      "Add the heading \"## [$version] - $(date -u +%Y-%m-%d)\" directly under \"## [Unreleased]\", so that the entries below it become this release's. Merge that to main, which makes the release."
  fi
  if grep -q '^- ' <<<"$(section Unreleased)"; then
    problem "CHANGELOG.md has entries under \"## [Unreleased]\" at this commit." \
      "They are changes this commit holds, merged after the release's own pull request, and the release's notes would leave them out." \
      "Move these entries under \"## [$version]\" in another pull request. Merging it makes the release."
  fi

  for file in package.json web/package.json; do
    found="$(package_version "$REPO/$file")"
    if [ "$found" != "$version" ]; then
      problem "$file says version \"$found\", not \"$version\"." \
        "The version in the package files is the release's number, so it is raised with each release." \
        "Run \"npm version $version --no-git-tag-version\" in the repository's root and again in web/. Merge that to main, which makes the release."
    fi
  done

  [ "$problems" -eq 0 ] || exit 1
  echo "release.sh: $tag can be released from commit $(git -C "$REPO" rev-parse --short HEAD)."
}

notes() {
  local tag="$1" sums="$2" version body sum commit
  if ! [[ "$tag" =~ $release_tag ]]; then
    echo "release.sh: \"$tag\" is not a release tag such as v1.2.3." >&2
    exit 1
  fi
  version="${tag#v}"
  body="$(section "$version")"
  if [ -z "$body" ]; then
    echo "release.sh: CHANGELOG.md has no section \"## [$version]\". \"release.sh check $tag\" says what to do." >&2
    exit 1
  fi
  sum=""
  [ -f "$sums" ] && sum="$(awk 'NR == 1 { print $1 }' "$sums")"
  if ! [[ "$sum" =~ ^[0-9a-f]{64}$ ]]; then
    echo "release.sh: $sums does not start with a SHA-256, so the notes cannot name the tarball's." >&2
    exit 1
  fi
  commit="$(git -C "$REPO" rev-parse HEAD)"

  if [ "${#body}" -gt "$notes_limit" ]; then
    # Whole lines up to the limit, then where the rest is.
    awk -v limit="$notes_limit" '{ used += length($0) + 1; if (used > limit) exit; print }' <<<"$body"
    printf '\nThese notes stop here because GitHub limits their length. The rest is in the [changelog](%s/blob/%s/CHANGELOG.md).\n' "$PROJECT" "$tag"
  else
    printf '%s\n' "$body"
  fi
  printf '\n---\n\n'
  # The backticks are Markdown, not a command.
  # shellcheck disable=SC2016
  printf -- '- Built from commit `%s`.\n' "$commit"
  # shellcheck disable=SC2016
  printf -- '- SHA-256 of `sifruno-linux-amd64.tar.gz`: `%s`\n' "$sum"
  printf -- '- [Install or update Sifruno](%s/blob/%s/docs/installation.md)\n' "$PROJECT" "$tag"
  printf -- '- [What Sifruno is ready for today](%s/blob/%s/README.md)\n' "$PROJECT" "$tag"
}

case "${1:-}" in
  due)
    [ $# -eq 1 ] || usage
    due
    ;;
  check)
    [ $# -eq 2 ] || usage
    check "$2"
    ;;
  notes)
    [ $# -eq 3 ] || usage
    notes "$2" "$3"
    ;;
  *) usage ;;
esac
