# Prelude of scripts that work on one clone. Arguments are the workspace root
# and the clone path, followed by the script's own arguments.
parent=$1 workspace=$2
shift 2
case "$workspace" in "$parent"/?*/?*) ;; *) exit 90 ;; esac
case "$workspace" in *..*) exit 90 ;; esac
