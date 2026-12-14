#!/bin/sh
# Build an experimental engine with direct call signalling enabled on request.
set -eu

root=$(CDPATH='' cd "$(dirname "$0")/.." && pwd)
: "${SIGNAL_FFI_DIR:?Set SIGNAL_FFI_DIR to the libsignal FFI directory for the selected target}"
ffi=$(CDPATH='' cd "$SIGNAL_FFI_DIR" && pwd)
test -s "$ffi/libsignal_ffi.a"
target=${1:-linux}
case "$target" in
    linux) compiler=${GOHOST:-go} ;;
    bb10) compiler=${GOQNX:-go} ;;
    *) echo "Usage: $0 [linux|bb10]" >&2; exit 1 ;;
esac

stage=$(mktemp -d "${TMPDIR:-/tmp}/signalberry-call-probe.XXXXXX")
trap 'rm -rf "$stage"' EXIT
trap 'exit 1' HUP INT TERM
cd "$root/engine"
export GOTOOLCHAIN=local CGO_ENABLED=1
mkdir -p "$root/build"
sh "$root/scripts/ports/prepare-mautrix-signal.sh" "$compiler" "$stage/signal"
patch -d "$stage/signal" -p1 --batch --forward < "$root/scripts/ports/mautrix-signal-calls.patch"

if [ "$target" = linux ]; then
    export GOWORK=off LIBRARY_PATH="$ffi${LIBRARY_PATH:+:$LIBRARY_PATH}"
    cp go.mod "$stage/probe.mod"
    cp go.sum "$stage/probe.sum"
    "$compiler" mod edit -modfile="$stage/probe.mod" -replace="go.mau.fi/mautrix-signal=$stage/signal"
    "$compiler" test -mod=readonly -modfile="$stage/probe.mod" -buildvcs=false ./...
    output="$root/build/signalberryd-call-probe-linux"
    "$compiler" build -mod=readonly -modfile="$stage/probe.mod" -buildvcs=false -trimpath -ldflags="-s -w" -o "$output" .
else
    export GOOS=qnx GOARCH=arm GOARM=7
    export CC=${CC:-bb10-clang} CXX=${CXX:-bb10-clang++}
    export CGO_CFLAGS="-O2 -Dstatic_assert=_Static_assert -Dalignof=_Alignof ${CGO_CFLAGS:-}"
    export CGO_LDFLAGS="-L$ffi ${CGO_LDFLAGS:-}"
    "$compiler" tool dist list -broken | grep -qx qnx/arm
    cp qnx.work "$stage/go.work"
    cp qnx.work.sum "$stage/go.work.sum"
    "$compiler" work edit -dropuse=. -use="$root/engine" -replace="go.mau.fi/mautrix-signal=$stage/signal" "$stage/go.work"
    output="$root/build/signalberryd-call-probe"
    GOWORK="$stage/go.work" "$compiler" build -buildvcs=false -trimpath -ldflags="-s -w" -o "$output" .
    readelf -l "$output" | grep 'ldqnx'
fi
printf '%s\n' "$output"
