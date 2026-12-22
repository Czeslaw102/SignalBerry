#!/bin/sh
# Prepare a private copy so patches never modify Go's module cache.
set -eu
compiler=$1
checkout=$2
ports=$(CDPATH='' cd "$(dirname "$0")" && pwd)
module=$(GOWORK=off "$compiler" mod download -json go.mau.fi/mautrix-signal |
    python3 -c 'import json, sys; print(json.load(sys.stdin)["Dir"])')
mkdir -p "$checkout"
cp -R "$module/." "$checkout/"
chmod -R u+w "$checkout"
patch -d "$checkout" -p1 --batch --forward < "$ports/mautrix-signal-sync.patch"
patch -d "$checkout" -p1 --batch --forward < "$ports/mautrix-signal-groups.patch"
patch -d "$checkout" -p1 --batch --forward < "$ports/mautrix-signal-reconnect.patch"
patch -d "$checkout" -p1 --batch --forward < "$ports/mautrix-signal-transfer.patch"
patch -d "$checkout" -p1 --batch --forward < "$ports/mautrix-signal-sent-queue.patch"
cp "$ports/sent-transcript.go.in" "$checkout/pkg/signalmeow/sent_transcript.go"
