#!/bin/sh
set -eu
root=$(CDPATH='' cd "$(dirname "$0")/.." && pwd)
"$root/scripts/fetch-qrcodegen.sh"
"$root/scripts/fetch-emoji.sh"
mkdir -p "$root/build/ui"
docker run --rm --network none \
  -v "$root/app:/src/app:ro" -v "$root/lib:/src/lib:ro" -v "$root/build/ui:/src/build/ui" \
  -v "$root/build/emoji:/src/build/emoji:ro" \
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
'
