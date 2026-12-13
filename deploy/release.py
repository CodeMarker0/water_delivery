#!/usr/bin/python3 -I
"""Forced SSH command. Accept a single bounded release on stdin, never a shell."""
import fcntl
import hashlib
import io
import json
import os
from pathlib import Path
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import urllib.request
import zipfile

ROOT = Path("/srv/water-delivery/app")
MAX_ZIP = 32 * 1024 * 1024
MAX_SIZE = 64 * 1024 * 1024
ASSET = re.compile(r"assets/(products|covers)/[a-z0-9][a-z0-9-]{0,63}\.jpg")
COMMAND = re.compile(r"publish ([0-9a-f]{40}) ([0-9a-f]{64})")


def asset_version(files):
    digest = hashlib.sha256()
    for name in sorted(files):
        if name != "water":
            digest.update(name.encode("ascii") + b"\0" + hashlib.sha256(files[name]).digest())
    return digest.hexdigest()[:32]


def verify_files(files):
    if not {"water", "assets/products/island.jpg", "assets/covers/island.jpg"} <= files.keys():
        raise ValueError("incomplete release")
    for name, body in files.items():
        if name == "water":
            if body[:6] != b"\x7fELF\x02\x01" or body[18:20] != b"\xb7\x00":
                raise ValueError("expected an ARM64 executable")
        elif not ASSET.fullmatch(name) or not body.startswith(b"\xff\xd8\xff"):
            raise ValueError("unexpected image")


def unpack(data, expected):
    if len(data) > MAX_ZIP or hashlib.sha256(data).hexdigest() != expected:
        raise ValueError("invalid archive size or checksum")
    files = {}
    with zipfile.ZipFile(io.BytesIO(data)) as archive:
        entries = archive.infolist()
        if len(entries) > 128 or sum(e.file_size for e in entries) > MAX_SIZE:
            raise ValueError("excessive archive contents")
        for entry in entries:
            name = entry.filename
            if name in files or not (name == "water" or ASSET.fullmatch(name)):
                raise ValueError("unexpected filename")
            if entry.compress_type != zipfile.ZIP_DEFLATED:
                raise ValueError("unexpected compression")
            # Never use archive paths as extraction targets or restore uploaded modes.
            files[name] = archive.read(entry)
    verify_files(files)
    return files


def activate(link, target):
    pending = link.with_name(".switch")
    pending.unlink(missing_ok=True)
    pending.symlink_to(target)
    os.replace(pending, link)


def restart(revision, version):
    subprocess.run(["/usr/bin/sudo", "-n", "/usr/bin/systemctl", "restart",
                    "water-delivery.service"], check=True, timeout=45)
    for _ in range(30):
        try:
            with urllib.request.urlopen("http://127.0.0.1:9128/healthz", timeout=2) as response:
                health = json.load(response)
            if health.get("status") != "ok" or health.get("revision") != revision:
                raise ValueError("unexpected revision")
            with urllib.request.urlopen("http://127.0.0.1:9128/api/v1/catalog", timeout=2) as response:
                catalog = json.load(response)
            if catalog.get("assetVersion") == version and "products" in catalog:
                return
        except (OSError, ValueError):
            pass
        time.sleep(0.5)
    raise RuntimeError("health check failed")


def deploy(revision, files):
    releases = ROOT / "releases"
    assets = ROOT / "assets"
    current = ROOT / "current"
    version = asset_version(files)
    previous = current.resolve(strict=True) if current.is_symlink() else None
    with tempfile.TemporaryDirectory(dir=ROOT) as stage:
        work = Path(stage)
        for name, body in files.items():
            target = work / name
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(body)
        (work / "water").chmod(0o755)
        (work / "asset-version").write_text(version)
        if not (assets / version).exists():
            (work / "assets").rename(assets / version)
        else:
            shutil.rmtree(work / "assets")
        release = releases / f"{revision}-{time.time_ns()}"
        work.chmod(0o755)
        work.rename(release)
    activate(current, release)
    try:
        restart(revision, version)
    except Exception:
        if previous:
            activate(current, previous)
            restart(previous.name[:40], (previous / "asset-version").read_text())
            print("Restored previous release", file=sys.stderr)
        else:
            current.unlink(missing_ok=True)
        raise
    # Only prune releases installed by this script. Image URLs outlive binaries.
    versions = sorted((p for p in releases.iterdir()
                       if re.fullmatch(r"[0-9a-f]{40}-[0-9]+", p.name) and not p.is_symlink()),
                      key=lambda p: int(p.name[41:]), reverse=True)
    keep = {p for p in (previous, release) if p is not None}
    for old in versions:
        if len(keep) < 5:
            keep.add(old)
        elif old not in keep:
            shutil.rmtree(old)
    print(f"Active {revision}, assets {version}")


def main():
    match = COMMAND.fullmatch(os.environ.get("SSH_ORIGINAL_COMMAND", ""))
    if not match:
        sys.exit("Only water delivery releases are accepted")
    os.umask(0o022)
    revision, checksum = match.groups()
    with (ROOT / ".publish.lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        signal.alarm(120)
        files = unpack(sys.stdin.buffer.read(MAX_ZIP + 1), checksum)
        signal.alarm(0)
        # Finish activation or rollback even if the SSH client disconnects.
        signal.signal(signal.SIGHUP, signal.SIG_IGN)
        deploy(revision, files)


if __name__ == "__main__":
    main()
