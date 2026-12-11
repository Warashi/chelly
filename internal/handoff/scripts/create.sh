umask 0027
base=$1 branch=$2
# An empty directory is accepted: chelly run creates bind mount sources.
if [ -L "$workspace" ] || { [ -e "$workspace" ] && [ -n "$(ls -A -- "$workspace")" ]; }; then
  echo "workspace already exists: $workspace" >&2
  exit 1
fi
mkdir -p -- "${workspace%/*}"
bundle="${workspace}.bundle.$$"
trap 'rm -f -- "$bundle"' EXIT
cat >"$bundle"
mkdir -p -- "$workspace"
# A create from a commit sends a ref outside refs/heads, which the default
# refspec of clone would not fetch.
git -c init.defaultBranch="$branch" clone --quiet --no-checkout --template= \
  -c "remote.origin.fetch=+refs/chelly-handoff/*:refs/remotes/origin/chelly-handoff/*" \
  "$bundle" "$workspace"
cd "$workspace"
git remote remove origin
git -c core.hooksPath=/dev/null switch --quiet -c "$branch" "$base"
test "$(git rev-parse HEAD)" = "$base"
clean || { echo "new agent workspace is not clean" >&2; exit 1; }
