umask 0077
base=$1
cd "$workspace"
test "$(git rev-parse --verify 'HEAD^{commit}')" != "$base" ||
  { echo "agent created no commits" >&2; exit 1; }
clean || { echo "agent workspace is not clean; commit or discard first" >&2; exit 1; }
# Whatever HEAD points to is collected, so the agent may or may not branch.
ref=$(git symbolic-ref --quiet HEAD) || ref=HEAD
bundle="${workspace}.bundle.$$"
trap 'rm -f -- "$bundle"' EXIT
git -c core.hooksPath=/dev/null bundle create --quiet "$bundle" "^$base" "$ref"
cat "$bundle"
