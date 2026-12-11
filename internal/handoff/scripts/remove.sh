rm -rf -- "$workspace"
dir=${workspace%/*}
while [ "$dir" != "$parent" ] && rmdir -- "$dir" 2>/dev/null; do
  dir=${dir%/*}
done
