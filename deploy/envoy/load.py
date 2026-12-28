#!/usr/bin/env python3
"""G16 -load-runner for D. The private pipe carries a plan, never HTTP bodies."""

import base64
import json
import os
from pathlib import Path
import shutil
import signal
import socket
import ssl
import subprocess
import sys
import tempfile
import time

HERE = Path(__file__).resolve().parent
LOCAL = "127.0.0.1"


def prepare(work, plan):
    host, port = plan["Target"].split(":")
    if plan["Path"] != "h2" or host != LOCAL or not 1024 <= int(port) <= 65535:
        raise ValueError("D requires a loopback G16 H2 listener")
    # The SDK validates the edge IP. The upstream pins the separate, ephemeral
    # G16 certificate. Neither the worker's tokens nor its plan go to disk.
    runtime = work / "deploy/envoy/runtime"
    runtime.mkdir(parents=True)
    (runtime / "go-ca.pem").write_text(ssl.DER_cert_to_PEM_cert(
        base64.b64decode(plan["Certificate"], validate=True)))
    (runtime / "tls.conf").write_text(
        "[req]\nprompt=no\ndistinguished_name=dn\nx509_extensions=ext\n"
        "[dn]\nCN=loopback\n[ext]\nsubjectAltName=IP:127.0.0.1\n")
    subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes",
                    "-days", "1", "-config", "tls.conf", "-keyout", "edge-key.pem",
                    "-out", "edge.pem"], cwd=runtime, stderr=subprocess.DEVNULL,
                   timeout=10, check=True)
    plan["Certificate"] = base64.b64encode(ssl.PEM_cert_to_DER_cert(
        (runtime / "edge.pem").read_text())).decode()
    with socket.socket() as sock:
        sock.bind((LOCAL, 0))
        public = sock.getsockname()[1]

    cfg = json.loads((HERE / "envoy.yaml").read_text())
    cfg["admin"]["address"]["pipe"]["path"] = "admin.sock"
    listener, = cfg["static_resources"]["listeners"]
    cluster, = cfg["static_resources"]["clusters"]
    listener["address"]["socket_address"].update(address=LOCAL, port_value=public)
    hcm = listener["filter_chains"][0]["filters"][0]["typed_config"]
    vhost, = hcm["route_config"]["virtual_hosts"]
    # Only the fixture has two different numeric authorities. G16 checks
    # exactly its own ephemeral port before dispatch to the shared handler.
    vhost["routes"][0]["route"]["host_rewrite_literal"] = plan["Target"]
    plan["Target"] = f"{LOCAL}:{public}"
    vhost["domains"] = [plan["Target"]]
    endpoint = cluster["load_assignment"]["endpoints"][0]["lb_endpoints"][0]["endpoint"]
    endpoint["address"]["socket_address"].update(address=LOCAL, port_value=int(port))
    upstream = cluster["transport_socket"]["typed_config"]
    upstream.pop("sni")
    # bench/gateway.go signs its IP-only test certificate with Ed25519.
    upstream["common_tls_context"]["tls_params"]["signature_algorithms"] = ["ed25519"]
    validation = upstream["common_tls_context"]["validation_context"]
    validation["match_typed_subject_alt_names"] = [{"san_type": "IP_ADDRESS", "matcher": {"exact": LOCAL}}]
    (work / "lab.yaml").write_text(json.dumps(cfg))


def stop(child):
    if child.poll() is None:
        child.terminate()
        try:
            child.wait(timeout=3)
        except subprocess.TimeoutExpired:
            child.kill()
            child.wait(timeout=3)


def run():
    if sys.argv[1:] != ["-role=load"]:
        raise ValueError("use as a G16 load runner")
    os.umask(0o077)
    binary = shutil.which("envoy")
    if not binary or not shutil.which("g18-bench"):
        raise FileNotFoundError("need pinned Envoy and G16 worker")
    binary = str(Path(binary).resolve())
    subprocess.run([HERE / "pin.sh", binary], check=True, timeout=10,
                   stdout=subprocess.DEVNULL)
    plan = json.loads(sys.stdin.buffer.readline(1 << 20))
    with tempfile.TemporaryDirectory(prefix="g18-") as folder:
        work = Path(folder)
        prepare(work, plan)
        cmd = [binary, "--disable-hot-restart", "--concurrency", "1",
               "-c", "lab.yaml", "-l", "error"]
        subprocess.run(cmd + ["--mode", "validate"], cwd=work, check=True,
                       stdout=subprocess.DEVNULL, timeout=10)
        proxy = subprocess.Popen(cmd, cwd=work, stdout=subprocess.DEVNULL)
        try:
            deadline = time.monotonic() + 5
            while True:
                if proxy.poll() is not None or time.monotonic() >= deadline:
                    raise RuntimeError("Envoy not ready")
                try:
                    # Only the SDK connects to the TLS listener. Query the
                    # private admin socket without warming any H2 connection.
                    with socket.socket(socket.AF_UNIX) as sock:
                        sock.settimeout(1)
                        sock.connect(str(work / "admin.sock"))
                        sock.sendall(b"GET /ready HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n")
                        with sock.makefile("rb") as reply:
                            if reply.readline(128).startswith(b"HTTP/1.1 200 "):
                                break
                except (FileNotFoundError, ConnectionRefusedError):
                    pass
                time.sleep(0.01)
            # The unchanged SDK worker writes its ready barrier and report
            # directly to G16. Only the destination and trust anchor changed.
            worker = subprocess.Popen(["g18-bench", "-role=load"], stdin=subprocess.PIPE)
            try:
                worker.stdin.write(json.dumps(plan).encode() + b"\n")
                worker.stdin.flush()
                worker.stdin.write(sys.stdin.buffer.readline(16))
                worker.stdin.close()
                p = plan["Plan"]
                timeout = (p["Warmup"] + p["Requests"]) / p["Rate"] + 105
                signal.alarm(int(timeout) + 5)
                if worker.wait(timeout=timeout) or proxy.poll() is not None:
                    raise RuntimeError("D worker or proxy exited")
            finally:
                stop(worker)
        finally:
            stop(proxy)


def interrupt(*_):
    raise InterruptedError()


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, interrupt)
    signal.signal(signal.SIGALRM, interrupt)
    signal.alarm(45)
    try:
        run()
    except Exception as error:
        sys.exit("D load runner failed: " + type(error).__name__)
