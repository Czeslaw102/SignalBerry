#!/bin/sh
# Run in a BB10 SDK environment with the go-qnx fork and the target Rust FFI.
set -eu
root=$(CDPATH='' cd "$(dirname "$0")/.." && pwd)
: "${SIGNAL_FFI_DIR:?Ustaw SIGNAL_FFI_DIR na katalog z libsignal_ffi.a dla BB10 ARMv7 softfp (libsignal v0.108.7)}"
ffi=$(CDPATH='' cd "$SIGNAL_FFI_DIR" && pwd)
test -s "$ffi/libsignal_ffi.a"
export GOOS=qnx GOARCH=arm GOARM=7 CGO_ENABLED=1 GOTOOLCHAIN=local
export CGO_CFLAGS="-O2 -Dstatic_assert=_Static_assert -Dalignof=_Alignof ${CGO_CFLAGS:-}"
export CC=${CC:-bb10-clang}
export CXX=${CXX:-bb10-clang++}
goqnx=${GOQNX:-go}
"$goqnx" tool dist list -broken | grep -qx qnx/arm || { echo 'Ten kompilator Go nie obsługuje qnx/arm.' >&2; exit 1; }
mkdir -p "$root/build"
cd "$root/engine"
export CGO_LDFLAGS="-L$ffi ${CGO_LDFLAGS:-}"
stage=$(mktemp -d "${TMPDIR:-/tmp}/signalberry-engine.XXXXXX")
trap 'rm -rf "$stage"' EXIT
trap 'exit 1' HUP INT TERM
sh "$root/scripts/ports/prepare-mautrix-signal.sh" "$goqnx" "$stage/signal"
cp qnx.work "$stage/go.work"
cp qnx.work.sum "$stage/go.work.sum"
"$goqnx" work edit -dropuse=. -use="$root/engine" -replace="go.mau.fi/mautrix-signal=$stage/signal" "$stage/go.work"
GOWORK="$stage/go.work" "$goqnx" build -buildvcs=false -trimpath -ldflags="-s -w" -o "$root/build/signalberryd" .
readelf -l "$root/build/signalberryd" | grep 'ldqnx'
