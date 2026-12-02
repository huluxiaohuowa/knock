#!/usr/bin/env bash
set -euo pipefail
source_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
destination=${1:-$source_dir}
version=$(<"$source_dir/console-dist/build-version")
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo 'Expected a released console bundle.' >&2; exit 1; }

umask 022
root=$destination/console
mkdir -p "$root"
exec 9>"$root/.deploy.lock"
flock 9
if [[ ! -d "$root/$version" ]]; then
    stage=$(mktemp -d "$root/.stage.XXXXXX")
    trap 'rm -rf -- "$stage"' EXIT
    chmod 0755 "$stage"
    # Keep content-hashed assets used by browsers that opened an older page.
    if [[ -d "$root/current" ]]; then
        find "$root/current/" -maxdepth 1 -type f \( -name '*-*.js' -o -name '*-*.css' \) \
            -exec cp -p {} "$stage/" \;
    fi
    cp -R "$source_dir/console-dist/." "$stage/"
    test -s "$stage/index.html"
    mv -T "$stage" "$root/$version"
    trap - EXIT
fi
link=$(mktemp "$root/.current.XXXXXX")
rm -f "$link"
ln -s "$version" "$link"
mv -Tf "$link" "$root/current"
printf 'Console %s is available in %s\n' "$version" "$root/current"
