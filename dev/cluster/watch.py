#!/usr/bin/env python3
# Copyright Mattia Iaria
# SPDX-License-Identifier: Apache-2.0
"""Sends requests to a Gateway without stopping, until it is told to (SIGTERM).

    watch.py <port> <host> <file> <name>=<path>=<status>[=<variable>][=keep] ...

Each sampler sends one request after the other to its path, up to 40 a second, with the
Key in the given environment variable if there is one, on a new connection each time or,
with "keep", on the same. It expects one status. What it saw is written to the file as
JSON: how many of each status, when the unexpected ones came and what they said.
"""
import http.client
import json
import os
import signal
import sys
import threading
import time

port, host, out, samplers = int(sys.argv[1]), sys.argv[2], sys.argv[3], sys.argv[4:]
stop = threading.Event()
signal.signal(signal.SIGTERM, lambda *_: stop.set())
seen = {}


def sample(name, path, expected, key, keep):
    counts, odd = {}, []
    seen[name] = {"expected": expected, "counts": counts, "unexpected": odd}
    headers = {"Host": host}
    if key:
        headers["Authorization"] = "Bearer " + key
    connection, used = None, 0
    while not stop.is_set():
        at = time.time()
        try:
            if connection is None:
                connection, used = http.client.HTTPConnection("127.0.0.1", port, timeout=10), 0
            connection.request("GET", path, headers=headers)
            answer = connection.getresponse()
            said = answer.read()[:200].decode(errors="replace")
            status, used = str(answer.status), used + 1
            if not keep or answer.will_close:
                connection.close()
                connection = None
        except (OSError, http.client.HTTPException) as error:
            # A proxy may close a connection between two requests: a client opens
            # another. A connection that fails at its first request is a refusal.
            status, said = "reopened" if used else type(error).__name__, str(error)
            connection.close()
            connection = None
        counts[status] = counts.get(status, 0) + 1
        if status not in (expected, "reopened"):
            if odd and odd[-1]["status"] == status and at - odd[-1]["last"] < 1:
                odd[-1]["requests"] += 1
                odd[-1]["last"] = at
            else:
                odd.append({"status": status, "requests": 1, "first": at, "last": at, "said": said})
        stop.wait(0.025)


threads = []
for text in samplers:
    name, path, expected, *more = text.split("=")
    key = next((os.environ[m] for m in more if m != "keep"), "")
    threads.append(threading.Thread(target=sample, args=(name, path, expected, key, "keep" in more)))
for thread in threads:
    thread.start()
for thread in threads:
    thread.join()
with open(out, "w", encoding="utf-8") as f:
    json.dump(seen, f, indent=1)
