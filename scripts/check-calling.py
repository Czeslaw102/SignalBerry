#!/usr/bin/env python3
"""Watch signalling from the single test contact configured in the probe engine."""

import argparse
import base64
import json
from pathlib import Path
import socket
import time
from uuid import UUID


def request(endpoint, **command):
    with socket.socket(socket.AF_UNIX) as conn:
        conn.settimeout(12)
        conn.connect(str(endpoint))
        conn.sendall(json.dumps(command).encode() + b"\n")
        with conn.makefile("rb") as stream:
            response = json.load(stream)
    if "error" in response:
        raise RuntimeError(response["error"])
    return response["data"]


def busy_signal(call_id):
    # CallMessage.busy (field 5), containing Busy.id (uint64 field 1).
    call_id = int(call_id)
    if not 0 < call_id < 2**64:
        raise ValueError("Invalid Signal call ID")
    busy = bytearray([0x08])
    while call_id >= 0x80:
        busy.append((call_id & 0x7F) | 0x80)
        call_id >>= 7
    busy.append(call_id)
    return base64.b64encode(bytes([0x2A, len(busy)]) + busy).decode("ascii")


def check(endpoint, duration, busy_peer=None):
    state = request(endpoint, op="status")
    if state["state"] != "online":
        raise RuntimeError("Start the linked probe engine and wait until it is online")
    owner = state["owner"]
    sequence = 0
    deadline = time.monotonic() + duration
    seen = set()
    print("Listening for direct audio call signals", flush=True)
    while time.monotonic() < deadline:
        for event in request(endpoint, op="callSignals", owner=owner, after=sequence):
            sequence = event["sequence"]
            kind, call_id = event["kind"], event["callId"]
            print(f"{kind}  call={call_id}  sender_device={event['device']}", flush=True)
            if busy_peer and kind == "offer" and call_id not in seen:
                request(endpoint, op="callSignal", owner=owner, peer=busy_peer, callSignal=busy_signal(call_id))
                seen.add(call_id)
                print(f"Signal accepted the busy response for call {call_id}", flush=True)
        time.sleep(0.25)
    if not sequence:
        raise TimeoutError("No call signalling received from the test contact")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("data", type=Path, help="private data directory of the running probe engine")
    parser.add_argument("--seconds", type=int, default=60)
    parser.add_argument("--reply-busy", metavar="ACI", type=UUID, help="send Busy back to this configured test contact")
    args = parser.parse_args()
    if args.seconds <= 0:
        parser.error("--seconds must be positive")
    try:
        check(args.data / "ipc", args.seconds, str(args.reply_busy) if args.reply_busy else None)
    except (OSError, RuntimeError, ValueError) as err:
        parser.exit(1, f"{err}\n")
