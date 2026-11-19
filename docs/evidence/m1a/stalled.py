#!/usr/bin/env python3
"""stalled opens N SSE connections and never reads them.

The harder half of the M1-A back-pressure acceptance: a browser tab still drains
its socket, while these clients leave everything in the kernel receive buffer
until TCP's window closes. The panel must stay flat anyway — every stream has a
64-slot queue that drops the oldest point, and the write deadline keeps a stuck
connection from pinning a goroutine forever.

    PANEL=10.0.0.1:8112 CONNS=10 HOLD=60 python3 stalled.py

Run it inside the throttled netns together with
`tc qdisc add dev veth0 root netem rate 80kbit` (10KB/s).
"""
import os
import socket
import time

host, _, port = os.environ.get("PANEL", "10.0.0.1:8112").partition(":")
port = int(port or 8112)
conns = int(os.environ.get("CONNS", 10))
hold = float(os.environ.get("HOLD", 60))

socks = []
for _ in range(conns):
    s = socket.create_connection((host, port), timeout=5)
    s.sendall(b"GET /api/stream/metrics HTTP/1.1\r\nHost: " +
              host.encode() + b"\r\nAccept: text/event-stream\r\n\r\n")
    socks.append(s)
print("stalled sockets held:", conns, flush=True)
time.sleep(hold)

total = 0
for s in socks:
    s.setblocking(False)
    while True:
        try:
            b = s.recv(65536)
        except BlockingIOError:
            break
        if not b:
            break
        total += len(b)
print("bytes sitting in the", conns, "receive buffers:", total, flush=True)
for s in socks:
    s.close()
