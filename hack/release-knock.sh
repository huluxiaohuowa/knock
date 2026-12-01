#!/usr/bin/env bash
set -euo pipefail

level=${1:-patch}
case "$level" in
  patch|minor|major) ;;
  *) printf 'Usage: %s [patch|minor|major] [--dry-run]\n' "$0" >&2; exit 2 ;;
esac
if (( $# > 2 )) || [[ -n ${2:-} && $2 != --dry-run ]]; then
  printf 'Usage: %s [patch|minor|major] [--dry-run]\n' "$0" >&2
  exit 2
fi

git fetch origin main --tags
if [[ -n $(git status --porcelain) || $(git rev-parse HEAD) != "$(git rev-parse origin/main)" ]]; then
  printf 'Release from a clean checkout of origin/main.\n' >&2
  exit 1
fi

tags=$(git tag --list 'knock-v*' 'v*' --format='%(refname:short) %(contents:subject)')
major=-1
minor=0
patch=0
while read -r tag subject; do
  version=${tag#knock-}
  version=${version%+knock}
  if [[ $tag != knock-v* && $subject != "Knock Server release $version" ]]; then
    continue
  fi
  if [[ $version =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
    a=${BASH_REMATCH[1]}
    b=${BASH_REMATCH[2]}
    c=${BASH_REMATCH[3]}
    if (( a > major || (a == major && (b > minor || (b == minor && c > patch))) )); then
      major=$a
      minor=$b
      patch=$c
    fi
  fi
done <<< "$tags"
if (( major < 0 )); then
  printf 'No existing Knock release tag found.\n' >&2
  exit 1
fi

case "$level" in
  patch) patch=$((patch + 1)) ;;
  minor) minor=$((minor + 1)); patch=0 ;;
  major) major=$((major + 1)); minor=0; patch=0 ;;
esac
minor=$((minor + patch / 1000))
patch=$((patch % 1000))
major=$((major + minor / 1000))
minor=$((minor % 1000))

next="v$major.$minor.$patch"
tag=$next
if git show-ref --verify --quiet "refs/tags/$tag"; then
  tag="$next+knock"
fi
if git show-ref --verify --quiet "refs/tags/$tag"; then
  printf 'Tag already exists: %s\n' "$tag" >&2
  exit 1
fi
printf '%s\n' "$next"
if [[ ${2:-} != --dry-run ]]; then
  git tag -a "$tag" -m "Knock Server release $next"
  git push origin "refs/tags/$tag"
fi
