#!/usr/bin/env bash
# Copies examples/hello-web into ./sources/hello-web as a fresh git repo, so
# the factory can use it as a local project (/mnt/source/hello-web).
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
dest="${1:-$root/sources/hello-web}"
if [[ -e "$dest" ]]; then echo "$dest exists" >&2; exit 1; fi
mkdir -p "$dest"
cp -R "$root/examples/hello-web/." "$dest/"
cd "$dest"
git init -q -b main
git add -A
git -c user.name=you -c user.email=you@localhost commit -q -m "hello-web: initial commit"
echo "Created $dest. In thefactory, add a project with source path /mnt/source/$(basename "$dest")."
