#!/bin/sh
set -eu
root=$(CDPATH='' cd "$(dirname "$0")/.." && pwd)
"$root/scripts/fetch-qrcodegen.sh"
"$root/scripts/fetch-emoji.sh"
sh "$root/scripts/fetch-omxil.sh"
ffmpeg="$root/build/port/ffmpeg-openmax-bb10"
if [ ! -s "$ffmpeg/libavformat/libavformat.a" ] || [ ! -s "$ffmpeg/libavcodec/libavcodec.a" ] ||
   [ ! -s "$ffmpeg/libavutil/libavutil.a" ]; then
    echo 'Build the BB10 video helpers with scripts/build-video-thumbnailer.sh first.' >&2
    exit 1
fi
mkdir -p "$root/build/ui"
docker run --rm --network none \
  -v "$root/app:/src/app:ro" -v "$root/lib:/src/lib:ro" -v "$root/build/ui:/src/build/ui" \
  -v "$root/build/emoji:/src/build/emoji:ro" \
  -v "$root/build/port/omxil:/src/omxil:ro" -v "$root/scripts:/src/scripts:ro" \
  -v "$ffmpeg:/src/ffmpeg-obj:ro" -v "$root/build/port/ffmpeg-7.1.3:/src/ffmpeg:ro" \
  -e "OUTPUT_OWNER=$(id -u):$(id -g)" \
  "${BB10_NDK_IMAGE:-yamsergey/bb10-ndk:0.6}" bash -ec '
    source /root/bbndk/bbndk-env_10_3_1_995.sh >/dev/null
    cd /src/build/ui
    trap "chown -R $OUTPUT_OWNER /src/build/ui" EXIT
    lupdate /src/app/assets/*.qml -ts /tmp/qml.ts > /tmp/qml.log 2>&1
    if grep -i "error:" /tmp/qml.log; then exit 1; fi
    lrelease -silent /src/app/translations/signalberry_en.ts -qm signalberry_en.qm
    # Qt 4 qmake does not track the files referenced by this .qrc in its Makefile.
    rcc -name ui -no-compress /src/app/resources/ui.qrc -o qrc_ui.cpp.tmp
    if cmp -s qrc_ui.cpp.tmp qrc_ui.cpp; then
        rm qrc_ui.cpp.tmp
    else
        mv qrc_ui.cpp.tmp qrc_ui.cpp
    fi
    if [ ! -s emoji.rcc ] || [ /src/build/emoji/generated -nt emoji.rcc ]; then
        rcc -binary -no-compress /src/build/emoji/emoji.qrc -o emoji.rcc.tmp
        mv emoji.rcc.tmp emoji.rcc
    fi
    qmake -spec blackberry-armv7le-qcc CONFIG+=device /src/app/signalberry.pro
    make -j4
    test -s libsignalberry.so
    qcc -Vgcc_ntoarmv7le -std=c99 -O2 -Wall -c -o obj/HubNotify.o /src/app/src/HubNotify.c
    qcc -Vgcc_ntoarmv7le -s -Wl,-rpath-link,"$QNX_TARGET/armle-v7/usr/lib/qt4/lib" \
        -o signalberry-hub.tmp obj/HubNotify.o -lunifieddatasourcec
    mv signalberry-hub.tmp signalberry-hub
    moc /src/app/src/CallPreview.cpp -o CallPreview.moc
    qcc -Vgcc_ntoarmv7le -lang-c++ -c -Wall -I. -I"$QNX_TARGET/usr/include/bb1" \
        -I"$QNX_TARGET/usr/include/qt4" -I"$QNX_TARGET/usr/include/qt4/QtCore" \
        -o obj/CallPreview.o /src/app/src/CallPreview.cpp
    qcc -Vgcc_ntoarmv7le -lang-c++ -s \
        -L"$QNX_TARGET/armle-v7/usr/lib/qt4/lib" -Wl,-rpath-link,"$QNX_TARGET/armle-v7/usr/lib/qt4/lib" \
        -o signalberry-call-preview.tmp obj/CallPreview.o -lbbplatform -lbbdevice -lbbsystem -lbb -lQtCore
    mv signalberry-call-preview.tmp signalberry-call-preview
    for source in video-openmax-main video-openmax-probe video-openmax-codec video-openmax-transcode; do
        qcc -Vgcc_ntoarmv7le -std=c99 -O2 -Wall -I/src/omxil -I/src/app/src -I/src/ffmpeg-obj -I/src/ffmpeg \
            -c -o "obj/$source.o" "/src/scripts/$source.c"
    done
    qcc -Vgcc_ntoarmv7le -std=c99 -O2 -Wall -c -o obj/video-openmax-crash.o /src/app/src/CrashLog.c
    qcc -Vgcc_ntoarmv7le -o video-openmax.tmp obj/video-openmax-main.o obj/video-openmax-probe.o \
        obj/video-openmax-codec.o obj/video-openmax-transcode.o obj/video-openmax-crash.o \
        /src/ffmpeg-obj/libavformat/libavformat.a /src/ffmpeg-obj/libavcodec/libavcodec.a \
        /src/ffmpeg-obj/libavutil/libavutil.a /src/ffmpeg-obj/bb10-video-compat.o -lm
    mv video-openmax.tmp video-openmax
'
