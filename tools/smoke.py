#!/usr/bin/env python3
"""Check a running ReOpenedSpy over the wire: QR2, GP, search, peerchat, SB.

Usage: python3 tools/smoke.py HOST   (CI runs it against the Compose stack)
"""
from __future__ import annotations

import socket
import sys


def qr_available(host: str) -> None:
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    s.settimeout(5)
    s.sendto(b"\x09\x00\x00\x00\x00gmtest\x00", (host, 27900))
    reply, _ = s.recvfrom(64)
    assert reply == b"\xfe\xfd\x09\x00\x00\x00\x00", reply
    s.close()


def read_until(sock: socket.socket, marker: bytes) -> bytes:
    data = b""
    while marker not in data:
        chunk = sock.recv(4096)
        if not chunk:
            break
        data += chunk
    return data


def gp_greeting(host: str) -> None:
    with socket.create_connection((host, 29900), timeout=5) as s:
        greeting = read_until(s, b"\\final\\")
        assert greeting.startswith(b"\\lc\\1\\challenge\\"), greeting


def peerchat_usrip(host: str) -> None:
    with socket.create_connection((host, 6667), timeout=5) as s:
        s.sendall(b"USRIP\r\n")
        assert b" 302 " in read_until(s, b"\r\n")


def tcp_open(host: str, port: int) -> None:
    socket.create_connection((host, port), timeout=5).close()


def main() -> int:
    host = sys.argv[1] if len(sys.argv) > 1 else "127.0.0.1"
    qr_available(host)
    gp_greeting(host)
    peerchat_usrip(host)
    for port in (28900, 28910, 29901, 29920, 28902):
        tcp_open(host, port)
    print("QR, GP, peerchat, server browsing, search, gstats and the UT master answered.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
