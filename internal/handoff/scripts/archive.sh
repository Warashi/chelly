# Prints the regular files of HEAD below the paths given (every file without
# paths) as git cat-file --batch records: size, mode, and the path as git
# ls-tree quotes it, then the content. cat-file without --filters and
# --textconv reads the objects as committed, so no filter or attribute of the
# clone runs, unlike git archive.
set -o pipefail
[ -e "$clone/.git" ] || { echo "agent clone is missing; run create" >&2; exit 1; }
cd "$clone"
head=$(git rev-parse --verify 'HEAD^{commit}')
git ls-tree -r --full-tree "$head" -- "$@" |
  awk -F '\t' '{ split($1, meta, " ") } meta[2] == "blob" && meta[1] != "120000" { print meta[3] " " meta[1] " " $2 }' |
  git cat-file --batch='%(objectsize) %(rest)'
