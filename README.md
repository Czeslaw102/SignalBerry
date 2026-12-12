# SignalBerry

SignalBerry is an independent, native Signal linked-device client for BlackBerry 10.3. It targets ARMv7 BlackBerry 10 phones such as the Q5, Classic, and Passport. The interface uses BlackBerry Cascades, and a separate Go service connects directly to Signal. You keep your existing Signal account on your Android or iOS phone.

Installation, QR linking, contact sync, text messages, attachments, and Hub integration have been exercised on physical BlackBerry hardware.

## Features

- **Link by QR code.** Add the BlackBerry under **Linked Devices** in the official Signal app on your primary phone. SignalBerry saves the linked session locally and reuses it when reopened.
- **Individual chats.** Sync contacts from your Signal account and start searching as soon as you open the contact picker. The chat menu searches local history and lists active pins. The chat loads older messages as you scroll.
- **Message status and actions.** Outgoing text appears immediately with a pending indicator. The chat and conversation list show sent, delivered, and read indicators as confirmations arrive. Message info shows the send time, the incoming receive time and the times this client recorded outgoing confirmations, where available. Read receipts follow the account's privacy setting. Message actions also include quoting, forwarding, reacting, pinning, editing, and deleting where applicable.
- **Attachments.** Send photos, videos, audio files, and documents up to 90 MiB per file. Open photo thumbnails in a zoomable viewer and play supported videos from the chat. Videos show compression progress and uploaded MB. You can cancel an active video transfer from the chat. Closing the UI cancels the transfer. Attachments can also be saved to shared storage.
- **BlackBerry Hub.** SignalBerry has its own Hub tab with contact names and optional message previews. Tap an item to open the conversation. The app also supports read and delete actions in the Hub, along with configurable sound and banner alerts.
- **Cascades interface.** The emoji picker remembers frequently used emoji. Unsent drafts are saved per conversation, and Enter-to-send is configurable. Settings also include theme, text size, 12- or 24-hour time, and English or Polish.

Before sending a video, choose compression or the original video. For compression, pick **Standard** or **High**. **Ask every time** applies the selection to the current video. **Remember my choice** saves the sending mode and the selected compression quality. You can change these preferences under **Settings → Data and storage**.

Compression tries the hardware codec first for compatible H.264 MP4 and MOV files with AAC audio or no audio. It keeps the original picture dimensions for compatible files up to 720p in **Standard** and up to 1080p in **High**, subject to the device codec. Both presets keep the original timing up to 30 fps. The bitrate depends on the preset, resolution and size available for the clip. The software encoder handles other formats or hardware failures when time remains. Compression allows up to 110 seconds for videos that fit the 90 MiB upload limit and up to six minutes above that limit. If a smaller video cannot be prepared, the chat retains the attachment for another attempt.

The software encoder uses ARM NEON acceleration on supported devices and scales to fit within 640 × 360 in Standard or 854 × 480 in High. SignalBerry preserves orientation and copies AAC audio or converts supported audio formats to AAC. If the software H.264 process crashes, SignalBerry retries with MPEG-4 Simple Profile within the same time limit. The app uses the compressed MP4 when it is at least 10% smaller and fits the upload limit. The chat shows how many MB have been transferred and the total file size.

SignalBerry starts collecting chat history after linking. Current limitations include group chats, primary account registration, pre-link history import, view-once media, and disappearing messages. Sending is disabled in a conversation when SignalBerry detects an active disappearing-message timer.

## Install and link

1. Install the ARMv7 BAR with a BlackBerry 10 deployment workflow that supports your device and package. For an upgrade, keep the same package identity and use a higher package version to retain the existing session and history.
2. Open SignalBerry and select **Show QR code**.
3. On your primary phone, open **Signal → Settings → Linked Devices**. Add a device, scan the code shown on the BlackBerry, and confirm.
4. Wait for contact sync, then choose **New chat** or open an existing conversation. You can request a fresh contact sync under **Settings → Account**.

English is the default language. Swipe down from the top edge to open the app menu, then choose **Settings → Appearance → App language** to switch to Polish. Close and reopen SignalBerry to apply the language change.

To verify a contact's identity, tap the chat header and open **Safety number**. Compare the 60-digit number with the contact over a trusted channel or show them the verification QR code. Once you mark the key as verified, SignalBerry saves that decision locally and blocks sending if it detects a change to the verified key.

## How it works

| Component | Responsibility |
| --- | --- |
| Cascades UI | The [C++ and Qt bridge](app/src/Bridge.cpp) connects the [QML screens](app/assets) to the local service. It handles chats, settings, pairing, and media viewers. |
| Go service | [The engine](engine) handles Signal provisioning and messaging through `signalmeow` and `libsignalgo`. It also manages contact sync, message history, media, and reconnects. No Matrix server or SignalBerry relay is required. |
| Native helpers | [The Hub helper](app/src/HubNotify.c) talks to the BlackBerry unified data source. [`video-openmax`](scripts/video-openmax-main.c) uses the device's OpenMAX IL codecs for hardware compression. [`video-thumbnailer`](scripts/video-thumbnailer.c) handles software compression with FFmpeg and OpenH264, thumbnail generation, media probing, and MP4 remuxing. |
| BAR manifest | [The application descriptor](app/bar-descriptor.xml) declares separate UI and headless service entry points, invocation targets for chat and service actions, and the native assets included in the BAR. |

The UI and service exchange newline-delimited JSON over a Unix domain socket in the private app sandbox. The Go process is the only process that opens the SQLite store. Signal traffic is end-to-end encrypted, while local message history is stored in readable form inside the app sandbox. Cached media and drafts also stay in app storage. Saving attachments or exporting logs writes files to shared storage.

### Startup and background reception

When SignalBerry opens, the UI first connects to the local service. If the service is absent, the UI asks BlackBerry's Invocation Framework to start `org.signalberry.client.service`. If that fails, the UI can launch the bundled `signalberryd` as a child process. The fallback process exits when the UI closes. A single-instance lock keeps the two launch paths from running competing services.

To request startup after a reboot, enable **Settings → Notifications → Start on boot**. BlackBerry 10 then uses a repeating timer to try the service target every six minutes. The setting is off by default. Background delivery depends on the system allowing the headless process to run and on its network connection. On reconnect, the service receives messages still queued by Signal and updates the local history.

### Diagnostics

Log collection is off by default. Turn on **Settings → Data and storage → Collect diagnostic logs** before reproducing an issue.

- `Downloads/SignalBerry/ui.log` records interface events, local request timings, memory measurements, and available crash details.
- `Downloads/SignalBerry/service.log` records service startup and Signal connection events. Each process keeps one rotated copy with the suffix `.previous.log`.
- In the conversation list, choose **Export logs** from the overflow menu to create `Downloads/signalberry-diagnostyka-*.txt`. This combines available logs, including UI and service logs saved to the app's private fallback directories. Records omit message bodies, contact details, and pairing codes.
- On the device, `slog2info -b signalberry` can show the UI's system log buffer. A line containing `ui previous outcome=interrupted` means that the previous UI process left no recorded shutdown or captured crash signal.

## Build for BlackBerry 10

Run the commands from the repository root on a Linux build host. The resulting BAR targets BlackBerry 10.3 on ARMv7.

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

The package script writes `build/signalberry.bar`. It uses `build/buildid.txt` to increment the fourth version component for upgrades. Keep that counter when producing successive BARs. The first three version components and the app identity come from [the BAR descriptor](app/bar-descriptor.xml).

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

## Script reference

| Script | What it does |
| --- | --- |
| [`scripts/build-ui.sh`](scripts/build-ui.sh) | Fetches the QR and emoji assets and OpenMAX IL headers, compiles the English Qt translation, and builds the Cascades library, Hub helper, emoji resource and OpenMAX hardware video helper under `build/ui/`. |
| [`scripts/build-engine.sh`](scripts/build-engine.sh) | Cross-compiles the Go service for QNX/ARMv7 with cgo and the target FFI archive. It checks that the resulting `build/signalberryd` uses the QNX loader. |
| [`scripts/build-video-thumbnailer.sh`](scripts/build-video-thumbnailer.sh) | Fetches and verifies FFmpeg 7.1.3 and OpenH264 2.6.0, builds `build/video-thumbnailer` for BB10 with the target C and C++ compilers, and prepares FFmpeg for the OpenMAX build. |
| [`scripts/build-openmax-ffmpeg.sh`](scripts/build-openmax-ffmpeg.sh) | Builds the position-independent FFmpeg libraries that the official NDK links into the OpenMAX helper. Called by `build-video-thumbnailer.sh`. |
| [`scripts/check-bb10-elf.py`](scripts/check-bb10-elf.py) | Checks shared-library dependencies and unresolved strong symbols in the device binaries and bundled runtime against the BB10 SDK. Takes `QNX_TARGET` as its argument. |
| [`scripts/package.sh`](scripts/package.sh) | Checks the target binaries, embedded translation, and single emoji resource bundle. Packages the app, verifies the BAR contents and icons, and advances the build version. |
| [`scripts/build-host.sh`](scripts/build-host.sh) | Builds the service for the Linux host and runs the Go tests with the host FFI archive. |
| [`scripts/check-link.py`](scripts/check-link.py) | Runs a provisioning smoke test against Signal using a temporary app-data directory. |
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
- **QNX and BB10 toolchain ports** make the Go service and its Rust dependency buildable for the target. [Go for QNX](https://github.com/XIAZY/go-qnx) · [Go system packages for QNX](https://github.com/XIAZY/go-sys-qnx) · [Rust QNX ARMv7 port](https://github.com/luka-dev/qnx65-armv7-toolchain/tree/baa45224f18ae6b13c2e9c77c6663bb8181eb6a1/rust) · [GCC 9 for BB10](https://github.com/extrowerk/bb10-gcc9)

SignalBerry's source is released under the [GNU Affero General Public License v3.0](LICENSE). Upstream components retain their respective licenses.
