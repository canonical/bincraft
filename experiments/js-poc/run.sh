#!/bin/bash
# Builds the seven bins of the proof of concept bottom-up with the `js` plugin,
# with every runtime dependency coming through build-slices, then checks the
# result. README.md has what it found.
#
# Usage: run.sh [build|check|all] [bin...]
#
# Needs: Ubuntu 26.04, root (build-slices builds in a chroot), `bincraft` and
# bincraft's Chisel first on PATH, snapd (the helper parts install the node
# snap), python3, openssl, curl, and network access. `container.sh poc` runs
# this script in a container that has all of it.
#
# Environment:
#   WORK       where everything is built (default: /tmp/js-poc)
#   MOCK_TOOL  the mock of the release and the bin store
#              (default: tests/spread/chisel-mock/chisel-mock.py of this repository)
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
WORK=${WORK:-/tmp/js-poc}
MOCK_TOOL=${MOCK_TOOL:-$HERE/../../tests/spread/chisel-mock/chisel-mock.py}
MOCK=$WORK/mock

# In build order: a bin can only be named in build-slices once it is published.
ALL_BINS=(
  js-commander js-csv-parse js-csv-stringify js-racing-data-converter
  js-jridgewell-sourcemap-codec js-modern-tar js-maplint
)

# bin -> npm name, to compare with what upstream published.
declare -A NPM_NAME=(
  [js-commander]=commander
  [js-csv-parse]=csv-parse
  [js-csv-stringify]=csv-stringify
  [js-racing-data-converter]=racing-data-converter
  [js-jridgewell-sourcemap-codec]=@jridgewell/sourcemap-codec
  [js-modern-tar]=modern-tar
  [js-maplint]=maplint
)

command=${1:-all}
shift || true
bins=("$@")
[ ${#bins[@]} -gt 0 ] || bins=("${ALL_BINS[@]}")

say() { printf '\n=== %s\n' "$*"; }

use_mock() {
  if [ ! -f "$MOCK/mock.pid" ] || ! kill -0 "$(cat "$MOCK/mock.pid")" 2>/dev/null; then
    say "starting the mocked release and bin store in $MOCK"
    python3 "$MOCK_TOOL" start "$MOCK"
  fi
  # shellcheck disable=SC1091
  . "$MOCK/env.sh"
}

build() {
  local bin=$1 dir=$WORK/build/$1
  say "building $bin"
  rm -rf "$dir"
  mkdir -p "$dir"
  cp "$HERE/recipes/$bin/bincraft.yaml" "$dir/"
  (cd "$dir" && bincraft pack --destructive-mode --verbosity=verbose) >"$WORK/$bin.log" 2>&1 || {
    tail -40 "$WORK/$bin.log"
    echo "FAILED: $bin (full log: $WORK/$bin.log)"
    return 1
  }
  grep -E 'js plugin: ' "$WORK/$bin.log" | sed 's/^.*js plugin: /  /' || true
  python3 "$MOCK_TOOL" publish "$MOCK" "$dir"/"$bin"_*.tar.xz "$dir/$bin-generated.yaml"
}

# Unpack the tarball upstream published for the same version, and the files
# of the bin laid out the same way, under $WORK/compare/<bin>/.
unpack_both() {
  local bin=$1 name=${NPM_NAME[$1]} version dir=$WORK/compare/$1
  version=$(sed -n 's/^version: *"\(.*\)"/\1/p' "$HERE/recipes/$bin/bincraft.yaml")
  rm -rf "$dir"
  mkdir -p "$dir/upstream" "$dir/bin"
  curl -sSfL "https://registry.npmjs.org/$name/-/${name##*/}-$version.tgz" |
    tar -xzf - -C "$dir/upstream" --strip-components=1
  tar -xJf "$WORK"/build/"$bin"/"$bin"_*.tar.xz -C "$dir/bin" \
    --transform "s|^\./usr/share/nodejs/$name/||" --transform "s|^\./usr/share/doc/$bin/||" \
    "./usr/share/nodejs/$name" "./usr/share/doc/$bin"
}

files_of() { (cd "$1" && find . -type f | sed 's|^\./||' | sort); }

# The lines of a file of known differences, without its comments.
known() { [ ! -f "$1" ] || grep -v '^#' "$1"; }

check() {
  local release root=$WORK/root failed=0
  release=$(echo "$MOCK"/release/*)

  say "the generated package slices files are the recorded ones"
  # What Bincraft generated, before the mock added the store and the track.
  for bin in "${bins[@]}"; do
    if diff -u "$HERE/recipes/$bin/$bin-generated-expected.yaml" \
      "$WORK/build/$bin/$bin-generated.yaml" >"$WORK/$bin-generated.diff"; then
      echo "  same   $bin"
    else
      echo "  DIFF   $bin (- recorded, + generated)"
      sed 's/^/         /' "$WORK/$bin-generated.diff"
      failed=1
    fi
  done

  say "every generated package slices file loads in Chisel"
  for bin in "${bins[@]}"; do
    # Loading one slice loads the whole release, so this reports wrong names,
    # missing essentials, conflicting paths and loops in any of the files.
    slices=$(sed -n 's/^  \([a-z][a-z0-9-]*\):$/\1/p' "$release/bin-slices/$bin.yaml")
    for slice in $slices; do
      if chisel info --release "$release" "bin-${bin}_$slice" >/dev/null 2>"$WORK/chisel-info.err"; then
        echo "  ok    bin-${bin}_$slice"
      else
        echo "  FAIL  bin-${bin}_$slice: $(tail -1 "$WORK/chisel-info.err")"
        failed=1
      fi
    done
  done

  say "the bins against the tarballs upstream published"
  # A difference that has an explanation is kept next to the recipe:
  # upstream-files.diff for the list of files, upstream-content.txt for the
  # files whose content differs.
  for bin in "${bins[@]}"; do
    local compare=$WORK/compare/$bin recipe=$HERE/recipes/$bin
    unpack_both "$bin"
    diff <(files_of "$compare/bin") <(files_of "$compare/upstream") >"$compare/files.diff" || true
    comm -12 <(files_of "$compare/bin") <(files_of "$compare/upstream") | while read -r file; do
      cmp -s "$compare/bin/$file" "$compare/upstream/$file" || echo "$file"
    done >"$compare/content.txt"
    local total differing
    total=$(files_of "$compare/bin" | wc -l)
    differing=$(wc -l <"$compare/content.txt")
    if ! diff -q <(known "$recipe/upstream-files.diff") "$compare/files.diff" >/dev/null; then
      echo "  DIFF   $bin: the list of files (< bin, > upstream)"
      sed 's/^/         /' "$compare/files.diff"
      failed=1
    elif ! diff -q <(known "$recipe/upstream-content.txt") "$compare/content.txt" >/dev/null; then
      echo "  DIFF   $bin: the content of $(tr '\n' ' ' <"$compare/content.txt")"
      failed=1
    elif [ -s "$compare/files.diff" ] || [ -s "$compare/content.txt" ]; then
      echo "  known  $bin: $total files, $((total - differing)) identical; the rest is explained in recipes/$bin/upstream-*"
    else
      echo "  same   $bin: $total files, all identical"
    fi
  done

  if [[ " ${bins[*]} " == *" js-racing-data-converter "* ]]; then
    say "cutting bin-js-racing-data-converter_scripts from the mocked store"
    rm -rf "$root"
    mkdir -p "$root"
    chisel cut --root "$root" bin-js-racing-data-converter_scripts 2>&1 | grep -E 'bin|error' | sed 's/^/  /'

    say "the root holds the dependencies and the declared symlinks"
    for dep in commander csv-parse csv-stringify; do
      link=$root/usr/share/nodejs/racing-data-converter/node_modules/$dep
      printf '  %s -> %s' "${link#"$root"}" "$(readlink "$link")"
      if [ -f "$link/package.json" ]; then
        echo "  (resolves)"
      else
        echo "  (FAIL: it does not resolve)"
        failed=1
      fi
    done
    if [ -e "$root/bin/sh" ]; then
      echo "  FAIL  there is a shell in the root"
      failed=1
    else
      echo "  no shell in the root"
    fi

    say "the command runs through its wrapper"
    # That the target runs as the main module is asserted with guarded
    # commands by bincraft's spread test (tests/spread/bincraft/plugin-js).
    cat "$root/usr/bin/racing-data-converter"
    mkdir -p "$root/proc"
    chroot "$root" /usr/bin/racing-data-converter --version
    chroot "$root" /usr/bin/racing-data-converter --help | head -5

    say "it converts a file, reading with csv-parse and writing with csv-stringify"
    printf 'Time,RPM\n0.0,1000\n0.1,1200\n' >"$root/in.csv"
    chroot "$root" /usr/bin/racing-data-converter -i csv -o motec-csv /in.csv /out.csv >/dev/null
    grep -F -x '"Time","Time","RPM"' "$root/out.csv" | sed 's/^/  /'
    grep -F -x '"0.010","0.1","1,200"' "$root/out.csv" | sed 's/^/  /'

    say "an ESM consumer imports a dependency through the symlink"
    # require() proves nothing here: Ubuntu's node also looks in
    # /usr/share/nodejs. import only follows node_modules.
    consumer=/usr/share/nodejs/racing-data-converter/poc-consumer.mjs
    cat >"$root$consumer" <<'CONSUMER'
import { parse } from "csv-parse";
import { stringify } from "csv-stringify";
console.log("  csv-parse resolves to", import.meta.resolve("csv-parse"));
console.log("  parse and stringify are", typeof parse, "and", typeof stringify);
CONSUMER
    chroot "$root" /usr/bin/node "$consumer"
  fi

  if [[ " ${bins[*]} " == *" js-maplint "* ]]; then
    say "cutting bin-js-maplint_scripts: an ES module command with a scoped dependency"
    rm -rf "$root"
    mkdir -p "$root"
    chisel cut --root "$root" bin-js-maplint_scripts 2>&1 | grep -E 'bin|error' | sed 's/^/  /'
    link=$root/usr/share/nodejs/maplint/node_modules/@jridgewell/sourcemap-codec
    printf '  %s -> %s\n' "${link#"$root"}" "$(readlink "$link")"
    mkdir -p "$root/proc"
    chroot "$root" /usr/bin/maplint --help | head -4
    # A valid source map for it to lint, which makes it decode the mappings
    # with @jridgewell/sourcemap-codec.
    mkdir -p "$root/maps"
    printf 'let a = 1;\n' >"$root/maps/x.ts"
    printf 'let a = 1;\n//# sourceMappingURL=x.js.map\n' >"$root/maps/x.js"
    printf '%s' '{"version":3,"file":"x.js","sources":["x.ts"],"sourcesContent":["let a = 1;\n"],"names":[],"mappings":"AAAA,IAAI,CAAC,GAAG,CAAC"}' >"$root/maps/x.js.map"
    chroot "$root" /usr/bin/maplint /maps
  fi
  return $failed
}

mkdir -p "$WORK"
use_mock
case $command in
  build) for bin in "${bins[@]}"; do build "$bin"; done ;;
  check) check ;;
  all)
    for bin in "${bins[@]}"; do build "$bin"; done
    check
    ;;
  *)
    echo "usage: $0 [build|check|all] [bin...]" >&2
    exit 2
    ;;
esac
