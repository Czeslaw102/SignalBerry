#!/bin/sh
# The same bitmap font and Unicode release as the referenced HyperBerry port.
set -eu
root=$(CDPATH='' cd "$(dirname "$0")/.." && pwd)
cache="$root/build/emoji"
assets="$root/app/assets"
tool="$root/scripts/build-emoji-font.py"
font="$cache/NotoColorEmoji.ttf"
out="$assets/fonts/SignalBerryEmoji.ttf"
icons="$cache/icons"
manifest="$cache/emoji.qrc"
stamp="$cache/generated"
hash=15671215ab769fdc7162a045d56fd7d7e477c51b04e6b3c761d914d8fdd6cc44
url=https://raw.githubusercontent.com/googlefonts/noto-emoji/e20cbc2bbec1926686be9f9bee7d1d2cfa1fea0e/2D/fonts/NotoColorEmoji.ttf

mkdir -p "$cache" "$assets/fonts"
exec 9>"$cache/generate.lock"
flock 9
matches() {
    [ -f "$1" ] && [ "$(sha256sum "$1" | cut -d ' ' -f 1)" = "$hash" ]
}

if ! matches "$font"; then
    tmp=$(mktemp "$cache/font.XXXXXXXX")
    trap 'rm -f "$tmp"' EXIT
    local_font=${SIGNALBERRY_EMOJI_FONT:-/usr/share/fonts/noto/NotoColorEmoji.ttf}
    if matches "$local_font"; then
        cp "$local_font" "$tmp"
    else
        curl -fsSL --retry 2 "$url" -o "$tmp"
    fi
    matches "$tmp" || { echo 'Błędna suma kontrolna Noto Color Emoji.' >&2; exit 1; }
    mv "$tmp" "$font"
    trap - EXIT
fi

license="$root/licenses/NotoColorEmoji-OFL.txt"
cp "$license" "$assets/fonts/NotoColorEmoji-OFL.txt"
if [ -d "$assets/emoji" ]; then
    legacy=$(mktemp -d "$cache/legacy.XXXXXXXX")
    mv "$assets/emoji" "$legacy/"
fi
if [ -s "$out" ] && [ -s "$manifest" ] && [ -d "$icons" ] && [ -f "$stamp" ] &&
        [ "$stamp" -nt "$font" ] && [ "$stamp" -nt "$tool" ] && [ "$stamp" -nt "$0" ] &&
        [ "$(find "$icons" -type f -name '*.png' | wc -l)" -eq "$(cat "$stamp")" ]; then
    exit 0
fi
stage=$(mktemp -d "$cache/render.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
python3 "$tool" "$font" "$stage/SignalBerryEmoji.ttf" "$stage/icons"
count=$(find "$stage/icons" -type f -name '*.png' | wc -l)
test "$count" -gt 0
{
    printf '<RCC><qresource prefix="/signalberry/emoji">\n'
    for icon in "$stage"/icons/*.png; do
        name=${icon##*/}
        printf '<file alias="%s">icons/%s</file>\n' "$name" "$name"
    done
    printf '</qresource></RCC>\n'
} > "$stage/emoji.qrc"
rm -rf "$icons"
mv "$stage/icons" "$icons"
mv "$stage/emoji.qrc" "$manifest"
mv "$stage/SignalBerryEmoji.ttf" "$out"
printf '%s\n' "$count" > "$stamp"
