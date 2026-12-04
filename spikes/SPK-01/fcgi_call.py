#!/usr/bin/env python3
"""Minimal FastCGI client to invoke PHP-FPM pools directly for spike testing."""
import socket
import struct
import sys


def encode_kv(k: bytes, v: bytes) -> bytes:
    def enc_len(n: int) -> bytes:
        if n < 128:
            return struct.pack("B", n)
        return struct.pack(">I", n | 0x80000000)

    return enc_len(len(k)) + enc_len(len(v)) + k + v


def record(rec_type: int, req_id: int, payload: bytes) -> bytes:
    pad_len = (8 - (len(payload) % 8)) % 8
    header = struct.pack(">BBHHBB", 1, rec_type, req_id, len(payload), pad_len, 0)
    return header + payload + (b"\x00" * pad_len)


def call_fcgi(port: int, script_filename: str, query: str = "") -> str:
    params = {
        b"SCRIPT_FILENAME": script_filename.encode(),
        b"REQUEST_METHOD": b"GET",
        b"QUERY_STRING": query.encode(),
        b"SCRIPT_NAME": b"/" + script_filename.rsplit("/", 1)[-1].encode(),
        b"SERVER_PROTOCOL": b"HTTP/1.1",
        b"GATEWAY_INTERFACE": b"CGI/1.1",
    }
    param_bytes = b"".join(encode_kv(k, v) for k, v in params.items())
    req = (
        record(1, 1, struct.pack(">HB5x", 1, 0))  # BEGIN_REQUEST (RESPONDER)
        + record(4, 1, param_bytes)  # PARAMS
        + record(4, 1, b"")  # PARAMS end
        + record(5, 1, b"")  # STDIN end
    )

    with socket.create_connection(("127.0.0.1", port), timeout=10) as s:
        s.sendall(req)
        stdout = bytearray()
        stderr = bytearray()
        while True:
            hdr = s.recv(8)
            if not hdr:
                break
            while len(hdr) < 8:
                hdr += s.recv(8 - len(hdr))
            ver, rtype, rid, clen, plen, _ = struct.unpack(">BBHHBB", hdr)
            body = bytearray()
            while len(body) < clen + plen:
                chunk = s.recv(clen + plen - len(body))
                if not chunk:
                    break
                body.extend(chunk)
            content = bytes(body[:clen])
            if rtype == 6:
                stdout.extend(content)
            elif rtype == 7:
                stderr.extend(content)
            elif rtype == 3:
                break
        if stderr:
            return stdout.decode(errors="replace") + "\n[STDERR] " + stderr.decode(errors="replace")
        return stdout.decode(errors="replace")


if __name__ == "__main__":
    port = int(sys.argv[1])
    script = sys.argv[2]
    query = sys.argv[3] if len(sys.argv) > 3 else ""
    out = call_fcgi(port, script, query)
    parts = out.split("\r\n\r\n", 1)
    print(parts[1] if len(parts) == 2 else out)
