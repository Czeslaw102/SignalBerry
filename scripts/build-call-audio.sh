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
speex_version=1.2.1
speex_archive="$port/speexdsp-$speex_version.tar.gz"
speex_source="$port/speexdsp-$speex_version"
speex_work="$port/speexdsp-bb10"
if [ ! -s "$speex_archive" ]; then
    curl --fail --location "https://downloads.xiph.org/releases/speex/speexdsp-$speex_version.tar.gz" -o "$speex_archive.tmp"
    mv "$speex_archive.tmp" "$speex_archive"
fi
printf '%s  %s\n' 8c777343e4a6399569c72abc38a95b24db56882c83dbdb6c6424a5f4aeb54d3d "$speex_archive" | sha256sum -c -
if [ ! -x "$speex_source/configure" ]; then
    tar -xzf "$speex_archive" -C "$port"
fi
mkdir -p "$speex_work"
cd "$speex_work"
if [ ! -f Makefile ]; then
    CC="$cc" CFLAGS="-O2" "$speex_source/configure" --host=arm-unknown-nto-qnx --disable-shared --enable-static \
        --enable-fixed-point --disable-float-api --disable-sse --disable-neon --disable-examples
fi
make -C libspeexdsp -j "${JOBS:-6}" libspeexdsp.la
for file in call-audio-bb10 call-microphone; do
    "$cc" -std=c99 -O2 -Wall -Wextra -I"$source/include" -I"$speex_source/include" -I"$speex_work/include/speex" \
        -c "$root/scripts/$file.c" -o "$work/$file.o"
done
"$cc" -std=c99 -O2 -fno-builtin -c "$root/scripts/bb10-video-compat.c" -o "$work/bb10-compat.o"
"$cc" -Wl,-s -o "$root/build/signalberry-audio.tmp" "$work/call-audio-bb10.o" "$work/call-microphone.o" "$work/bb10-compat.o" \
    "$work/.libs/libopus.a" "$speex_work/libspeexdsp/.libs/libspeexdsp.a" -lasound -laudio_manager -lmmrndclient -lstrm -lm
readelf -l "$root/build/signalberry-audio.tmp" | grep ldqnx
mv "$root/build/signalberry-audio.tmp" "$root/build/signalberry-audio"
