#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
root=$PWD
stage=$(mktemp -d)
src="$stage/parse-dynamic"
mkdir -p "$src/config/rules" "$root/dist"
cp go.mod go.sum README.md README-TEKNIS.md SOP-DEPLOY-ROLLBACK.md .env.example "$src/"
mkdir -p "$src/scripts"
cp scripts/create-logactivity.sql "$src/scripts/"
cp config/rules/*.json "$src/config/rules/"
find cmd internal pkg -type f -name '*.go' -exec sh -c '
  dest=$1
  shift
  for file do
    mkdir -p "$dest/$(dirname "$file")"
    cp "$file" "$dest/$file"
  done
' sh "$src" {} +
export GOWORK=off
go mod vendor -o "$src/vendor"
cd "$stage"
zip -qr ParseDynamic-Source-Offline.zip parse-dynamic
mv ParseDynamic-Source-Offline.zip "$root/dist/"
echo "Created $root/dist/ParseDynamic-Source-Offline.zip"
