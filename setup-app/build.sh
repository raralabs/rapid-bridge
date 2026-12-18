#!/usr/bin/env bash
# Builds RapidBridgeSetup.exe (64-bit Windows) into ../installer/out/.
# Runs on any machine with Go.
#   ./build.sh 1.0.1
#   DIRECTORY_URL=https://catalog.example.com ./build.sh 1.0.1
# With DIRECTORY_URL (the Rapid directory's base address, see
# pkg/directory), Setup offers its Rapid clients and its list of banks;
# without it, neither.
set -euo pipefail
cd "$(dirname "$0")"
version="${1:?usage: build.sh <version>}"

# Icon, version info and a manifest that asks for administrator rights
# (the keys are in an administrators-only folder).
go run github.com/tc-hib/go-winres@v0.3.3 simply \
  --icon build/icon.png --manifest gui --admin --arch amd64 \
  --product-name "Rapid Bridge" --file-description "Rapid Bridge Setup" \
  --product-version "$version" --file-version "$version" \
  --original-filename RapidBridgeSetup.exe --copyright "Rara Labs" \
  --out rsrc

mkdir -p ../installer/out
GOOS=windows GOARCH=amd64 go build -trimpath \
  -ldflags "-H windowsgui -s -w -X main.version=$version -X main.directoryURL=${DIRECTORY_URL:-}" \
  -o ../installer/out/RapidBridgeSetup.exe .
echo "Built ../installer/out/RapidBridgeSetup.exe"
