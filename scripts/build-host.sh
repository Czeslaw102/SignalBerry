#!/bin/sh
set -eu
root=$(CDPATH='' cd "$(dirname "$0")/.." && pwd)
: "${SIGNAL_FFI_DIR:?Ustaw SIGNAL_FFI_DIR na katalog z linuksowym libsignal_ffi.a dla v0.108.7}"
lib=$(CDPATH='' cd "$SIGNAL_FFI_DIR" && pwd)
test -s "$lib/libsignal_ffi.a"
export GOWORK=off CGO_ENABLED=1 LIBRARY_PATH="$lib${LIBRARY_PATH:+:$LIBRARY_PATH}"
mkdir -p "$root/build"
cd "$root/engine"
stage=$(mktemp -d "${TMPDIR:-/tmp}/signalberry-host.XXXXXX")
trap 'rm -rf "$stage"' EXIT
trap 'exit 1' HUP INT TERM
sh "$root/scripts/ports/prepare-mautrix-signal.sh" go "$stage/signal"
cp go.mod "$stage/host.mod"
cp go.sum "$stage/host.sum"
go mod edit -modfile="$stage/host.mod" -replace="go.mau.fi/mautrix-signal=$stage/signal"
go build -mod=readonly -modfile="$stage/host.mod" -buildvcs=false -trimpath -ldflags="-s -w" -o "$root/build/signalberryd-linux" .
go test -mod=readonly -modfile="$stage/host.mod" -buildvcs=false ./...
