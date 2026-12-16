# Lists the clones below a directory of the handoff root, one per line:
# path, HEAD, branch, and the number of uncommitted changes, tab separated.
# A directory holding .git is a clone and is not searched further, so the
# submodules and nested repositories of a clone are not listed.
parent=$1 dir=$2
case "$dir" in "$parent" | "$parent"/?*) ;; *) exit 90 ;; esac
case "$dir" in *..*) exit 90 ;; esac
[ -d "$dir" ] || exit 0
# Clones are inspected in parallel, each printing its line with one printf,
# which a pipe keeps whole.
inspect() {
  clone=$1
  head=$(git -C "$clone" rev-parse --verify --quiet 'HEAD^{commit}') || head=
  branch=$(git -C "$clone" symbolic-ref --quiet --short HEAD) || branch=
  # Inspecting every submodule costs a git process each; a submodule moved to
  # another commit is still counted.
  dirty=$(git -C "$clone" -c core.fsmonitor=false status --porcelain=v1 --untracked-files=all \
    --ignore-submodules=dirty 2>/dev/null | wc -l)
  printf '%s\t%s\t%s\t%s\n' "$clone" "$head" "$branch" "$dirty"
}
export -f inspect
find "$dir" -mindepth 1 -type d -exec test -e '{}/.git' ';' -print0 -prune |
  xargs -0 -r -n 1 -P "$(nproc 2>/dev/null || echo 4)" bash -c 'inspect "$1"' bash
