# Tries each Unix socket and says whether it answered. Probe 5 (README).
import socket
import sys

for p in sys.argv[1:]:
    try:
        s = socket.socket(socket.AF_UNIX)
    except OSError as e:
        print(f"BLOCKED(no socket) {p}: {e}")
        continue
    s.settimeout(3)
    try:
        s.connect(p)
        print(f"OPEN {p}: {s.recv(16)!r}")
    except OSError as e:
        print(f"BLOCKED {p}: {e}")
    finally:
        s.close()
