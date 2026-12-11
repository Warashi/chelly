# Shared prelude of every agent-side script. Arguments are the workspace root
# and the clone path, followed by the script's own arguments.
#
# Git must not read the agent-writable global or system configuration; the
# GIT_CONFIG_* entries override anything the clone's own config sets, because
# background maintenance races with remove and the untracked cache does not
# work on container file systems.
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null GIT_NO_REPLACE_OBJECTS=1 GIT_TERMINAL_PROMPT=0
export GIT_CONFIG_COUNT=2 GIT_CONFIG_KEY_0=maintenance.auto GIT_CONFIG_VALUE_0=false \
  GIT_CONFIG_KEY_1=core.untrackedCache GIT_CONFIG_VALUE_1=false
parent=$1 workspace=$2
shift 2
case "$workspace" in "$parent"/?*/?*) ;; *) exit 90 ;; esac
case "$workspace" in *..*) exit 90 ;; esac
clean() {
  test -z "$(git -c core.fsmonitor=false status --porcelain=v1 --untracked-files=all "$@")"
}
