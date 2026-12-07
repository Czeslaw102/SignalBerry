# libsignal na BlackBerry 10 ARMv7

SignalBerry przypina libsignal **v0.108.7** (`68ba4f58a6c41553ac31c955d34d961b181e062b`). Pakiet `libsignal-ffi` buduje statyczne archiwum Rust. Jego drzewo zależności obejmuje BoringSSL, które kompiluje również źródła C++17.

Do prób Rust użyto [portu QNX ARMv7](https://github.com/luka-dev/qnx65-armv7-toolchain/tree/baa45224f18ae6b13c2e9c77c6663bb8181eb6a1/rust) z `nightly-2026-07-21`, `rust-src` i targetem `armv7-unknown-nto-qnx650.json`. Port trzeba zestawić z nagłówkami **BlackBerry Native SDK 10.3.1.995**, bo same zgodne architektura i nazwa QNX nie gwarantują zgodności ABI.

| Plik | Zastosowanie |
| --- | --- |
| `libc-bb10-stat.patch` | Nakłada się na `libc` 0.2.185 z portu Rust oraz na 0.2.186 używane przez libsignal po wprowadzeniu w nim gałęzi ARM z portu. Usuwa pola czasowe QNX 7+ z `struct stat`. |
| `rust-std-bb10-stat.patch` | W rozszerzeniu `std::os::nto::fs::MetadataExt` czyta całe sekundy z `stat` BB10 i zwraca zero dla nanosekund. Nakłada się na `rust-src`. |
| `libc-bb10-keepalive.patch` | Wybiera stałe sieciowe starszego stosu dla `nto65`, w tym `TCP_KEEPALIVE=4` i `AF_INET6=24`. |
| `socket2-bb10.patch` | Przełącza `socket2` 0.6.4 na `TCP_KEEPALIVE` dla `nto65`. |
| `ring-bb10.patch` | Włącza `ring::rand::SystemRandom` dla QNX przez istniejący backend QNX w `getrandom`. |
| `check-abi.c` i `check-abi.rs` | Asercje kompilacyjne rozmiarów i pól wspólnych dla SDK i Rust. Sprawdzają wybrane struktury, w tym 72-bajtowe `stat`. |
| `clang-bb10-string.patch` | Dostosowuje deklaracje SDK `string.h` do Clanga i nagłówków libstdc++ 9. Nakłada się na kopię nagłówka SDK przeznaczoną dla kompilacji BoringSSL. |
| `bb10-boringssl-prelude.h` | Dołączany na początku plików C++ BoringSSL, aby deklaracje SDK zostały wczytane przed blokami powiązania C++. |
| `bb10-unwind.c` | Dostarcza dwa symbole używane do diagnostyki stosu Rust na ARM EHABI. |
| `bb10-entropy.c` i `bb10-entropy.h` | Adapter dla wariantu `getentropy` BoringSSL. Pobiera do 256 bajtów z `/dev/urandom`, którego używa też Go-QNX. Błędy odczytu są przekazywane wywołującemu. |

Przy kompilacji części C użyj ARMv7 EABI softfp i sysrootu BB10. `CRATE_CC_NO_DEFAULTS=1` pozwala użyć kompilatora dostarczającego pełne flagi dla tego celu, ponieważ `cc-rs` nie rozpoznaje ARMv7 QNX. Bindgen powinien dostać identyczne flagi ABI i nagłówki. Standardowa biblioteka C++ z qcc 4.8.3 używanego do Cascades nie zawiera `string_view` wymaganego przez BoringSSL. Backend można kompilować z osobnym toolchainem C++17, ponieważ UI i usługa działają w oddzielnych procesach. [Port GCC 9 dla BB10](https://github.com/extrowerk/bb10-gcc9) Kompilując BoringSSL dla tego celu, wariant `getentropy` trzeba połączyć z adapterem powyżej (wymusić dołączenie nagłówka i zmapować `getentropy` na `signalberry_getentropy`).

W sprawdzonym toolchainie użyto nagłówków GCC 9.3.0 z portu BB10 i Clanga, ze standardem C++17 bez rozszerzeń GNU. W kopii `wchar.h` z portu GCC usunięto nadmiarowe przeciążenie `wcsstr(wchar_t *, const wchar_t *)`, które libstdc++ definiuje w `cwchar`. W BoringSSL ustawiono `OPENSSL_NO_ASM=ON` i `BUILD_TESTING=OFF`. SDK definiuje `time_t` jako typ bez znaku, więc dla `ssl_lib.cc` ostrzeżenie Clanga `-Wtautological-unsigned-zero-compare` pozostawiono jako ostrzeżenie.

Skrypt `assemble-ffi.sh` łączy archiwum Rust z adapterami BB10. Jeśli użyto osobnych archiwów BoringSSL, przekaż je po archiwum Rust.

```sh
CC=bb10-clang ./scripts/ports/assemble-ffi.sh build/ffi /sciezka/libsignal_ffi.a /sciezka/libssl.a /sciezka/libcrypto.a
SIGNAL_FFI_DIR="$PWD/build/ffi" ./scripts/build-engine.sh
python3 scripts/check-bb10-elf.py "$QNX_TARGET"
./scripts/package.sh
```

Jeśli backend używa współdzielonej biblioteki libstdc++, skopiuj odpowiednie pliki ARMv7 `libstdc++.so.6` i `libgcc_s.so.1` do `build/runtime/` przed sprawdzeniem i pakowaniem.

Przy końcowym linkowaniu sterownik C dla BB10 powinien pominąć linuksową flagę `-ldl`. Funkcje `dlopen` i `dladdr` są w libc QNX. Jeżeli używasz współdzielonego libstdc++ 9, sterownik musi wyszukiwać tę wersję przed biblioteką standardową dołączoną do starszego SDK.

O zgodności z BB10 decydują również symbole importowane z bibliotek systemowych i próba uruchomienia na urządzeniu. Przed pakowaniem zweryfikuj linkowanie właściwego `libsignal_ffi.a`, interpreter `/usr/lib/ldqnx.so.2` i dostępność importowanych symboli w bibliotekach BB10.
