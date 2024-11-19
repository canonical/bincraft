#!/bin/bash
# Copyright 2024 Canonical Ltd.
#
# This program is free software: you can redistribute it and/or modify it
# under the terms of the GNU General Public License version 3, as published
# by the Free Software Foundation.
#
# This program is distributed in the hope that it will be useful, but WITHOUT
# ANY WARRANTY; without even the implied warranties of MERCHANTABILITY,
# SATISFACTORY QUALITY, or FITNESS FOR A PARTICULAR PURPOSE.  See the GNU
# General Public License for more details.
#
# You should have received a copy of the GNU General Public License along
# with this program.  If not, see <http://www.gnu.org/licenses/>.

export LAUNCHPAD_INSTANCE="${LAUNCHPAD_INSTANCE:-production}"
if [ "${LAUNCHPAD_INSTANCE}" = "staging" ] || [ "${LAUNCHPAD_INSTANCE}" = "qastaging" ]; then
  # This is location inside a snap and it's tested in spread test `staging-detect`
  # SC1091 (info): Not following
  # shellcheck disable=SC1091
  . "${SNAP}/scripts/staging_env.sh"
fi

exec "$@"
