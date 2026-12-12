#!/bin/sh
# Build the small PIC libraries used by the official NDK OpenMAX executable.
set -eu
root=$(CDPATH='' cd "$(dirname "$0")/.." && pwd)
port="$root/build/port"
source="$port/ffmpeg-7.1.3"
output="$port/ffmpeg-openmax-bb10"
cc=${BB10_VIDEO_CC:-$port/clang-bb10}
headers="$root/scripts/ports/bb10-video"
if [ ! -x "$source/configure" ]; then
    echo 'Run build-video-thumbnailer.sh to unpack the verified FFmpeg sources.' >&2
    exit 1
fi
mkdir -p "$output"
cd "$output"
"$cc" -O2 -fPIC -fno-builtin -c "$root/scripts/bb10-video-compat.c" -o bb10-video-compat.o
"$source/configure" --arch=arm --cpu=cortex-a9 --target-os=qnx --enable-cross-compile \
    --cc="$cc" --enable-pic --disable-asm --disable-autodetect --disable-network \
    --disable-pthreads --disable-fast-unaligned --disable-doc --disable-debug \
    --disable-everything --disable-programs --disable-avfilter --disable-avdevice \
    --disable-postproc --disable-swresample --disable-swscale --disable-shared --enable-static \
    --enable-avformat --enable-protocol=file --enable-demuxer=mov --enable-muxer=mp4 \
    --enable-bsf=h264_mp4toannexb \
    --extra-cflags="-I$headers -mno-unaligned-access -Dstatic_assert=_Static_assert -Dalignof=_Alignof -include $root/scripts/bb10-video-compat.h" \
    --extra-libs="$output/bb10-video-compat.o"
make -j "${JOBS:-6}" libavformat/libavformat.a libavcodec/libavcodec.a libavutil/libavutil.a
