#!/bin/sh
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


# This script is created to be part of the snap package  and allows to change
# environment from default (production) to staging.
#
# It is intended to be used directly via the snap package by simply typing
# $ . <(sourcecraft.staging-env)
# or
# $ source <(sourcecraft.staging-env)
#
# It can be also sourced directly for the development purposes:
# $ . ./staging_env.sh
# or
# $ source ./staging_env.sh
#
# After enabling "staging" environment you can simply deactivate by typing
# $ deactivate

deactivate() {
    unset STORE_DASHBOARD_URL
    unset UBUNTU_ONE_SSO_URL
    unset STORE_PUBLISHER_GW
    unset CRAFT_SOURCE_STORE_GATEWAY
    unset CRAFT_SOURCE_STORE_GIT_URL
    export PS1="${ORIGINAL_PS1}"
    unset ORIGINAL_PS1
    unset -f deactivate
}

export STORE_DASHBOARD_URL="https://dashboard.staging.snapcraft.io"
export UBUNTU_ONE_SSO_URL="https://login.staging.ubuntu.com"
export STORE_PUBLISHER_GW="https://api.staging.snapcraft.io"
export CRAFT_SOURCE_STORE_GATEWAY="https://api.staging.pkg.store"
export CRAFT_SOURCE_STORE_GIT_URL="https://git.staging.snapcraftcontent.com/"

export ORIGINAL_PS1="${ORIGINAL_PS1:-}"
if [ -z "${ORIGINAL_PS1}" ]; then
    export ORIGINAL_PS1="${PS1:-}"
    PS1="(staging Source Store) ${PS1:-}"
    export PS1
fi
