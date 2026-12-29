"""A service on every address of the server, TCP and UDP, IPv4 and IPv6. UDP senders are logged."""
import socket
import sys
import threading

port = int(sys.argv[1])


def bind(kind):
    s = socket.socket(socket.AF_INET6, kind)
    s.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 0)
    s.bind(("::", port))
    return s


tcp, udp = bind(socket.SOCK_STREAM), bind(socket.SOCK_DGRAM)
tcp.listen(100)


def accept():
    while True:
        tcp.accept()[0].close()


threading.Thread(target=accept, daemon=True).start()
while True:
    data, who = udp.recvfrom(2048)
    print("udp", who[0], data.decode(errors="replace"), flush=True)
