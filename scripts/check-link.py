#!/usr/bin/env python3
"""Exercise the real provisioning socket with a temporary, unlinked account."""
import argparse
import base64
import json
from pathlib import Path
import socket
import subprocess
import tempfile
import time
from urllib.parse import parse_qs, urlparse


def request(endpoint, op):
    with socket.socket(socket.AF_UNIX) as conn:
        conn.settimeout(5)
        conn.connect(str(endpoint))
        conn.sendall(json.dumps({"op": op}).encode() + b"\n")
        with conn.makefile("rb") as stream:
            result = json.load(stream)
    if "error" in result:
        raise RuntimeError(result["error"])
    return result.get("data")


def check(foreground=False):
    binary = Path(__file__).resolve().parents[1] / "build/signalberryd-linux"
    with tempfile.TemporaryDirectory(prefix="signalberry-") as tmp:
        args = [binary, "-data", tmp, "-shared", tmp]
        if foreground:
            args.append("-foreground")
        proc = subprocess.Popen(args)
        try:
            endpoint = Path(tmp) / "ipc"
            deadline = time.monotonic() + 45
            while not endpoint.exists() and time.monotonic() < deadline:
                if proc.poll() is not None:
                    raise RuntimeError("Backend zakończył pracę podczas uruchamiania")
                time.sleep(0.1)
            if request(endpoint, "status")["state"] != "unlinked":
                raise RuntimeError("Oczekiwano nowej sesji")
            request(endpoint, "link")
            while time.monotonic() < deadline:
                state = request(endpoint, "status")
                if state["state"] == "qr":
                    uri = urlparse(state["qr"])
                    params = parse_qs(uri.query)
                    if ((uri.scheme,uri.netloc) != ("sgnl","linkdevice")
                        or not params.get("uuid") or len(base64.b64decode(params["pub_key"][0],validate=True)) != 33):
                        raise ValueError("Nieprawidłowy URI parowania")
                    print("Signal zwrócił adres parowania i klucz publiczny. Sesja testowa zakończona.")
                    return
                if state["state"] == "unlinked":
                    raise RuntimeError(state.get("notice"))
                time.sleep(0.25)
            raise TimeoutError("Brak kodu QR w ciągu 45 s")
        finally:
            proc.terminate()
            try:
                proc.wait(timeout=6)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--foreground", action="store_true", help="exercise the child process launch mode")
    check(parser.parse_args().foreground)
