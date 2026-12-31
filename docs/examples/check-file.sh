#!/bin/sh
set -eu
test -s "$1"
printf '%s has %s lines\n' "$1" "$(wc -l < "$1")"
