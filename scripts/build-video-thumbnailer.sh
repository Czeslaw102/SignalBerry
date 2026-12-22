#!/bin/sh
set -eu
root=$(CDPATH='' cd "$(dirname "$0")/.." && pwd)
port="$root/build/port"
version=7.1.3
archive="$port/ffmpeg-$version.tar.xz"
source="$port/ffmpeg-$version"
mkdir -p "$port"
if [ ! -f "$archive" ]; then
    curl --fail --location "https://ffmpeg.org/releases/ffmpeg-$version.tar.xz" -o "$archive.tmp"
    mv "$archive.tmp" "$archive"
fi
printf '%s  %s\n' f0bf043299db9e3caacb435a712fc541fbb07df613c4b893e8b77e67baf3adbe "$archive" |
    sha256sum -c -
if [ ! -x "$source/configure" ]; then
    tar -xJf "$archive" -C "$port"
fi
output="$port/ffmpeg-frame-bb10"
mkdir -p "$output"
cd "$output"
cc=${BB10_VIDEO_CC:-$port/clang-bb10}
cxx=${BB10_VIDEO_CXX:-${CXX:-$port/target-cxx}}
video_headers="$root/scripts/ports/bb10-video"
encoder_version=2.6.0
encoder_archive="$port/openh264-$encoder_version.tar.gz"
encoder_source="$port/openh264-$encoder_version-bb10-aligned"
encoder_prefix="$port/openh264-bb10"
if [ ! -f "$encoder_archive" ]; then
    curl --fail --location "https://codeload.github.com/cisco/openh264/tar.gz/refs/tags/v$encoder_version" -o "$encoder_archive.tmp"
    mv "$encoder_archive.tmp" "$encoder_archive"
fi
printf '%s  %s\n' 558544ad358283a7ab2930d69a9ceddf913f4a51ee9bf1bfb9e377322af81a69 "$encoder_archive" |
    sha256sum -c -
if [ ! -f "$encoder_source/Makefile" ]; then
    mkdir -p "$encoder_source"
    tar -xzf "$encoder_archive" --strip-components=1 -C "$encoder_source"
fi
encoder_patch="$root/scripts/ports/openh264-bb10.patch"
if ! patch -d "$encoder_source" -p1 -R --dry-run --batch --force < "$encoder_patch" >/dev/null 2>&1; then
    patch -d "$encoder_source" -p1 --batch --forward < "$encoder_patch"
fi
# OpenH264 shares the SDK's math.h workaround with FFmpeg so that every
# translation unit agrees on the alignment of the encoder's SIMD buffers.
CXXFLAGS="-I$video_headers -Werror=pragma-pack ${CXXFLAGS:-}" \
make -C "$encoder_source" -j "${JOBS:-6}" OS=linux ARCH=arm USE_ASM=Yes USE_STACK_PROTECTOR=No \
    CC="$cc" CXX="$cxx" PREFIX="$encoder_prefix" install-static
# QNX supplies the POSIX thread symbols in libc.
sed -i 's/ -lpthread//g' "$encoder_prefix/lib/pkgconfig/openh264.pc"
"$cc" -O2 -fno-builtin -c "$root/scripts/bb10-video-compat.c" -o bb10-video-compat.o
PKG_CONFIG_LIBDIR="$encoder_prefix/lib/pkgconfig" PKG_CONFIG_PATH= \
"$source/configure" --arch=arm --cpu=cortex-a9 --target-os=qnx --enable-cross-compile \
    --cc="$cc" --as="$cc -Wa,-mfpu=neon" --enable-neon --disable-autodetect --disable-network --disable-pthreads --disable-fast-unaligned \
    --extra-libs="$output/bb10-video-compat.o" \
    --extra-cflags="-I$video_headers -mno-unaligned-access -Dstatic_assert=_Static_assert -Dalignof=_Alignof -include $root/scripts/bb10-video-compat.h" \
    --disable-doc --disable-debug --disable-everything --disable-programs --disable-avfilter \
    --disable-avdevice --disable-postproc --disable-shared --enable-static \
    --enable-avformat --enable-swscale --enable-swresample --enable-protocol=file --enable-libopenh264 \
    --enable-encoder=libopenh264,mpeg4,aac,pcm_s16le --enable-muxer=mp4,adts,wav \
    --enable-demuxer=mov,matroska,avi,mpegts,wav,aac,mp3,ogg,amr --enable-parser=aac,mpegaudio,opus \
    --enable-decoder=h264,hevc,mpeg4,vp8,vp9,mjpeg,mpeg2video,aac,mp3,opus,vorbis,amrnb,amrwb,ac3,pcm_s16le,pcm_s16be,pcm_s24le,pcm_s24be,pcm_s32le,pcm_f32le,pcm_f32be

# Match swscale.c's include order, which exposed the SDK's leaked pack(8).
"$cc" -std=c17 -c -fsyntax-only -I"$video_headers" -I"$output" -I"$source" \
    -include "$root/scripts/bb10-video-compat.h" -Dstatic_assert=_Static_assert -Dalignof=_Alignof -x c - <<'EOF'
#include <stdio.h>
#include "libswscale/swscale_internal.h"
_Static_assert(_Alignof(SwsContext) >= 16, "BB10 SDK packing breaks the FFmpeg scaler layout");
EOF

make -j "${JOBS:-6}" libavformat/libavformat.a libavcodec/libavcodec.a libswscale/libswscale.a \
    libswresample/libswresample.a libavutil/libavutil.a
"$cc" -O2 -fPIC -mno-unaligned-access -c -I"$video_headers" -I"$output" -I"$source" -I"$root/app/src" "$root/scripts/video-thumbnailer.c" -o video-thumbnailer.o
"$cc" -O2 -mno-unaligned-access -c -I"$video_headers" -I"$output" -I"$source" "$root/scripts/video-compression.c" -o video-compression.o
"$cc" -O2 -mno-unaligned-access -c "$root/app/src/CrashLog.c" -o bb10-video-crash.o
"$cc" video-thumbnailer.o video-compression.o bb10-video-compat.o bb10-video-crash.o libavformat/libavformat.a libavcodec/libavcodec.a \
    libswscale/libswscale.a libswresample/libswresample.a libavutil/libavutil.a \
    "$encoder_prefix/lib/libopenh264.a" -lstdc++ -lm -o "$root/build/video-thumbnailer.tmp"
mv "$root/build/video-thumbnailer.tmp" "$root/build/video-thumbnailer"
sh "$root/scripts/build-openmax-ffmpeg.sh"
