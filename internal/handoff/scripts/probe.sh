test -n "$(ls -A -- "$workspace" 2>/dev/null)" || { echo missing; exit 0; }
cd "$workspace"
git rev-parse --verify 'HEAD^{commit}'
git symbolic-ref --quiet --short HEAD || echo
git -c core.fsmonitor=false status --porcelain=v1 --untracked-files=all | wc -l
