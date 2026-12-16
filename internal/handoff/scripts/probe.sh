test -n "$(ls -A -- "$clone" 2>/dev/null)" || { echo missing; exit 0; }
cd "$clone"
git rev-parse --verify 'HEAD^{commit}'
git symbolic-ref --quiet --short HEAD || echo
git -c core.fsmonitor=false status --porcelain=v1 --untracked-files=all --ignore-submodules=dirty | wc -l
