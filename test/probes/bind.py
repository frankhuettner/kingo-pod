# Probe D (step 4c2): inside kingo's sandbox on a Mac, listen on every
# network card and on this laptop only; then take connections for a while.
# Prints one line per address: "<addr> bind ok" or "<addr> bind <error>",
# and "<addr> accepted <peer>" for each connection that came.
import socket, sys, threading, time

port = int(sys.argv[1])
socks = []
for fam, addr in ((socket.AF_INET, "0.0.0.0"), (socket.AF_INET, "127.0.0.1")):
    p = port if addr == "0.0.0.0" else port + 1
    s = socket.socket(fam, socket.SOCK_STREAM)
    s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    try:
        s.bind((addr, p))
        s.listen(5)
        s.settimeout(0.2)
        socks.append((addr, s))
        print(addr, p, "bind ok", flush=True)
    except OSError as e:
        print(addr, p, "bind", e.strerror or e, flush=True)

end = time.time() + float(sys.argv[2]) if len(sys.argv) > 2 else time.time() + 6
while time.time() < end:
    for addr, s in socks:
        try:
            c, peer = s.accept()
            print(addr, "accepted", peer[0], flush=True)
            c.close()
        except OSError:
            pass
