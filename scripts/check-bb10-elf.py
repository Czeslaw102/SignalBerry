#!/usr/bin/env python3
"""Check strong ELF imports against the SDK and shared libraries bundled in the BAR."""
from pathlib import Path
import re
import subprocess
import sys


def read(*args):
    return subprocess.check_output(args, text=True, stderr=subprocess.PIPE)


def symbols(path, option):
    for line in read("nm", "-D", option, path).splitlines():
        fields = line.split()
        if len(fields) >= 2:
            yield fields[-2], fields[-1]


def libraries(entry, search_paths):
    pending = [entry.resolve()]
    loaded = set()
    while pending:
        path = pending.pop()
        if path in loaded:
            continue
        loaded.add(path)
        for name in re.findall(r"\(NEEDED\).*\[([^\]]+)\]", read("readelf", "-d", path)):
            dependency = next((folder / name for folder in search_paths if (folder / name).is_file()), None)
            if dependency is None:
                raise SystemExit(f"{path.name}: brakuje biblioteki {name}")
            pending.append(dependency.resolve())
    return loaded


def check(entry, runtime, paths):
    loaded = libraries(entry, paths)
    exports = set()
    for library in loaded:
        for _, name in symbols(library, "--defined-only"):
            exports.add(name.replace("@@", "@"))
            if "@@" in name:
                exports.add(name.split("@", 1)[0])
    for library in sorted(loaded):
        if library != entry.resolve() and library.parent != runtime.resolve():
            continue
        missing = [
            name for kind, name in symbols(library, "--undefined-only")
            if kind == "U" and name not in exports
        ]
        if missing:
            raise SystemExit(f"{library.name}: brak symboli {', '.join(sorted(missing))}")
    print(f"{entry.name}: znaleziono symbole i {len(loaded)-1} bibliotek w SDK lub pakiecie")


if __name__ == "__main__":
    if len(sys.argv) != 2:
        raise SystemExit(f"Użycie: {sys.argv[0]} QNX_TARGET")
    repo = Path(__file__).resolve().parents[1]
    runtime = repo / "build/runtime"
    sdk = Path(sys.argv[1]) / "armle-v7"
    search = [runtime, sdk / "lib", sdk / "usr/lib", sdk / "usr/lib/qt4/lib", sdk / "usr/lib/bb1"]
    check(repo / "build/signalberryd", runtime, search)
    check(repo / "build/ui/libsignalberry.so", runtime, search)
    check(repo / "build/ui/signalberry-hub", runtime, search)
    check(repo / "build/ui/video-openmax", runtime, search)
    check(repo / "build/video-thumbnailer", runtime, search)
