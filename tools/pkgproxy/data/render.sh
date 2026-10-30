#!/bin/sh
# SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
#
# SPDX-License-Identifier: Apache-2.0

# Renders pkgproxy.blend to a 512x512 transparent PNG, suitable for scaling
# down to an icon. Works with a native Blender (Linux, macOS) and, under WSL,
# with the Windows Blender, which is run through interop.
#
# Usage: render.sh [output.png]    (default: pkgproxy.png next to this script)
#
# Set BLENDER to the executable to use, otherwise "blender" from PATH is tried,
# then the newest Windows install under /mnt/c.

set -eu

here=$(cd "$(dirname "$0")" && pwd)
blend=$here/pkgproxy.blend
out=${1:-$here/pkgproxy.png}
size=512

find_blender() {
	if [ -n "${BLENDER:-}" ]; then
		printf '%s\n' "$BLENDER"
	elif command -v blender >/dev/null 2>&1; then
		command -v blender
	else
		# Newest version wins; the glob is quoted away from the shell.
		for d in /mnt/c/Program\ Files/Blender\ Foundation/Blender\ */; do
			[ -x "${d}blender.exe" ] && printf '%s\n' "${d}blender.exe"
		done | sort -V | tail -n 1
	fi
}

bl=$(find_blender)
if [ -z "$bl" ]; then
	echo "cannot find Blender: install it or set BLENDER=/path/to/blender" >&2
	exit 1
fi

# A Windows executable needs Windows paths; a native one takes ours as is.
case $bl in
*.exe) topath() { wslpath -w "$1"; } ;;
*) topath() { printf '%s\n' "$1"; } ;;
esac

# Blender substitutes the frame number for the hashes, so render to a
# temporary name and move the result into place.
tmpdir=$(mktemp -d "${TMPDIR:-/tmp}/pkgproxy-icon.XXXXXX")
trap 'rm -rf "$tmpdir"' EXIT INT TERM

"$bl" -b "$(topath "$blend")" \
	--python-expr "import bpy; r = bpy.context.scene.render; r.resolution_x = r.resolution_y = $size; r.resolution_percentage = 100" \
	-o "$(topath "$tmpdir")/icon_####" -F PNG -x 1 -f 1

mv "$tmpdir/icon_0001.png" "$out"
echo "rendered $out"
