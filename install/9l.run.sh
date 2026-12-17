#!/bin/sh
# Install the Go 9lives runner from a checksum-verified GitHub release.
# Served at https://9lives.run/install.sh (and the non-HTML root endpoint).
# Python compatibility: pip install 9lives / uv tool install 9lives.
set -eu
unset TAR_OPTIONS

INSTALL_DIR="${NINELIVES_INSTALL_DIR:-$HOME/.local/share/9lives-runner/bin}"
REPOSITORY="https://github.com/Quality-Max/9lives-runner"
# Accept the future name only as a redirect destination. Always start at
# the runner URL, including pinned downloads, until the repository moves.
RENAMED_REPOSITORY="https://github.com/Quality-Max/9lives"

fail() { printf '9lives: %s\n' "$1" >&2; exit 1; }
say() { printf '9lives: %s\n' "$1"; }

# Without NINELIVES_VERSION, install the release GitHub marks Latest. The
# release workflow marks a release Latest only after its published archives,
# checksums and provenance attestations have been verified and the matching
# SDK has been published, so a release that failed those checks is never
# picked here. The lookup follows the github.com redirect rather than calling
# the GitHub API, so the API's unauthenticated rate limit does not apply, and
# only a stable tag of this repository is accepted.
if [ -n "${NINELIVES_VERSION:-}" ]; then
  VERSION="$NINELIVES_VERSION"
  version_source="NINELIVES_VERSION"
else
  latest="$(curl -q --proto '=https' --proto-redir '=https' --tlsv1.2 --connect-timeout 15 --max-time 30 -fsSLI "$REPOSITORY/releases/latest" -o /dev/null -w '%{url_effective}')" ||
    fail "could not find the latest release; set NINELIVES_VERSION to a tag such as v0.5.2"
  case "$latest" in
    "$REPOSITORY/releases/tag/"*) VERSION="${latest#"$REPOSITORY/releases/tag/"}" ;;
    "$RENAMED_REPOSITORY/releases/tag/"*) VERSION="${latest#"$RENAMED_REPOSITORY/releases/tag/"}" ;;
    *) fail "the latest release did not resolve to a tag of this repository; set NINELIVES_VERSION to a tag such as v0.5.2" ;;
  esac
  version_source="the latest release"
fi

case "$VERSION" in
  *[!v0-9.]*) fail "$version_source must be a stable tag such as v0.5.2" ;;
esac
printf '%s\n' "$VERSION" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$' ||
  fail "$version_source must be a stable tag such as v0.5.2"
case "$INSTALL_DIR" in
  /*) ;;
  *) fail "NINELIVES_INSTALL_DIR must be an absolute directory path" ;;
esac
case "$(uname -s)" in
  Darwin) platform=darwin ;;
  Linux) platform=linux ;;
  *) fail "supported platforms: macOS and Linux; use Python for other existing workflows" ;;
esac
case "$(uname -m)" in
  arm64|aarch64) architecture=arm64 ;;
  x86_64|amd64) architecture=amd64 ;;
  *) fail "supported architectures: amd64 and arm64" ;;
esac

for dependency in curl tar awk paste; do
  command -v "$dependency" >/dev/null 2>&1 || fail "required command missing: $dependency"
done
if command -v sha256sum >/dev/null 2>&1; then
  checksum_tool=sha256sum
elif command -v shasum >/dev/null 2>&1; then
  checksum_tool=shasum
else
  fail "install sha256sum or shasum to verify the release"
fi

# Only replace a runner previously installed by this script. The digest
# identifies ownership without executing an unknown binary from the destination.
ownership=".9l-installer.sha256"
digest() {
  if [ "$checksum_tool" = sha256sum ]; then
    sha256sum < "$1"
  else
    shasum -a 256 < "$1"
  fi | awk '{ print $1 }'
}

check_destination() {
  if [ -L "$INSTALL_DIR/9l" ] || [ -L "$INSTALL_DIR/$ownership" ] ||
     { [ -e "$INSTALL_DIR/$ownership" ] && [ ! -f "$INSTALL_DIR/$ownership" ]; }; then
    fail "destination contains an unsafe runner path; choose a separate NINELIVES_INSTALL_DIR"
  fi
  if [ -e "$INSTALL_DIR/9l" ]; then
    [ -f "$INSTALL_DIR/9l" ] && [ -f "$INSTALL_DIR/$ownership" ] &&
      [ "$(wc -c < "$INSTALL_DIR/$ownership")" -eq 65 ] &&
      [ "$(digest "$INSTALL_DIR/9l")" = "$(cat "$INSTALL_DIR/$ownership")" ] ||
      fail "destination 9l is not an installer-managed binary; choose a separate NINELIVES_INSTALL_DIR"
  fi
  # Legal files replace only regular files: a symlink or directory there could
  # redirect the write outside the installation directory.
  for legal in LICENSE NOTICE THIRD-PARTY-NOTICES.txt; do
    if [ -L "$INSTALL_DIR/$legal" ] || { [ -e "$INSTALL_DIR/$legal" ] && [ ! -f "$INSTALL_DIR/$legal" ]; }; then
      fail "destination $legal is not a regular file; choose a separate NINELIVES_INSTALL_DIR"
    fi
  done
}
check_destination

task_tmp="$(mktemp -d "${TMPDIR:-/tmp}/9lives-install.XXXXXXXX")"
staging=""
lock=""
cleanup() {
  if [ -n "$staging" ]; then rm -rf "$staging"; fi
  if [ -n "$lock" ]; then rmdir "$lock"; fi
  rm -rf "$task_tmp"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

bundle="9l-$platform-$architecture"
archive="$bundle.tar.gz"
release="$REPOSITORY/releases/download/$VERSION"
printf '9lives: downloading Go runner %s for %s/%s\n' "$VERSION" "$platform" "$architecture" >&2
curl -q --proto '=https' --proto-redir '=https' --tlsv1.2 --connect-timeout 15 --max-time 120 --max-filesize 67108864 -fsSL "$release/$archive" -o "$task_tmp/$archive" ||
  fail "could not download $archive for $VERSION"
curl -q --proto '=https' --proto-redir '=https' --tlsv1.2 --connect-timeout 15 --max-time 120 --max-filesize 65536 -fsSL "$release/SHA256SUMS" -o "$task_tmp/SHA256SUMS" ||
  fail "could not download SHA256SUMS for $VERSION"
awk -v archive="$archive" '$2 == archive { print }'  "$task_tmp/SHA256SUMS" > "$task_tmp/selected.sha256"
[ "$(awk 'END { print NR }' "$task_tmp/selected.sha256")" -eq 1 ] ||
  fail "release must contain exactly one checksum for $archive"
awk -v archive="$archive" 'length($1) == 64 && $1 !~ /[^0-9a-f]/ && $0 == $1 "  " archive { valid = 1 }
  END { exit !valid }' "$task_tmp/selected.sha256" || fail "invalid checksum for $archive"
(
  cd "$task_tmp"
  if [ "$checksum_tool" = sha256sum ]; then
    sha256sum -c selected.sha256
  else
    shasum -a 256 -c selected.sha256
  fi
) >&2 || fail "release checksum verification failed"

archive_path="$task_tmp/$archive"
tar -tf "$archive_path" > "$task_tmp/names" &&
  tar -tvf "$archive_path" > "$task_tmp/types" || fail "could not read release archive"
# Accept only regular files in the release bundle and its optional directory.
# Extract each named member to stdout with a file-size limit so archive paths,
# links, permissions and ownership never control filesystem writes.
paste "$task_tmp/names" "$task_tmp/types" |
  awk -F '\t' -v bundle="$bundle" '
    $1 == bundle "/" && substr($2, 1, 1) == "d" && !seen[$1]++ { next }
    substr($2, 1, 1) == "-" && !seen[$1]++ &&
      ($1 == bundle "/9l" || $1 == bundle "/LICENSE" || $1 == bundle "/NOTICE" ||
       $1 == bundle "/THIRD-PARTY-NOTICES.txt") { next }
    { exit 1 }
  ' || fail "unexpected, duplicate or unsafe release archive member"
mkdir "$task_tmp/$bundle"
for artifact in 9l LICENSE NOTICE THIRD-PARTY-NOTICES.txt; do
  (ulimit -f 65536; tar -xOf "$archive_path" "$bundle/$artifact") > "$task_tmp/$bundle/$artifact" &&
    [ -s "$task_tmp/$bundle/$artifact" ] || fail "release is missing a regular $artifact file"
done
chmod 700 "$task_tmp/$bundle/9l"
release_identity="$("$task_tmp/$bundle/9l" --version)" || fail "release binary cannot run on this machine"
case "$release_identity" in
  "9l ${VERSION#v} (Go runner)") ;;
  *) fail "release binary version does not match $VERSION" ;;
esac
mkdir -p "$INSTALL_DIR"
lock_path="$INSTALL_DIR/.9l-install.lock"
mkdir "$lock_path" || fail "another installation holds $lock_path"
lock="$lock_path"
check_destination
# Copy into a fresh directory on the same file system, then rename each file
# into place, so no write follows an existing destination path.
staging="$(mktemp -d "$INSTALL_DIR/.9l-install.XXXXXXXX")"
for artifact in 9l LICENSE NOTICE THIRD-PARTY-NOTICES.txt; do
  cp "$task_tmp/$bundle/$artifact" "$staging/$artifact"
done
chmod 755 "$staging/9l"
digest "$staging/9l" > "$staging/$ownership"
for legal in LICENSE NOTICE THIRD-PARTY-NOTICES.txt; do
  mv -f "$staging/$legal" "$INSTALL_DIR/$legal"
done
mv -f "$staging/9l" "$INSTALL_DIR/9l"
mv -f "$staging/$ownership" "$INSTALL_DIR/$ownership"
rmdir "$staging"
staging=""

say "installed: $release_identity"
say "binary: $INSTALL_DIR/9l"
say "add this directory to PATH, then check '9l --version' selects the Go runner:"
# Quote the path for a POSIX shell even when it contains spaces or apostrophes.
quoted_dir="$(printf '%s' "$INSTALL_DIR" | sed "s/'/'\\\\''/g")"
printf "  export PATH='%s':\"\$PATH\"\n" "$quoted_dir"
say "from an existing Playwright project: 9l plan tests/ && 9l run tests/"
say "check the page you changed: 9l scan https://your-app.dev --format markdown"
say "install project dependencies and Playwright browsers separately"
say "guide: https://docs.9lives.run/docs/quickstart"
say "Python compatibility remains available via '9lives' or 'python -m ninelives.cli'"
