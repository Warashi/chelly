umask 0027
cd "$workspace"
bundle="${workspace}.bundle.$$"
trap 'rm -f -- "$bundle"' EXIT
cat >"$bundle"
# Refs already in the clone make no bundle; then only the objects are checked.
if [ -s "$bundle" ]; then
  git bundle verify --quiet "$bundle"
  git bundle unbundle "$bundle" >/dev/null
fi
git for-each-ref --format="delete %(refname)" refs/remotes/upstream/ | git update-ref --stdin
while [ $# -gt 0 ]; do
  git cat-file -e "$2^{commit}"
  git update-ref "refs/remotes/upstream/$1" "$2"
  shift 2
done
