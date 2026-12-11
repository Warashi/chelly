# Lists the clones below a directory of the workspace root, one per line:
# path, HEAD, branch, and the number of uncommitted changes, tab separated.
# A directory holding .git is a clone and is not searched further, so the
# submodules and nested repositories of a clone are not listed.
parent=$1 dir=$2
case "$dir" in "$parent" | "$parent"/?*) ;; *) exit 90 ;; esac
case "$dir" in *..*) exit 90 ;; esac
[ -d "$dir" ] || exit 0
find "$dir" -mindepth 1 -type d -exec test -e '{}/.git' ';' -print -prune |
  while IFS= read -r clone; do
    head=$(git -C "$clone" rev-parse --verify --quiet 'HEAD^{commit}') || head=
    branch=$(git -C "$clone" symbolic-ref --quiet --short HEAD) || branch=
    dirty=$(git -C "$clone" -c core.fsmonitor=false status --porcelain=v1 --untracked-files=all 2>/dev/null | wc -l)
    printf '%s\t%s\t%s\t%s\n' "$clone" "$head" "$branch" "$dirty"
  done
