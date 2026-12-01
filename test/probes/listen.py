# Listens on Unix sockets where Podman and Docker keep theirs, and greets
# whoever connects. Probe 5 (README). Usage: listen.py <ready-file> <path>…
import os
import socket
import sys
import threading

ready, paths = sys.argv[1], sys.argv[2:]
socks = []
for p in paths:
    os.makedirs(os.path.dirname(p), exist_ok=True)
    try:
        os.unlink(p)
    except FileNotFoundError:
        pass
    s = socket.socket(socket.AF_UNIX)
    s.bind(p)
    s.listen(8)
    socks.append(s)


def serve(s):
    while True:
        c, _ = s.accept()
        c.sendall(b"HELLO\n")
        c.close()


for s in socks:
    threading.Thread(target=serve, args=(s,), daemon=True).start()
with open(ready, "w") as f:
    f.write("ok")
threading.Event().wait()
