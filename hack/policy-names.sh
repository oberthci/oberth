#!/usr/bin/env bash
set -Eeuo pipefail
cd "$(dirname "$0")/.."
names=${OBERTH_SECRETS_DIR:-}/oberth/policy/names
identity=${OBERTH_SECRETS_DIR:-}/oberth/policy/identity
[[ -n ${OBERTH_SECRETS_DIR:-} && -s $names && -f $names ]] || { echo 'Names policy is missing; store and grant it for this step.' >&2; exit 1; }
[[ -s $identity && -f $identity ]] || { echo 'Identity oberth/policy/identity is missing; store and grant it.' >&2; exit 1; }
# The guards check history against the repository identity; a step has no Git config of its own.
line=$(<"$identity")
pattern='^([^<>]*[^<> ]) <([^<> ]+)>$'
[[ $line != *$'\n'* && $line =~ $pattern ]] || { echo 'Identity must be one "Name <email>" line; store it again.' >&2; exit 1; }
count=${GIT_CONFIG_COUNT:-0}
author=("GIT_CONFIG_COUNT=$((count + 2))" "GIT_CONFIG_KEY_$count=user.name" "GIT_CONFIG_VALUE_$count=${BASH_REMATCH[1]}"
    "GIT_CONFIG_KEY_$((count + 1))=user.email" "GIT_CONFIG_VALUE_$((count + 1))=${BASH_REMATCH[2]}")
unset OBERTH_SECRETS_DIR OBERTH_GUARDS_NAMES_FILE
env "${author[@]}" OBERTH_GUARDS_NAMES_FILE="$names" python3 -I hack/guards/run.py names HEAD
env "${author[@]}" python3 -I hack/history.py HEAD
