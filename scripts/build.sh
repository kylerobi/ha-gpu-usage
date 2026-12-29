#!/bin/sh
# Builds the agent for every system into dist/.
set -eu
cd "$(dirname "$0")/.."
version=$(sed -n 's/.*"version": "\(.*\)".*/\1/p' custom_components/gpu_usage/manifest.json)
root=$PWD
rm -rf dist
cd agent
for target in linux/amd64 linux/arm64 windows/amd64 windows/arm64 darwin/amd64 darwin/arm64; do
	os=${target%/*} arch=${target#*/} file=gpu-usage-agent
	case $target in
		windows/amd64) name=windows ;;
		windows/arm64) name=windows-arm ;;
		darwin/amd64) name=mac-intel ;;
		darwin/arm64) name=mac-apple-silicon ;;
		linux/amd64) name=linux ;;
		linux/arm64) name=linux-arm ;;
	esac
	[ "$os" = windows ] && file=$file.exe
	mkdir -p "$root/dist/$name"
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$root/dist/$name/$file" .
	(cd "$root/dist/$name" && zip -q "$root/dist/gpu-usage-agent-$name.zip" "$file")
done
