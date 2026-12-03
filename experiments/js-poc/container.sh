#!/bin/bash
# Runs the proof of concept in an LXD container of Ubuntu 26.04, with Bincraft
# taken from the working tree. A container is needed because a part with
# build-slices is built as root in a chroot, with --destructive-mode.
#
# Usage:
#   container.sh setup                        create and provision the container
#   container.sh poc [build|check|all] [bin...]   run run.sh
#   container.sh spread-js                    run bincraft's plugin-js spread task by hand
#   container.sh unit [pytest arguments]      run bincraft's unit tests
#
# Each command but `setup` first copies the bincraft working tree in, so an
# edit on the host is tested by running the command again.
#
# Needs on the host: lxc, uv, go, git.
#
# Environment:
#   CONTAINER  the name of the container (default: bincraft-js-poc)
#   BINCRAFT   the bincraft working tree (default: the one this file is in)
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
CONTAINER=${CONTAINER:-bincraft-js-poc}
BINCRAFT=$(cd "${BINCRAFT:-$HERE/../..}" && pwd)
MOCK_TOOL=/opt/src/tests/spread/chisel-mock/chisel-mock.py

in_container() { lxc exec "$CONTAINER" -- "$@"; }

# Files go in through tar: a host directory that only its owner can read is of
# no use to the root of the container when it is mounted.
copy_in() { # <host directory> <container directory> <path>...
  local from=$1 to=$2
  shift 2
  tar -C "$from" --exclude=__pycache__ -cf - "$@" |
    in_container tar -C "$to" --no-same-owner -xf -
}

# Only what git tracks or would add is copied: some test data is a __pycache__
# directory, which must go in, and the ones that Python writes must not.
sync_bincraft() {
  in_container sh -c 'rm -rf /opt/src/bincraft /opt/src/tests && mkdir -p /opt/src'
  git -C "$BINCRAFT" ls-files -z --cached --others --exclude-standard -- \
    bincraft tests pyproject.toml |
    tar -C "$BINCRAFT" --null -T - -cf - |
    in_container tar -C /opt/src --no-same-owner -xf -
}

setup() {
  lxc launch ubuntu:26.04 "$CONTAINER"
  in_container cloud-init status --wait >/dev/null
  in_container apt-get update -qq
  in_container apt-get install -y -qq \
    python3-venv python3-apt python3-dev build-essential libgit2-dev pkg-config \
    libyaml-dev libffi-dev libssl-dev dpkg-dev nodejs xz-utils git curl

  # bincraft runs from the copied source, on its locked dependencies. The
  # system site packages provide python-apt.
  in_container python3 -m venv --system-site-packages /opt/bc
  (cd "$BINCRAFT" && uv export --quiet --no-dev --no-emit-project --frozen --no-hashes) |
    in_container sh -c 'cat > /opt/requirements.txt'
  in_container /opt/bc/bin/pip install -q -r /opt/requirements.txt
  # The pyOpenSSL of the system does not work with the locked cryptography.
  in_container /opt/bc/bin/pip install -q --upgrade pyOpenSSL
  # For `container.sh unit`.
  in_container /opt/bc/bin/pip install -q "pytest>=9.0.3,<10" pytest-check pytest-mock pyfakefs
  in_container sh -c 'cat > /usr/local/bin/bincraft && chmod 755 /usr/local/bin/bincraft' <<'EOF'
#!/bin/sh
export PYTHONPATH=/opt/src PYTHONDONTWRITEBYTECODE=1
exec /opt/bc/bin/python -m bincraft "$@"
EOF

  # bincraft's Chisel, which can cut bins: the fork and commit that bincraft's
  # snap is built with.
  local repo commit build
  repo=$(sed -n '/^  chisel:/,/^  [a-z]/s/^ *source: *//p' "$BINCRAFT/snap/snapcraft.yaml")
  commit=$(sed -n '/^  chisel:/,/^  [a-z]/s/^ *source-commit: *\([0-9a-f]*\).*/\1/p' "$BINCRAFT/snap/snapcraft.yaml")
  build=$(mktemp -d)
  git -C "$build" init -q
  git -C "$build" fetch -q --depth 1 "$repo" "$commit"
  git -C "$build" checkout -q FETCH_HEAD
  (cd "$build" && CGO_ENABLED=0 go build -o chisel ./cmd/chisel)
  in_container sh -c 'cat > /usr/local/bin/chisel && chmod 755 /usr/local/bin/chisel' <"$build/chisel"
  rm -rf "$build"

  sync_bincraft
  in_container bincraft version
}

poc() {
  sync_bincraft
  in_container rm -rf /opt/src/js-poc
  copy_in "$HERE/.." /opt/src js-poc
  lxc exec "$CONTAINER" --env WORK=/root/js-poc --env MOCK_TOOL=$MOCK_TOOL -- \
    /opt/src/js-poc/run.sh "$@"
}

# Spread itself needs bincraft's snap and a 24.04 host that builds in LXD. This
# runs the same commands on the host of the build instead, which is what
# CRAFT_BUILD_ENVIRONMENT=host asks for.
spread_js() {
  sync_bincraft
  in_container sh -c 'rm -rf /root/spread-js && mkdir -p /root/spread-js'
  copy_in "$BINCRAFT/tests/spread/bincraft/plugin-js" /root/spread-js .
  lxc exec "$CONTAINER" --cwd /root/spread-js \
    --env CRAFT_BUILD_ENVIRONMENT=host \
    --env CHISEL=/usr/local/bin/chisel \
    --env MOCK=$MOCK_TOOL \
    -- bash -s <<'EOF'
status=0
for section in prepare execute restore; do
  /opt/bc/bin/python -c '
import sys, yaml
print("MATCH() { grep -q -E \"$@\"; }")
print(yaml.safe_load(open("task.yaml"))[sys.argv[1]])' "$section" >"/tmp/spread-$section.sh"
  if bash -eux "/tmp/spread-$section.sh" >"/tmp/spread-$section.log" 2>&1; then
    echo "ok      $section"
  else
    echo "FAILED  $section (log: /tmp/spread-$section.log in the container)"
    tail -30 "/tmp/spread-$section.log"
    status=1
  fi
done
exit $status
EOF
}

unit() {
  sync_bincraft
  lxc exec "$CONTAINER" --cwd /opt/src \
    --env PYTHONPATH=/opt/src --env PYTHONDONTWRITEBYTECODE=1 -- \
    /opt/bc/bin/python -m pytest -q -p no:cacheprovider "${@:-tests/unit}"
}

command=${1:-}
shift || true
case $command in
  setup) setup ;;
  poc) poc "$@" ;;
  spread-js) spread_js ;;
  unit) unit "$@" ;;
  *)
    sed -n '2,/^set /p' "$0" | sed '$d; s/^# \{0,1\}//'
    exit 2
    ;;
esac
