#!/usr/bin/env bash
set -Eeuo pipefail
cd "${BASH_SOURCE[0]%/*}/.."
[[ $# == 1 && $1 == /* && ! -e $1 ]] || { echo 'Use a fresh absolute font directory.' >&2; exit 1; }
fonts=$1
mkdir -p "$fonts/cache"
while read -r digest url; do
    [[ $digest =~ ^[0-9a-f]{64}$ && $url == https://* ]] || { echo 'Font input pin is invalid.' >&2; exit 1; }
    archive="$fonts/${url##*/}"
    curl --disable --fail --silent --show-error --location --proto '=https' --proto-redir '=https' \
        --max-time 90 --max-filesize 20971520 --retry 2 --output "$archive" "$url"
    # Extract verified data files as the step user; never run package scripts.
    python3 -I hack/browser-fonts.py "$archive" "$fonts/data" "$digest"
done < hack/browser-fonts.lock
cat > "$fonts/fonts.conf" <<FONTCONFIG
<?xml version="1.0"?>
<!DOCTYPE fontconfig SYSTEM "urn:fontconfig:fonts.dtd">
<fontconfig>
  <include>/etc/fonts/fonts.conf</include>
  <dir>$fonts/data</dir>
  <cachedir>$fonts/cache</cachedir>
</fontconfig>
FONTCONFIG
printf '%s\n' "$fonts/fonts.conf"
