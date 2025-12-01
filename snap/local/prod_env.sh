#!/bin/sh
# Copyright 2025 Canonical Ltd.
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


# This script is created to be part of the snap package and allows to change
# the environment to production.
#
# It is intended to be used directly via the snap package by simply typing
# $ . <(sourcecraft.prod-env)
# or
# $ source <(sourcecraft.prod-env)
#
# It can be also sourced directly for the development purposes:
# $ . ./prod_env.sh
# or
# $ source ./prod_env.sh
#
# After enabling the "prod" environment you can simply deactivate by typing
# $ deactivate

deactivate() {
    unset CRAFT_SD_ENV
    export PS1="${ORIGINAL_PS1}"
    unset -f deactivate
    unset ORIGINAL_PS1
}

export CRAFT_SD_ENV="PROD"

export ORIGINAL_PS1="${ORIGINAL_PS1:-}"
if [ -z "${ORIGINAL_PS1}" ]; then
    export ORIGINAL_PS1="${PS1:-}"
    PS1="(prod Source Store) ${PS1:-}"
    export PS1
fi
