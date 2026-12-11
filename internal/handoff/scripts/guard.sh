# Prelude of scripts that work on one clone. Arguments are the handoff root
# and the clone path, followed by the script's own arguments.
parent=$1 clone=$2
shift 2
case "$clone" in "$parent"/?*/?*) ;; *) exit 90 ;; esac
case "$clone" in *..*) exit 90 ;; esac
