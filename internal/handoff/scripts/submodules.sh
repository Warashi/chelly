umask 0027
export GIT_LITERAL_PATHSPECS=1
cd "$clone"
bundles="${clone}.submodules.$$"
trap 'rm -f -- "$bundles" "$bundles".*' EXIT
cat >"$bundles"
# Each submodule takes its bundle out of the concatenation and checks out its
# commit, in parallel; the arguments are the index, the offset and size of
# the bundle, the path, and the commit.
receive() {
  index=$1 offset=$2 size=$3 path=$4 commit=$5
  test "$(git ls-tree --format="%(objecttype) %(objectname)" HEAD -- "$path")" = "commit $commit" || exit 90
  part="$bundles.$index"
  tail -c +"$((offset + 1))" -- "$bundles" | head -c "$size" >"$part"
  if [ ! -e "$path/.git" ]; then
    git init --quiet --template= -- "$path"
  fi
  git -C "$path" -c core.hooksPath=/dev/null fetch --quiet --no-tags --recurse-submodules=no "$part" \
    refs/chelly-handoff/transfer
  rm -f -- "$part"
  test "$(git -C "$path" rev-parse --verify 'FETCH_HEAD^{commit}')" = "$commit"
  # Work inside submodules is never collected, and the checks before an
  # update do not look for it, so it is overwritten rather than stopping
  # the update halfway.
  git -C "$path" -c core.hooksPath=/dev/null switch --quiet --detach --force "$commit"
  test -z "$(git -C "$path" -c core.fsmonitor=false status --porcelain=v1 --untracked-files=no)" ||
    { echo "submodule $path is not clean after checkout" >&2; exit 1; }
}
export -f receive
export bundles
jobs=() paths=() index=0 offset=0
while [ $# -gt 0 ]; do
  jobs+=("$index" "$offset" "$3" "$1" "$2") paths+=("$1")
  index=$((index + 1)) offset=$((offset + $3))
  shift 3
done
test "$offset" -eq "$(wc -c <"$bundles")"
printf '%s\0' "${jobs[@]}" | xargs -0 -r -n 5 -P "$(nproc 2>/dev/null || echo 4)" bash -euc 'receive "$@"' bash
git submodule --quiet absorbgitdirs -- "${paths[@]}"
