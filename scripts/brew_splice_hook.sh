#!/bin/sh
# SC-109: put the install hook of a freshly rendered cask into the published one.
#
#   brew_splice_hook.sh RENDERED PUBLISHED
#
# A snapshot release renders the cask the current .goreleaser.yaml would publish, but its URLs
# point at a release that does not exist; the published cask's URLs and checksums are real. So
# the hook block (`  postflight do` / `  postflight_steps do` / the preflight pair, up to its
# `  end` at the same indent) is taken from the first and replaces the one in the second.
#
# It fails loudly unless each file has exactly one such block: a splice that silently matched
# nothing would install the old hook and prove nothing.
set -eu

[ $# -eq 2 ] || { echo "usage: brew_splice_hook.sh RENDERED PUBLISHED" >&2; exit 2; }
rendered=$1 published=$2

hook() { # print the hook block of $1; exit 1 unless there is exactly one
	awk '
		/^  (post|pre)flight(_steps)? do$/ { n++; on = 1 }
		on { print }
		on && /^  end$/ { on = 0 }
		END { exit n == 1 ? 0 : 1 }
	' "$1"
}

new=$(hook "$rendered") || { echo "$rendered: want exactly one install hook block" >&2; exit 1; }
hook "$published" >/dev/null || { echo "$published: want exactly one install hook block" >&2; exit 1; }

tmp=$(mktemp)
NEW="$new" awk '
	/^  (post|pre)flight(_steps)? do$/ { print ENVIRON["NEW"]; skip = 1; next }
	skip && /^  end$/ { skip = 0; next }
	!skip { print }
' "$published" >"$tmp"

grep -qF "$(printf '%s\n' "$new" | head -1)" "$tmp" || { echo "the splice did not take" >&2; rm -f "$tmp"; exit 1; }
mv "$tmp" "$published"
echo "spliced: $(printf '%s\n' "$new" | head -1 | sed 's/^ *//')"
