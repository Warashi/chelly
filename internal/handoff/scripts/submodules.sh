umask 0027
export GIT_LITERAL_PATHSPECS=1
cd "$clone"
staging="${clone}.submodules.$$"
trap 'rm -rf -- "$staging" "$staging.bundle"' EXIT
cat >"$staging.bundle"
git init --quiet --bare --template= -- "$staging"
git -C "$staging" -c core.hooksPath=/dev/null fetch --quiet --no-tags "$staging.bundle" 'refs/chelly-handoff/*:refs/chelly-handoff/*'
# Each submodule fetches its own commit from the staging repository, in
# parallel; the arguments are its index, path, and commit.
receive() {
  index=$1 path=$2 commit=$3
  test "$(git ls-tree --format="%(objecttype) %(objectname)" HEAD -- "$path")" = "commit $commit" || exit 90
  if [ ! -e "$path/.git" ]; then
    git init --quiet --template= -- "$path"
  fi
  git -C "$path" -c core.hooksPath=/dev/null fetch --quiet --no-tags --recurse-submodules=no "$staging" \
    "refs/chelly-handoff/submodule/$index"
  test "$(git -C "$path" rev-parse --verify 'FETCH_HEAD^{commit}')" = "$commit"
  git -C "$path" -c core.hooksPath=/dev/null switch --quiet --detach "$commit"
  test -z "$(git -C "$path" -c core.fsmonitor=false status --porcelain=v1 --untracked-files=all)" ||
    { echo "submodule $path is not clean after checkout" >&2; exit 1; }
}
export -f receive
export staging
jobs=() paths=() index=0
while [ $# -gt 0 ]; do
  jobs+=("$index" "$1" "$2") paths+=("$1")
  index=$((index + 1))
  shift 2
done
printf '%s\0' "${jobs[@]}" | xargs -0 -r -n 3 -P "$(nproc 2>/dev/null || echo 4)" bash -euc 'receive "$@"' bash
git submodule --quiet absorbgitdirs -- "${paths[@]}"
