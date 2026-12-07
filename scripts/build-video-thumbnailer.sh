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
"$cc" -O2 -fno-builtin -c "$root/scripts/bb10-video-compat.c" -o bb10-video-compat.o
"$source/configure" --arch=arm --cpu=cortex-a9 --target-os=qnx --enable-cross-compile \
    --cc="$cc" --disable-asm --disable-autodetect --disable-network --disable-pthreads --disable-fast-unaligned \
    --extra-cflags="-mno-unaligned-access -Dstatic_assert=_Static_assert -Dalignof=_Alignof -include $root/scripts/bb10-video-compat.h" \
    --disable-doc --disable-debug --disable-everything --disable-programs --disable-avfilter \
    --disable-avdevice --disable-postproc --disable-swresample --disable-shared --enable-static \
    --enable-avformat --enable-swscale --enable-protocol=file \
    --enable-muxer=mp4 --enable-demuxer=mov,matroska,avi,mpegts --enable-decoder=h264,hevc,mpeg4,vp8,vp9,mjpeg
make -j "${JOBS:-6}" libavformat/libavformat.a libavcodec/libavcodec.a libswscale/libswscale.a libavutil/libavutil.a
"$cc" -O2 -mno-unaligned-access -c -I"$output" -I"$source" "$root/scripts/video-thumbnailer.c" -o video-thumbnailer.o
"$cc" video-thumbnailer.o bb10-video-compat.o libavformat/libavformat.a libavcodec/libavcodec.a \
    libswscale/libswscale.a libavutil/libavutil.a -lm -o "$root/build/video-thumbnailer.tmp"
mv "$root/build/video-thumbnailer.tmp" "$root/build/video-thumbnailer"
