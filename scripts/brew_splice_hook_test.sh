#!/bin/sh
# SC-109: scripts/brew_splice_hook.sh against fixture casks. The brew workflow installs what
# the splice produces, so a splice that matched nothing would install the old hook and still
# go green: these cases are the guard against that.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
fail=0
bad() { echo "FAIL: $*"; fail=1; }

cat >"$dir/published.rb" <<'RB'
cask "segcheck" do
  version "0.5.0"
  sha256 "real"
  binary "segcheck"

  postflight do
    system_command "/usr/bin/xattr", args: ["-dr", "com.apple.quarantine", "#{staged_path}/segcheck"]
  end

  zap :not_required
end
RB
cat >"$dir/rendered.rb" <<'RB'
cask "segcheck" do
  version "0.5.1-SNAPSHOT-abc"
  sha256 "fake"
  binary "segcheck"

  postflight_steps do
    on_macos do
      run "/usr/bin/xattr", args: ["-dr", "com.apple.quarantine", "{{staged_path}}/segcheck"], must_succeed: false
    end
  end

  zap :not_required
end
RB

cp "$dir/published.rb" "$dir/out.rb"
sh "$here/brew_splice_hook.sh" "$dir/rendered.rb" "$dir/out.rb" >/dev/null || bad "a valid splice failed"
grep -q 'postflight_steps do' "$dir/out.rb" || bad "the rendered hook is missing"
grep -q 'must_succeed: false' "$dir/out.rb" || bad "the rendered hook lost its body"
grep -q 'system_command' "$dir/out.rb" && bad "the old hook is still there"
grep -q 'sha256 "real"' "$dir/out.rb" || bad "the published checksum was not kept"
grep -q 'version "0.5.0"' "$dir/out.rb" || bad "the published version was not kept"
grep -q 'zap :not_required' "$dir/out.rb" || bad "what follows the hook was lost"
[ "$(grep -c '^  end$' "$dir/out.rb")" -eq 1 ] || bad "the hook block's end is not balanced"

# Nothing to splice, or ambiguity: an error, and the file left alone.
printf 'cask "x" do\nend\n' >"$dir/none.rb"
cp "$dir/published.rb" "$dir/keep.rb"
sh "$here/brew_splice_hook.sh" "$dir/none.rb" "$dir/keep.rb" 2>/dev/null && bad "a rendered cask without a hook was accepted"
cmp -s "$dir/published.rb" "$dir/keep.rb" || bad "a refused splice still changed the published cask"
cat "$dir/rendered.rb" "$dir/rendered.rb" >"$dir/two.rb"
sh "$here/brew_splice_hook.sh" "$dir/two.rb" "$dir/keep.rb" 2>/dev/null && bad "two hook blocks were accepted"
sh "$here/brew_splice_hook.sh" "$dir/rendered.rb" "$dir/none.rb" 2>/dev/null && bad "a published cask without a hook was accepted"

[ $fail -eq 0 ] && echo "brew_splice_hook: ok"
exit $fail
