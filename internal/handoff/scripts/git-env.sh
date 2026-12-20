# Shared by every agent-side script.
#
# Git must not read the agent-writable global or system configuration; the
# GIT_CONFIG_* entries override anything the clone's own config sets, because
# background maintenance races with remove, the untracked cache does not work
# on container file systems, and a switch that recurses into submodules needs
# their commits, which arrive only after it. Optional locks stay off so that
# inspecting a clone never takes index.lock from an agent working in it.
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null GIT_NO_REPLACE_OBJECTS=1 GIT_TERMINAL_PROMPT=0 \
  GIT_OPTIONAL_LOCKS=0
export GIT_CONFIG_COUNT=3 GIT_CONFIG_KEY_0=maintenance.auto GIT_CONFIG_VALUE_0=false \
  GIT_CONFIG_KEY_1=core.untrackedCache GIT_CONFIG_VALUE_1=false \
  GIT_CONFIG_KEY_2=submodule.recurse GIT_CONFIG_VALUE_2=false
# The inside of submodules is not inspected, which would cost a git process
# for each, because work in them is not collected; a submodule moved to
# another commit still counts.
clean() {
  test -z "$(git -c core.fsmonitor=false status --porcelain=v1 --untracked-files=all --ignore-submodules=dirty "$@")"
}
