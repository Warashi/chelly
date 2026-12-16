umask 0027
export GIT_LITERAL_PATHSPECS=1
path=$1 commit=$2
cd "$clone"
test "$(git ls-tree --format="%(objecttype) %(objectname)" HEAD -- "$path")" = "commit $commit" || exit 90
bundle="${clone}.bundle.$$"
trap 'rm -f -- "$bundle"' EXIT
cat >"$bundle"
if [ ! -e "$path/.git" ]; then
  git init --quiet --template= -- "$path"
fi
git -C "$path" -c core.hooksPath=/dev/null fetch --quiet --no-tags --recurse-submodules=no "$bundle" refs/chelly-handoff/transfer
test "$(git -C "$path" rev-parse --verify 'FETCH_HEAD^{commit}')" = "$commit"
git -C "$path" -c core.hooksPath=/dev/null switch --quiet --detach "$commit"
git submodule --quiet absorbgitdirs -- "$path"
git -C "$path" -c core.fsmonitor=false status --porcelain=v1 --untracked-files=all | wc -l | grep -qx 0 || { echo "submodule $path is not clean after checkout" >&2; exit 1; }
