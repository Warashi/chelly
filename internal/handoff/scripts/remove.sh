rm -rf -- "$clone"
dir=${clone%/*}
while [ "$dir" != "$parent" ] && rmdir -- "$dir" 2>/dev/null; do
  dir=${dir%/*}
done
