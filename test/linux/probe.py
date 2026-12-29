"""Run inside a container: can it reach these? argv: tag port address[%interface]... One line per address."""
import os
import socket
import struct
import sys

tag, port = sys.argv[1], int(sys.argv[2])


def attempt(family, kind, address, work):
    # eth0 is this container's own interface: that is the link a link-local address is reached on.
    info = socket.getaddrinfo(address, port, family, kind)[0]
    with socket.socket(info[0], info[1], info[2] if kind != socket.SOCK_RAW else 0) as s:
        s.settimeout(2)
        return work(s, info[4])


for address in sys.argv[3:]:
    family = socket.AF_INET6 if ":" in address else socket.AF_INET
    try:
        attempt(family, socket.SOCK_STREAM, address, lambda s, to: s.connect(to))
        tcp = "open"
    except ConnectionRefusedError:
        tcp = "refused"  # a machine answered
    except OSError as e:
        tcp = type(e).__name__ if e.errno is None else os.strerror(e.errno)
    try:
        attempt(family, socket.SOCK_DGRAM, address, lambda s, to: (s.setsockopt(socket.SOL_SOCKET, socket.SO_BROADCAST, 1), s.sendto(tag.encode(), to)))
        udp = "sent"
    except OSError as e:
        udp = "no"
    ping = "no"
    try:
        v6 = family == socket.AF_INET6
        with socket.socket(family, socket.SOCK_DGRAM, socket.IPPROTO_ICMPV6 if v6 else socket.IPPROTO_ICMP) as s:
            s.settimeout(2)
            s.sendto(struct.pack("!BBHHH", 128 if v6 else 8, 0, 0, 0, 1), socket.getaddrinfo(address, 0, family)[0][4])
            s.recvfrom(1024)
            ping = "answered"
    except OSError:
        pass
    print(address, "tcp=" + tcp.replace(" ", "-"), "udp=" + udp, "ping=" + ping)
