# Lists every clone below the handoff root, NUL separated: the first
# directories holding .git, not searched further and without following
# symlinks, so neither the inside of a clone nor what a link points at is
# listed.
parent=$1
case "$parent" in /?*) ;; *) exit 90 ;; esac
[ -d "$parent" ] || exit 0
find "$parent" -mindepth 1 -type d -exec test -e '{}/.git' ';' -print0 -prune
