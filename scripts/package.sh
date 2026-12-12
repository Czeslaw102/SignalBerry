#!/bin/sh
set -eu
root=$(CDPATH='' cd "$(dirname "$0")/.." && pwd)
backend="$root/build/signalberryd"
require_arm() {
    readelf -h "$1" | grep -Eq 'Machine:[[:space:]]*ARM$' || { echo "Brak pliku ELF ARM: $1" >&2; exit 1; }
}
require_arm "$backend"
require_arm "$root/build/ui/libsignalberry.so"
require_arm "$root/build/video-thumbnailer"
require_arm "$root/build/ui/signalberry-hub"
require_arm "$root/build/ui/video-openmax"
readelf -l "$backend" | grep -q 'ldqnx' || { echo 'Backend wymaga programu ładującego QNX.' >&2; exit 1; }
catalog="$root/build/ui/signalberry_en.qm"
if [ ! -s "$catalog" ] || [ "$root/app/translations/signalberry_en.ts" -nt "$catalog" ]; then
    echo 'Brakuje aktualnego tłumaczenia. Uruchom ./scripts/build-ui.sh.' >&2
    exit 1
fi
python3 - "$catalog" "$root/build/ui/libsignalberry.so" <<'PY'
from pathlib import Path
import sys

catalog, library = (Path(path).read_bytes() for path in sys.argv[1:])
if catalog not in library:
    sys.exit('Biblioteka interfejsu nie zawiera aktualnego tłumaczenia. Uruchom ./scripts/build-ui.sh.')
PY
"$root/scripts/fetch-emoji.sh"
emoji="$root/build/ui/emoji.rcc"
if [ ! -s "$emoji" ] || [ "$root/build/emoji/generated" -nt "$emoji" ]; then
    echo 'Brakuje aktualnego zbioru emoji. Uruchom ./scripts/build-ui.sh.' >&2
    exit 1
fi
# Serialize packaging so that the packager never assigns one build ID twice.
exec 9>"$root/build/package.lock"
flock 9
manifest_field() {
    unzip -p "$1" META-INF/MANIFEST.MF | sed -n "s/^$2: //p" | tr -d '\r'
}
previous=""
if [ -f "$root/build/signalberry.bar" ]; then
    previous=$(manifest_field "$root/build/signalberry.bar" Package-Version)
fi
previous_build=${previous##*.}
counter="$root/build/buildid.txt"
next=$(cat "$counter" 2>/dev/null || printf '0')
if [ "$next" -le "${previous_build:-0}" ]; then
    printf '%s\n' "$((${previous_build:-0} + 1))" > "$counter"
fi
stage=$(mktemp -d "$root/build/.package.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
stage_bar="$stage/signalberry.bar"

bundle_gnu=0
if readelf -d "$backend" "$root/build/video-thumbnailer" | grep -Fq '[libstdc++.so.6]'; then
    bundle_gnu=1
    require_arm "$root/build/runtime/libstdc++.so.6"
    require_arm "$root/build/runtime/libgcc_s.so.1"
fi
docker run --rm --network none -v "$root/app:/ui:ro" -v "$root/build:/src/build" \
  -e "OUTPUT_OWNER=$(id -u):$(id -g)" -e "BUNDLE_GNU_RUNTIME=$bundle_gnu" \
  -e "STAGED_BAR=../build/$(basename "$stage")/signalberry.bar" \
  "${BB10_NDK_IMAGE:-yamsergey/bb10-ndk:0.6}" bash -ec '
    source /root/bbndk/bbndk-env_10_3_1_995.sh >/dev/null
    cp -R /ui /src/app
    cd /src/app
    if [ "$BUNDLE_GNU_RUNTIME" = 1 ]; then
        sed -i "/<\/configuration>/i \\
        <asset path=\"../build/runtime/libstdc++.so.6\" type=\"Qnx/Elf\">lib/libstdc++.so.6</asset>\n        <asset path=\"../build/runtime/libgcc_s.so.1\" type=\"Qnx/Elf\">lib/libgcc_s.so.1</asset>" bar-descriptor.xml
    fi
    blackberry-nativepackager -package "$STAGED_BAR" -buildIdFile ../build/buildid.txt \
        bar-descriptor.xml -configuration Device-Release
    chown "$OUTPUT_OWNER" "$STAGED_BAR" ../build/buildid.txt
'
unzip -tq "$stage_bar"
if unzip -Z1 "$stage_bar" | grep -q '^native/assets/emoji/'; then
    echo 'BAR zawiera osobne pliki emoji. Oczekiwano wyłącznie assets/emoji.rcc.' >&2
    exit 1
fi
unzip -p "$stage_bar" native/assets/emoji.rcc | cmp -s "$emoji" -
for size in 90 144; do
    unzip -p "$stage_bar" "native/icon-$size.png" | cmp -s "$root/app/assets/images/icon-$size.png" -
done
version=$(manifest_field "$stage_bar" Package-Version)
if [ -n "$previous" ]; then
    largest=$(printf '%s\n%s\n' "$previous" "$version" | sort -V | tail -n 1)
    [ "$version" != "$previous" ] && [ "$version" = "$largest" ] ||
        { echo "Numer pakietu $version musi być wyższy od $previous." >&2; exit 1; }
fi
mv "$stage_bar" "$root/build/signalberry.bar"
printf 'SignalBerry %s — %s\n' "$version" "$root/build/signalberry.bar"
