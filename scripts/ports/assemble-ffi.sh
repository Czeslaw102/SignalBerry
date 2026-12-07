#!/bin/sh
# Combine an ARMv7 Rust FFI archive with the BB10 shims and any separate BoringSSL archives.
set -eu
[ "$#" -ge 2 ] || { echo "Użycie: CC=kompilator $0 katalog-wyniku Rust.a [ssl.a crypto.a]" >&2; exit 2; }
: "${CC:?Ustaw CC na kompilator C dla BB10 ARMv7}"
here=$(CDPATH='' cd "$(dirname "$0")" && pwd)
mkdir -p "$1"
out=$(CDPATH='' cd "$1" && pwd)
shift
stage=$(mktemp -d "$out/.ffi.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
count=0
{
    echo 'CREATE combined.a'
    for archive do
        src="$(CDPATH='' cd "$(dirname "$archive")" && pwd)/$(basename "$archive")"
        member=$("${AR:-ar}" t "$src" | sed -n '1p')
        "${AR:-ar}" p "$src" "$member" > "$stage/member.o"
        readelf -h "$stage/member.o" | grep -Eq 'Machine:[[:space:]]*ARM$' ||
            { echo "Archiwum nie zawiera obiektów ARM: $archive" >&2; exit 1; }
        count=$((count + 1))
        ln -s "$src" "$stage/input$count.a"
        echo "ADDLIB input$count.a"
    done
    echo 'ADDMOD entropy.o'
    echo 'ADDMOD unwind.o'
    echo 'SAVE'
    echo 'END'
} > "$stage/ar.mri"
"$CC" -O2 -fPIC -c "$here/bb10-entropy.c" -o "$stage/entropy.o"
"$CC" -O2 -fPIC -c "$here/bb10-unwind.c" -o "$stage/unwind.o"
(cd "$stage" && "${AR:-ar}" -M < ar.mri)
mv "$stage/combined.a" "$out/libsignal_ffi.a"
