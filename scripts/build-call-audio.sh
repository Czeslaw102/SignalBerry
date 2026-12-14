#!/bin/sh
set -eu
root=$(CDPATH='' cd "$(dirname "$0")/.." && pwd)
port="$root/build/port"
version=1.5.2
archive="$port/opus-$version.tar.gz"
source="$port/opus-$version"
work="$port/opus-bb10"
cc=${BB10_AUDIO_CC:-$port/clang-bb10}
mkdir -p "$work"
if [ ! -s "$archive" ]; then
    curl --fail --location "https://downloads.xiph.org/releases/opus/opus-$version.tar.gz" -o "$archive.tmp"
    mv "$archive.tmp" "$archive"
fi
printf '%s  %s\n' 65c1d2f78b9f2fb20082c38cbe47c951ad5839345876e46941612ee87f9a7ce1 "$archive" | sha256sum -c -
if [ ! -x "$source/configure" ]; then
    tar -xzf "$archive" -C "$port"
fi
cd "$work"
if [ ! -f Makefile ]; then
    CC="$cc" CFLAGS="-O2" "$source/configure" --host=arm-unknown-nto-qnx --disable-shared --enable-static \
        --enable-fixed-point --disable-float-api --disable-intrinsics --disable-rtcd --disable-extra-programs --disable-doc
fi
make -j "${JOBS:-6}" libopus.la
"$cc" -std=c99 -O2 -Wall -Wextra -I"$source/include" -c "$root/scripts/call-audio-bb10.c" -o "$work/call-audio.o"
"$cc" -std=c99 -O2 -fno-builtin -c "$root/scripts/bb10-video-compat.c" -o "$work/bb10-compat.o"
"$cc" -Wl,-s -o "$root/build/signalberry-audio.tmp" "$work/call-audio.o" "$work/bb10-compat.o" \
    "$work/.libs/libopus.a" -lasound -laudio_manager -lmmrndclient -lstrm -lm
readelf -l "$root/build/signalberry-audio.tmp" | grep ldqnx
mv "$root/build/signalberry-audio.tmp" "$root/build/signalberry-audio"
