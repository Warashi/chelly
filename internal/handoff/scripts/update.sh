umask 0027
branch=$1 tip=$2 source=$3
cd "$workspace"
clean || { echo "agent workspace is not clean; commit or discard first" >&2; exit 1; }
bundle="${workspace}.bundle.$$"
trap 'rm -f -- "$bundle"' EXIT
cat >"$bundle"
# Without new commits there is no bundle, so only the tip is checked.
if [ -s "$bundle" ]; then
  git bundle verify --quiet "$bundle"
  git -c core.hooksPath=/dev/null fetch --quiet --no-tags --recurse-submodules=no "$bundle" "$source"
  test "$(git rev-parse --verify 'FETCH_HEAD^{commit}')" = "$tip"
else
  git cat-file -e "$tip^{commit}"
fi
previous=$(git symbolic-ref --quiet --short HEAD) || previous=
git -c core.hooksPath=/dev/null switch --quiet --force -C "$branch" "$tip"
if [ -n "$previous" ] && [ "$previous" != "$branch" ]; then
  git branch --quiet -D "$previous"
fi
