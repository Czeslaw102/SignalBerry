#!/bin/sh
set -eu
root=$(CDPATH='' cd "$(dirname "$0")/.." && pwd)
: "${SIGNAL_FFI_DIR:?Ustaw SIGNAL_FFI_DIR na katalog z linuksowym libsignal_ffi.a dla v0.108.7}"
lib=$(CDPATH='' cd "$SIGNAL_FFI_DIR" && pwd)
test -s "$lib/libsignal_ffi.a"
export CGO_ENABLED=1 LIBRARY_PATH="$lib${LIBRARY_PATH:+:$LIBRARY_PATH}"
mkdir -p "$root/build"
cd "$root/engine"
go build -mod=readonly -buildvcs=false -trimpath -ldflags="-s -w" -o "$root/build/signalberryd-linux" .
go test -mod=readonly -buildvcs=false ./...
