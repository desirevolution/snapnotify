#!/usr/bin/env python3
"""Exercise the actual packaged native executable without external services."""

import json
import os
from pathlib import Path
import signal
import socket
import socketserver
import subprocess
import sys
import tempfile
import threading
import time
import urllib.request
import wave


def wait_for(check, seconds=8):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        try:
            if check():
                return
        except (OSError, ValueError):
            pass
        time.sleep(0.05)
    raise RuntimeError("native smoke test timed out")


class SnapcastPeer(socketserver.StreamRequestHandler):
    def handle(self):
        request = json.loads(self.rfile.readline(65536))
        assert request["method"] == "Server.GetStatus"
        # Deliberately omit the notification stream to exercise the failure
        # path without playing anything or requiring an audio device.
        response = {"jsonrpc": "2.0", "id": request["id"],
                    "result": {"server": {"groups": [], "streams": []}}}
        self.wfile.write(json.dumps(response).encode() + b"\n")


def main():
    binary = Path(sys.argv[1]).resolve(strict=True)
    version = sys.argv[2]
    with tempfile.TemporaryDirectory(prefix="snapnotify-smoke-") as directory, \
            socketserver.TCPServer(("127.0.0.1", 0), SnapcastPeer) as peer:
        threading.Thread(target=peer.serve_forever, daemon=True).start()
        path = Path(directory)
        (path / "sounds").mkdir()
        (path / "tmp").mkdir()
        with wave.open(str(path / "sounds" / "test.wav"), "wb") as file:
            file.setparams((1, 2, 48000, 0, "NONE", "not compressed"))
            file.writeframes(b"\0" * 960)
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
        (path / "config.yaml").write_text(
            f'http:\n  listen: "127.0.0.1:{port}"\n'
            f'snapcast:\n  control_address: "127.0.0.1:{peer.server_address[1]}"\n'
            'audio:\n  directory: "./sounds"\n'
            'limits:\n  queue_size: 2\n'
        )
        base = f"http://127.0.0.1:{port}"
        def request(endpoint, method="GET"):
            req = urllib.request.Request(base + endpoint, method=method)
            with urllib.request.urlopen(req, timeout=1) as response:
                return response.read()

        with (path / "service.log").open("w+") as log:
            proc = subprocess.Popen([str(binary), "-config", str(path / "config.yaml")],
                                    env={**os.environ, "TMPDIR": str(path / "tmp")},
                                    stdout=log, stderr=log)
            try:
                wait_for(lambda: json.loads(request("/healthz"))["status"] == "ok")
                subprocess.run([str(binary), "-healthcheck", base + "/healthz"],
                               check=True, timeout=4)
                assert json.loads(request("/api/config"))["version"] == version
                assert json.loads(request("/api/ids")) == ["test"]
                assert b"snapnotify" in request("/")
                assert request("/app.js")
                assert request("/style.css")
                result = json.loads(request("/play/test", "POST"))
                assert result["status"] == "queued"
                job_id = result["job"]["id"]
                def failed():
                    status = json.loads(request("/api/status"))
                    return status["state"] == "idle" and any(
                        e["id"] == job_id and e["state"] == "failed"
                        and "notification stream not found" in e.get("error", "")
                        for e in status["history"])
                wait_for(failed)
                temp_dirs = list((path / "tmp").glob("snapnotify-*"))
                assert len(temp_dirs) == 1 and not list(temp_dirs[0].iterdir())
                if Path(f"/proc/{proc.pid}/status").exists():
                    rss = next(line for line in Path(f"/proc/{proc.pid}/status").read_text().splitlines()
                               if line.startswith("VmRSS:"))
                    print("Native process RSS after failed notification:", rss.split(":", 1)[1].strip())
                proc.send_signal(signal.SIGTERM)
                assert proc.wait(timeout=10) == 0
                assert not list((path / "tmp").iterdir()), "temporary directory leaked on shutdown"
                print("PASS: native archive version, health, UI assets, trigger failure and SIGTERM cleanup")
            except BaseException:
                log.seek(0)
                print(log.read(), file=sys.stderr)
                raise
            finally:
                if proc.poll() is None:
                    proc.kill()
                    proc.wait()
                peer.shutdown()


if __name__ == "__main__":
    main()
