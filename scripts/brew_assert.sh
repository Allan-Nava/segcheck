#!/bin/sh
# SC-109: after `brew install --cask`, the two properties the cask's install hook exists for
# (SC-65): the binary runs — an ad-hoc signed binary still in quarantine dies on SIGKILL,
# exit 137, with no output — and it carries no com.apple.quarantine attribute.
set -eu

bin="$(command -v segcheck)" || { echo "::error::segcheck is not on PATH after the install"; exit 1; }
real="$(readlink -f "$bin")"
echo "installed: $bin -> $real"

out="$(segcheck version)" || { echo "::error::segcheck version exited $? — still quarantined?"; exit 1; }
echo "$out"
case "$out" in
  *dev*) echo "::error::a released cask must not carry the dev version: $out"; exit 1 ;;
esac

if /usr/bin/xattr -l "$real" 2>/dev/null | grep -qi com.apple.quarantine; then
  echo "::error::$real still has com.apple.quarantine: the install hook did not run"
  exit 1
fi
echo "no quarantine attribute on $real"
