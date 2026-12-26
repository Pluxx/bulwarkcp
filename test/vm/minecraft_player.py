"""A player who only signs in and stays, for a server that asks nobody else about accounts: Minecraft 1.21.4 (protocol 769), offline mode."""
import socket
import struct
import time
import uuid
import zlib


def varint(n):
    out = b""
    while True:
        n, low = n >> 7, n & 0x7F
        out += bytes([low | (0x80 if n else 0)])
        if not n:
            return out


def text(s):
    raw = s.encode()
    return varint(len(raw)) + raw


class Player:
    KEEP_ALIVE, KICKED = 0x27, 0x1D

    def __init__(self, host, port, name):
        self.sock = socket.create_connection((host, port), 10)
        self.sock.settimeout(40)
        self.squeezed, self.seen = False, []
        self.send(0, varint(769) + text(host) + struct.pack(">H", port) + varint(2))
        self.send(0, text(name) + uuid.uuid3(uuid.NAMESPACE_DNS, name).bytes)
        while (packet := self.read())[0] != 2:
            assert packet[0] == 3, packet  # else it was refused
            self.squeezed = True
        self.send(3)
        while (packet := self.read())[0] != 3:
            if packet[0] == 0x0E:
                self.send(7, varint(0))
            elif packet[0] == 4:
                self.send(4, packet[1])
            assert packet[0] != 2, packet
        self.send(3)

    def send(self, number, data=b""):
        data = varint(number) + data
        if self.squeezed:
            data = varint(0) + data
        self.sock.sendall(varint(len(data)) + data)

    def take(self, n):
        out = b""
        while len(out) < n:
            part = self.sock.recv(n - len(out))
            if not part:
                raise EOFError
            out += part
        return out

    def number(self, take):
        n = shift = 0
        while True:
            b = take(1)[0]
            n |= (b & 0x7F) << shift
            shift += 7
            if b < 0x80:
                return n

    def read(self):
        data = self.take(self.number(self.take))
        def part(n):
            nonlocal data
            head, data = data[:n], data[n:]
            return head
        if self.squeezed and self.number(part):
            data = zlib.decompress(data)
        return self.number(part), data

    def stay(self, seconds):
        """Returns why it was thrown out, or None."""
        end = time.time() + seconds
        while time.time() < end:
            number, data = self.read()
            if number == self.KEEP_ALIVE:
                self.send(0x1A, data)
            elif number == self.KICKED:
                return data
            elif number in (0x1E, 0x3B, 0x73):
                self.seen.append(data)
        return None
