set -eu
umask 077
cd "$HOME/UnimichMedia"
ensure_dir() {
    test ! -L "$1" && { test -d "$1" || mkdir "$1"; }
}
ensure_dir Resolve
while IFS="$(printf '\t')" read -r batch id name file; do
    day=${batch%/*}
    ensure_dir "Resolve/$day"
    ensure_dir "Resolve/$batch"
    ensure_dir "Resolve/$batch/Media"
    dir="Resolve/$batch/Media/$id"
    ensure_dir "$dir"
    dest="$dir/$name"
    target="../../../../../Originals/$file"
    if test -L "$dest"; then
        test "$(readlink "$dest")" = "$target"
    else
        test ! -e "$dest"
        ln -s "$target" "$dest"
    fi
done
