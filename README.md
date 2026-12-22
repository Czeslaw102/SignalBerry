# SignalBerry

SignalBerry is an independent, native Signal linked-device client for BlackBerry 10.3. It targets ARMv7 BlackBerry 10 phones such as the Q5, Classic, and Passport. The interface uses BlackBerry Cascades, and a separate Go service connects directly to Signal. You keep your existing Signal account on your Android or iOS phone.

Installation, QR linking, contact sync, text messages, attachments, and Hub integration have been exercised on physical BlackBerry hardware.

Release **0.4.96.135** improves live updates in open chats and Hub cards, especially for accounts with long message histories. [Release notes](RELEASE_NOTES_0.4.96.135.md)

## Features

- **Link by QR code.** Add the BlackBerry under **Linked Devices** in the official Signal app on your primary phone. SignalBerry saves the linked session locally and reuses it when reopened.
- **Individual chats.** Sync contacts from your Signal account and start searching as soon as you open the contact picker. The chat menu searches local history and lists active pins. The chat loads older messages as you scroll. Open a contact’s profile to see the groups you both belong to. Select a group to open its profile.
- **Group chats.** Create a group, review or accept invitations, join via a Signal link, and send text, photos, and other attachments. The group profile supports editing the name, description, and photo, member invitations and approvals, admin roles, removal and blocking, group permissions, and a shareable link or QR code. Group conversations support mentions, polls, and admin message deletion. The timeline shows membership and settings changes received by the client. In group chats and on the conversation list, the delivery and read indicators advance when the first recipient confirms that stage. Open **Message info** on a message you sent to see the available confirmations and times for each recipient. [Signal group chat features](https://support.signal.org/hc/en-us/articles/360007319331-Group-chats) · [Signal read receipts](https://support.signal.org/hc/en-us/articles/360007059812-Read-Receipts)
- **Links.** Tap a web link in a chat to open it. Under **Settings → Chats**, choose separate apps for regular links and YouTube video links. YouTube videos use Tube by default when available. The BlackBerry Browser handles links when the chosen app is unavailable.
- **Message status and actions.** Outgoing text appears immediately with a pending indicator. The chat and conversation list show sent, delivered, and read indicators as confirmations arrive. Press **I** in the selected message’s action menu to open **Message info**. It shows the send time, the incoming receive time and the times this client recorded outgoing confirmations, where available. Read receipts follow the account's privacy setting. Message actions also include quoting, forwarding, reacting, pinning, editing, and deleting where applicable.
- **Attachments.** Send photos, videos, audio files, and documents up to Signal's current upload limit. SignalBerry calculates the largest original file that fits after padding and encryption. It uses a 200 MiB encrypted limit until it receives Signal's configuration. Open photo thumbnails in a zoomable viewer and play supported videos from the chat. Videos show compression progress and uploaded MB. You can cancel an active video transfer from the chat. Closing the UI cancels the transfer. Attachments can also be saved to shared storage.
- **BlackBerry Hub.** SignalBerry has its own Hub tab with contact names, optional message previews, and missed-call entries. Tap a message or missed call to open the conversation in a card inside the Hub. Use the chat menu to open it in the full app. Ringing calls open the app's answer screen. Use **Select More** to mark several entries as read or unread, or remove their notifications. **Mark Prior Read** applies to entries up to the selected date. Marking an item as unread changes its local Hub state. Deleting a Hub entry removes its notification from the Hub. The action labels follow the app language.
- **Active Frame.** The minimized app shows unread messages and missed calls. Opening the Calls tab clears the missed-call counter on the frame. The BlackBerry Passport has both full and compact covers.
- **Voice messages.** Tap the microphone in an empty composer, then send or discard the recording. Notes are sent as AAC with Signal's voice-message flag and follow the attachment size limit. Play and seek through notes in the chat using the waveform. Playback downloads the note on demand and keeps a playable copy in the private media cache. [HyperBerry recorder and player](https://github.com/zsavajji/hyperberry/tree/6925e8d96c2b4c59f4847d0ab7ade158ef577650/app/assets)
- **Voice calls.** The [experimental build](#experimental-voice-calls) supports incoming and outgoing one-to-one calls, a local call history, and a collapsible call screen. You can use other parts of the app during a call.
- **Cascades interface.** The emoji picker remembers frequently used emoji. Unsent drafts are saved per conversation, and Enter-to-send is configurable. Settings also include theme, text size, 12- or 24-hour time, and English or Polish.

Before sending a video, choose compression or the original video. For compression, pick **Standard** or **High**. **Ask every time** applies the selection to the current video. **Remember my choice** saves the sending mode and the selected compression quality. You can change these preferences under **Settings → Data and storage**.

Compression tries the hardware codec first for compatible H.264 MP4 and MOV files with AAC audio or no audio. It keeps the original picture dimensions for compatible files up to 720p in **Standard** and up to 1080p in **High**, subject to the device codec. Both presets keep the original timing up to 30 fps. The bitrate depends on the preset, resolution and size available for the clip. The software encoder handles other formats or hardware failures when time remains. Compression allows up to 110 seconds for videos that fit the upload limit and up to six minutes above that limit. If a smaller video cannot be prepared, the chat retains the attachment for another attempt.

The software encoder uses ARM NEON acceleration on supported devices and scales to fit within 640 × 360 in Standard or 854 × 480 in High. SignalBerry preserves orientation and copies AAC audio or converts supported audio formats to AAC. If the software H.264 process crashes, SignalBerry retries with MPEG-4 Simple Profile within the same time limit. The app uses the compressed MP4 when it is at least 10% smaller and fits the upload limit. The chat shows how many MB have been transferred and the total file size.

When linking by QR, you can request chat history from the primary phone. SignalBerry shows download, verification, import and save progress before opening the chat list. Current limitations include group calls, video calls, primary account registration, view-once media, and disappearing messages. Sending is disabled in a conversation when SignalBerry detects an active disappearing-message timer.

## Install and link

1. Install the ARMv7 BAR with a BlackBerry 10 deployment workflow that supports your device and package. For an upgrade, keep the same package identity and use a higher package version to retain the existing session and history.
2. Open SignalBerry. To import earlier chats, select **Transfer message history** before choosing **Show QR code**.
3. On your primary phone, open **Signal → Settings → Linked Devices**. Add a device, scan the code shown on the BlackBerry, and confirm. If you requested history, choose the transfer option on the primary phone too.
4. Wait for contact sync, then choose **New chat** or open an existing conversation. You can request a fresh contact sync under **Settings → Account**.

English is the default language. Swipe down from the top edge to open the app menu, then choose **Settings → Appearance → App language** to switch to Polish. Close and reopen SignalBerry to apply the language change.

To verify a contact's identity, tap the chat header and open **Safety number**. Compare the 60-digit number with the contact over a trusted channel or show them the verification QR code. Once you mark the key as verified, SignalBerry saves that decision locally and blocks sending if it detects a change to the verified key.

## How it works

| Component | Responsibility |
| --- | --- |
| Cascades UI | The [C++ and Qt bridge](app/src/Bridge.cpp) connects the [QML screens](app/assets) to the local service. It handles chats, settings, pairing, and media viewers. |
| Go service | [The engine](engine) handles Signal provisioning and messaging through `signalmeow` and `libsignalgo`. It also manages contact sync, message history, media, and reconnects. No Matrix server or SignalBerry relay is required. |
| Native helpers | [The Hub helper](app/src/HubNotify.c) talks to the BlackBerry Unified Data Source. [The notification helper](app/src/CallPreview.cpp) posts the incoming-call banner, checks the display state, and handles call vibration. [`video-openmax`](scripts/video-openmax-main.c) uses the device's OpenMAX IL codecs for hardware compression. [`video-thumbnailer`](scripts/video-thumbnailer.c) handles software compression with FFmpeg and OpenH264, thumbnail generation, media probing, and MP4 remuxing. |
| BAR manifest | [The application descriptor](app/bar-descriptor.xml) declares separate UI and headless service entry points, invocation targets for chat and service actions, and the native assets included in the BAR. |

The UI and service exchange newline-delimited JSON over a Unix domain socket in the private app sandbox. The Go process is the only process that opens the SQLite store. Signal traffic is end-to-end encrypted, while local message history is stored in readable form inside the app sandbox. Cached media and drafts also stay in app storage. Saving a photo puts it in **Photos → SignalBerry** (`shared/photos/SignalBerry`). BlackBerry 10 shows this folder as an album in Pictures after the first photo is saved. Other attachments and exported logs go to **Downloads**. Saving the same attachment again adds a number to the new filename.

### Startup and background reception

On the first launch after upgrading from 0.4.96.133 or earlier, the service builds conversation previews and unread counts from the existing local history. Subsequent message changes update these summaries in the same database transaction. The linked session and chat history carry over with an in-place upgrade.

The main window and the Hub card each subscribe to local change notifications. An open chat requests the messages affected by a change. After a service restart or a gap in notifications, the UI can reload a recent page and fetch older entries as you scroll.

When SignalBerry opens, the UI first connects to the local service. If the service is absent, the UI asks BlackBerry's Invocation Framework to start `org.signalberry.client.service`. If that fails, the UI can launch the bundled `signalberryd` as a child process. The fallback process exits when the UI closes. A single-instance lock keeps the two launch paths from running competing services.

To request startup after a reboot, enable **Settings → Notifications → Start on boot**. BlackBerry 10 then uses a repeating timer to try the service target every six minutes. The setting is off by default. Background delivery depends on the system allowing the headless process to run and on its network connection. On reconnect, the service adds the messages and sent attachments still queued for this device to the local history. Received messages use their Signal server time for the timeline. Messages sent from another linked device use the original send time when available. Message details retain the wire timestamp.

The service allows up to 15 seconds for each Signal WebSocket handshake and waits at most 25 seconds between attempts after a network error. Bringing SignalBerry back to the foreground can advance a pending network retry. Server-imposed backoff is respected. [Reconnect patch](scripts/ports/mautrix-signal-reconnect.patch)

In **Settings → Notifications**, you can control message previews and alerts. The active BB10 notification profile and lock-screen settings control how the phone presents them. If the display remains off after a Hub alert, the service can request one additional silent system notification for an incoming message or call. The original entry stays in the SignalBerry Hub tab.

### Diagnostics

Log collection is off by default. Turn on **Settings → Data and storage → Collect diagnostic logs** before reproducing an issue.

- `Downloads/SignalBerry/ui.log` records interface events, local request timings, memory measurements, and available crash details.
- `Downloads/SignalBerry/service.log` records startup, Signal connection events, Hub alert requests, and display-state and notification results. Call diagnostics include relay setup, packet arrival gaps, jitter, round-trip delay, audio buffer drops, and microphone and playback shutdown results. Each process keeps one rotated copy with the suffix `.previous.log`.
- In the conversation list, choose **Export logs** from the overflow menu to create `Downloads/signalberry-diagnostyka-*.txt`. This combines available logs, including UI and service logs saved to the app's private fallback directories. Records omit message bodies, contact details, and pairing codes.
- On the device, `slog2info -b signalberry` can show the UI's system log buffer. A line containing `ui previous outcome=interrupted` means that the previous UI process left no recorded shutdown or captured crash signal.

## Build for BlackBerry 10

Run the commands from the repository root on a Linux build host. The resulting BAR targets BlackBerry 10.3 on ARMv7.

The repository contains the app sources, build scripts, porting patches, and licenses. The build creates the QR encoder directory and generated emoji assets from pinned upstream sources. Prepare the SDK, QNX toolchains, and target FFI archive separately.

### Prerequisites

- **Cascades SDK and packaging.** Install Docker and use the default `yamsergey/bb10-ndk:0.6` image, which provides BlackBerry Native SDK 10.3.1.995. Set `BB10_NDK_IMAGE` to select a compatible image with the same SDK layout. The host needs Python 3 with Pillow and fontTools, `curl`, GNU binutils, `make`, `patch`, `pkg-config`, `xz`, `unzip`, and `flock`. [BB10 NDK container](https://hub.docker.com/r/yamsergey/bb10-ndk)
- **Go and target C toolchain.** Use a Go compiler with QNX/ARM support and a C compiler wrapper for the BB10 ARMv7 EABI soft-float calling convention with hardware floating point (softfp). The wrapper must use a BB10-compatible sysroot. `GOQNX`, `CC`, and `CXX` select the tools, and the QNX workspace supplies the QNX version of `golang.org/x/sys`. [Go for QNX](https://github.com/XIAZY/go-qnx) · [QNX workspace](engine/qnx.work) · [HyperBerry's reference build](https://github.com/zsavajji/hyperberry/blob/7d9e069c44e9957314e9949cb6de164a6516d7d0/scripts/build-engine.sh)
- **Target libsignal archive.** Prepare `libsignal_ffi.a` from libsignal **v0.108.7** for the same BB10 ARMv7 ABI. The port uses a custom Rust target, SDK-specific patches, and a C++17 toolchain for BoringSSL. The Linux archive is only for host testing. [FFI porting notes and patches](scripts/ports/README.md)

### Prepare the target FFI archive

Cross-compile the `libsignal-ffi` Rust crate with the ARMv7 QNX port and the BB10 SDK headers. The reference setup uses `nightly-2026-07-21` with `rust-src` and the custom `armv7-unknown-nto-qnx650.json` target. The porting notes identify the changes for the older BB10 ABI, including `stat`, socket constants, entropy, unwinding, and C++ headers.

Once you have the target Rust archive, combine it with the BB10 compatibility objects. Pass the matching BoringSSL archives after the Rust archive if they were built separately.

```sh
CC=/path/to/bb10-clang ./scripts/ports/assemble-ffi.sh \
  build/ffi /path/to/libsignal_ffi.a
```

For a separate BoringSSL build on the `nto65` target, apply the [BoringSSL binding patch](scripts/ports/boring-sys-bb10.patch) at the root of the Boring checkout used by libsignal's lockfile at commit `cf8e8093c66fc8b446a2d5bd64a485dc02053473`. The patch leaves the static SSL and crypto archives for the final assembly step. Pass `/path/to/libssl.a /path/to/libcrypto.a` after the Rust archive in the command above.

### Compile and package

Set `QNX_TARGET` to the SDK's target root containing `armle-v7`. The exports below point to your prepared cross-compilers and FFI archive. The BB10 linker wrapper should omit the Linux `-ldl` flag from the Go bindings because QNX provides the loader functions in libc.

```sh
export QNX_TARGET=/path/to/bbndk/target_10_3_1_995/qnx6
export GOQNX=/path/to/go-qnx/bin/go
export CC=/path/to/bb10-clang
export CXX=/path/to/bb10-clang++
export SIGNAL_FFI_DIR="$PWD/build/ffi"

BB10_VIDEO_CC="$CC" BB10_VIDEO_CXX="$CXX" ./scripts/build-video-thumbnailer.sh
./scripts/build-ui.sh
./scripts/build-engine.sh
python3 ./scripts/check-bb10-elf.py "$QNX_TARGET"
./scripts/package.sh
```

If the backend or video helper links against a shared GCC runtime, put the matching ARMv7 `libstdc++.so.6` and `libgcc_s.so.1` in `build/runtime/` before running the ELF check and packaging. The ELF check compares dependencies and strong imports against the SDK and bundled libraries. Testing on a device is still needed to verify runtime behavior.

The package script writes `build/signalberry.bar`. The first three version components and the app identity come from [the BAR descriptor](app/bar-descriptor.xml), and `build/buildid.txt` supplies the fourth component. Keep that counter when producing successive BARs. To upgrade an installed copy with the same first three components from a fresh checkout, seed the counter with a fourth component greater than the one already installed.

### Video compression build

The build sequence above already builds and packages both compression helpers. Run the video helper step before the UI build so the NDK container can link the FFmpeg libraries for hardware compression.

1. `build-video-thumbnailer.sh` downloads and verifies **FFmpeg 7.1.3** and **OpenH264 2.6.0** and builds the software helper at `build/video-thumbnailer`. It also calls `build-openmax-ffmpeg.sh` to build the static FFmpeg libraries for the hardware helper under `build/port/ffmpeg-openmax-bb10/`.
2. `build-ui.sh` fetches and verifies the pinned OpenMAX IL headers on the host, then uses the BlackBerry NDK container to compile `build/ui/video-openmax`. On the phone, the helper loads BlackBerry 10's built-in `libOmxCore.so`.
3. `package.sh` includes both ARMv7 executables in the BAR. To refresh the video helpers in an existing build tree, rerun the video helper and UI build commands above before packaging.

The video build scripts use a [BB10 SDK header workaround](scripts/ports/bb10-video/math.h) that restores structure alignment after including the SDK's `math.h`. The software build checks FFmpeg's scaler alignment at compile time and treats OpenH264 structure packing warnings as errors.

## Build and test the backend on Linux

The host build runs without Cascades. It needs Go 1.26 or newer, cgo, a host C/C++ toolchain with zlib, and a matching Linux `libsignal_ffi.a`. Build the FFI from the pinned libsignal source with `cargo build --locked --release -p libsignal-ffi`, or supply an equivalent archive for your host architecture. [Upstream libsignal build instructions](https://github.com/signalapp/libsignal/blob/68ba4f58a6c41553ac31c955d34d961b181e062b/README.md)

```sh
SIGNAL_FFI_DIR=/path/to/linux-ffi ./scripts/build-host.sh
```

This writes `build/signalberryd-linux` and runs the engine's Go tests. To check provisioning connectivity separately, use the following command. It contacts Signal, requests a temporary QR link, verifies the URI and public key, then exits without linking an account. Add `--foreground` to test the launch mode used by the UI fallback.

```sh
python3 ./scripts/check-link.py
```

To run the host service with persistent state, pass dedicated private and shared directories.

```sh
./build/signalberryd-linux -foreground -data /path/to/private-state -shared /path/to/shared-files
```

## Experimental voice calls

The experimental BAR supports incoming and outgoing voice calls in one-to-one chats with Signal users. Use the phone button in a chat to start a call. An incoming call shows the caller's name and a slider to answer or decline. On the BlackBerry Classic call screen, the green phone key answers and the red key declines or ends the call. When the app is in the background and the display is active and unlocked, BB10 can show a tappable banner. On the lock screen, the call appears as an alert in the SignalBerry account. Tap either alert to open the call screen directly while the phone is ringing. An alert for a missed call opens the conversation, where the missed call also appears in the timeline. The BB10 phone profile controls the ringtone and vibration.

Tap the round minimize button to keep using SignalBerry during a call. A bar at the top of the app shows who is calling or the name and elapsed time of the active call. Tap the bar to return to the full call screen. The message button on the incoming-call screen opens the caller's chat while the phone continues ringing.

Outgoing microphone audio on voice calls always uses noise reduction and gain boost. Noise reduction uses fixed-point SpeexDSP at the microphone's 16 kHz sample rate. Boost adds up to 6 dB with a peak limiter. [SpeexDSP 1.2.1 release](https://lists.xiph.org/pipermail/speex-dev/2022-July/008662.html) · [SpeexDSP license](app/assets/SpeexDSP-LICENSE.txt)

Use the native side menu to switch between **Chats** and **Calls**. **Calls** lists the direction, time, outcome and duration of calls recorded by SignalBerry. Select an entry to open its conversation or use **New call** to call a contact. The same entries appear in the chat timeline. Call history is stored locally from the first call handled by this version. [HyperBerry side menu](https://github.com/zsavajji/hyperberry/blob/47635308a4b3ad58bac0766651f0e9b1e8bc2947/app/assets/main.qml)

The linked device exchanges RingRTC V4 signalling and establishes an ICE path through a Signal TURN relay. After acceptance, a BB10 helper opens the microphone and earpiece using the same PCM and audio routing interfaces as HyperBerry. The helper encodes and decodes Opus while the engine protects the packets with SRTP. [RingRTC calling protocol](https://github.com/signalapp/ringrtc/blob/v2.74.0/src/rust/src/core/connection.rs) · [Pion ICE](https://github.com/pion/ice/tree/v4.4.8) · [Pion SRTP](https://github.com/pion/srtp/tree/v3.0.5)

For troubleshooting, enable **Collect diagnostic logs** in **Settings → Data and storage** before starting a test call. After the call, use **Export logs** from the conversation list menu. The Downloads report links signalling, network, and audio events by a local call number. Microphone logs show the requested and applied effects, levels before and after each stage, peaks, clipping, limiter activity, and processing time. Call diagnostics contain measurements and timing. Audio samples, credentials, IP addresses, and contact identifiers are excluded.

For a BAR with calls, use the environment and the video helper and UI commands from [Compile and package](#compile-and-package). Then build the call engine and audio helper and package them with the commands below. The engine builds apply the messaging, group management, reconnect, history transfer and sent-message retry patches to a temporary copy of the pinned `mautrix-signal` module. The experimental script also applies the call signalling patch.

```sh
./scripts/build-call-probe.sh bb10
BB10_AUDIO_CC="$CC" ./scripts/build-call-audio.sh
./scripts/package.sh --call-test
```

This packages `build/signalberryd-call-probe` as the service and includes the Opus audio helper and microphone permission. The plain `package.sh` command uses the regular messaging engine.

For signalling tests on Linux, build and run the host probe with a private data directory linked to a test account and the ACI UUID of a separate test contact. The engine lock permits one running process per data directory.

```sh
SIGNAL_FFI_DIR=/path/to/linux-ffi ./scripts/build-call-probe.sh linux
./build/signalberryd-call-probe-linux -foreground -data /path/to/test-state \
  -shared /path/to/test-files -call-probe-peer "$TEST_PEER_ACI"
python3 ./scripts/check-calling.py /path/to/test-state
```

Place a voice call from the test contact in the official Signal app to observe the offer, ICE candidates and hangup. Add `--reply-busy "$TEST_PEER_ACI"` to test an outbound `Busy` message in response to an offer. The probe displays event metadata and keeps the signalling payloads in a short in-memory queue. The socket operations are `callSignals` with `owner` and an `after` sequence cursor, and `callSignal` with `owner`, `peer` and a base64-encoded `CallMessage` in `callSignal`.

## History transfer

During QR linking, SignalBerry can import the history offered by the primary phone. The import screen shows the current stage, bytes processed when the size is known, and the number of chats and entries processed. The chat list opens after the history has been saved. Media availability depends on the attachment information included in the transfer.

Manual file backups, restores and Android exports are hidden from Settings in this release pending further testing.

## Script reference

| Script | What it does |
| --- | --- |
| [`scripts/build-ui.sh`](scripts/build-ui.sh) | Fetches the QR and emoji assets and OpenMAX IL headers, compiles the English Qt translation, and builds the Cascades library, Hub and notification helpers, emoji resource, and OpenMAX hardware video helper under `build/ui/`. |
| [`scripts/build-engine.sh`](scripts/build-engine.sh) | Cross-compiles the Go service for QNX/ARMv7 with cgo and the target FFI archive. It checks that the resulting `build/signalberryd` uses the QNX loader. |
| [`scripts/build-video-thumbnailer.sh`](scripts/build-video-thumbnailer.sh) | Fetches and verifies FFmpeg 7.1.3 and OpenH264 2.6.0, builds `build/video-thumbnailer` for BB10 with the target C and C++ compilers, and prepares FFmpeg for the OpenMAX build. |
| [`scripts/build-openmax-ffmpeg.sh`](scripts/build-openmax-ffmpeg.sh) | Builds the position-independent FFmpeg libraries that the official NDK links into the OpenMAX helper. Called by `build-video-thumbnailer.sh`. |
| [`scripts/check-bb10-elf.py`](scripts/check-bb10-elf.py) | Checks dependencies and strong imports for the regular engine, Cascades library, Hub helper, and video helpers against the BB10 SDK and bundled runtime. Takes `QNX_TARGET` as its argument. |
| [`scripts/package.sh`](scripts/package.sh) | Packages the app, verifies the BAR contents and icons, and advances the build version. Pass `--call-test` to bundle the experimental call engine. |
| [`scripts/build-host.sh`](scripts/build-host.sh) | Builds the service for the Linux host and runs the Go tests with the host FFI archive. |
| [`scripts/check-link.py`](scripts/check-link.py) | Runs a provisioning smoke test against Signal using a temporary app-data directory. |
| [`scripts/build-call-probe.sh`](scripts/build-call-probe.sh) | Builds the experimental call signalling engine for Linux or BB10. |
| [`scripts/ports/prepare-mautrix-signal.sh`](scripts/ports/prepare-mautrix-signal.sh) | Copies the pinned Go module to a private build directory and applies the messaging, group, reconnect and history transfer patches, and installs sent-message retry support. |
| [`scripts/build-call-audio.sh`](scripts/build-call-audio.sh) | Verifies and cross-compiles libopus and SpeexDSP, then links the BB10 voice capture and playback helper. Set `BB10_AUDIO_CC` to select the BB10 C compiler wrapper. |
| [`scripts/check-calling.py`](scripts/check-calling.py) | Watches call signalling for a linked test account and can send a `Busy` response. |
| [`scripts/fetch-qrcodegen.sh`](scripts/fetch-qrcodegen.sh) | Downloads the pinned Nayuki C QR encoder and verifies its sources under `lib/qrcodegen/`. |
| [`scripts/fetch-emoji.sh`](scripts/fetch-emoji.sh) | Verifies the pinned Noto Color Emoji font, generates the font and image resources, and writes the Qt resource manifest under `build/emoji/`. |
| [`scripts/fetch-omxil.sh`](scripts/fetch-omxil.sh) | Downloads and verifies the pinned OpenMAX IL 1.1.2 headers under `build/port/omxil/`. It is called by `build-ui.sh`. |
| [`scripts/build-emoji-font.py`](scripts/build-emoji-font.py) | Converts the source font into a BB10-compatible emoji font and produces PNGs for the picker. It is called by `fetch-emoji.sh`. |
| [`scripts/ports/assemble-ffi.sh`](scripts/ports/assemble-ffi.sh) | Combines a target Rust archive, any separate BoringSSL archives, and the BB10 entropy and unwinding objects into one `libsignal_ffi.a`. |

The rest of [`scripts/ports/`](scripts/ports) contains toolchain patches, C compatibility shims, and C/Rust ABI checks. The C files under [`scripts/`](scripts) are source for the video helper.

## Sources and license

- **HyperBerry**, by Andrea Faggin, is the basis for the Cascades layout, chat and attachment UI, icon assets, emoji picker, and BB10 Go build approach. SignalBerry also adapts its QR rendering, loading indicator, resource-generation code and translation dialog layout. [HyperBerry source revision](https://github.com/zsavajji/hyperberry/tree/7d9e069c44e9957314e9949cb6de164a6516d7d0) · [Chat overflow and icon source](https://github.com/zsavajji/hyperberry/tree/34a23b1a21590a10809360740458bea3b4cd086e/app/assets) · [Translation dialog](https://github.com/zsavajji/hyperberry/blob/34a23b1a21590a10809360740458bea3b4cd086e/app/assets/TranslateDialog.qml) · [GPLv3 notice](licenses/HyperBerry-GPL-3.0.txt)
- **mautrix/signal** provides `signalmeow` for Signal client operations and `libsignalgo` for the Go bindings. The engine pins commit `b2d77b6523ecbdc75cd8735b622e841764216067`. The bindings use **libsignal v0.108.7**, commit `68ba4f58a6c41553ac31c955d34d961b181e062b`. [mautrix/signal](https://github.com/mautrix/signal) · [Pinned Go dependencies](engine/go.mod) · [libsignal v0.108.7](https://github.com/signalapp/libsignal/releases/tag/v0.108.7)
- **Nayuki QR Code generator v1.8.0** encodes the QR codes for linking and safety-number verification. [QR Code generator source](https://github.com/nayuki/QR-Code-generator/tree/v1.8.0)
- **Noto Color Emoji** supplies the font and picker imagery generated during the build. [Pinned Noto Emoji sources](https://github.com/googlefonts/noto-emoji/tree/e20cbc2bbec1926686be9f9bee7d1d2cfa1fea0e) · [SIL Open Font License](licenses/NotoColorEmoji-OFL.txt)
- **FFmpeg 7.1.3** supplies the codecs and container support for the video helper. The BAR includes the LGPL notice. [FFmpeg 7.1.3 source archive](https://ffmpeg.org/releases/ffmpeg-7.1.3.tar.xz) · [LGPL 2.1 notice](app/assets/FFmpeg-LGPL-2.1.txt)
- **OpenH264 2.6.0** encodes videos for upload. [OpenH264 source release](https://github.com/cisco/openh264/releases/tag/v2.6.0) · [License notice](app/assets/OpenH264-LICENSE.txt)
- **Pion ICE and TURN** handle connectivity checks for experimental calls. [Pion ICE source](https://github.com/pion/ice/tree/v4.4.8) · [License notices](app/assets/Call-Networking-LICENSES.txt)
- **Opus 1.5.2** encodes and decodes voice audio. [Opus source release](https://opus-codec.org/release/stable/2024/04/12/libopus-1_5_2.html) · [License notice](app/assets/Opus-LICENSE.txt)
- **QNX and BB10 toolchain ports** make the Go service and its Rust dependency buildable for the target. [Go for QNX](https://github.com/XIAZY/go-qnx) · [Go system packages for QNX](https://github.com/XIAZY/go-sys-qnx) · [Rust QNX ARMv7 port](https://github.com/luka-dev/qnx65-armv7-toolchain/tree/baa45224f18ae6b13c2e9c77c6663bb8181eb6a1/rust) · [GCC 9 for BB10](https://github.com/extrowerk/bb10-gcc9)

SignalBerry's source is released under the [GNU Affero General Public License v3.0](LICENSE). Upstream components retain their respective licenses.
