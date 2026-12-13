"""Build the ARM64 release. No source files or local configuration enter the archive."""
import argparse
import hashlib
import os
from pathlib import Path
import re
import subprocess
import tempfile
import zipfile

from release import asset_version, verify_files

ROOT = Path(__file__).resolve().parents[1]
PKG = "github.com/CodeMarker0/water_delivery/backend/internal/api"


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("revision")
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    if not re.fullmatch("[a-f0-9]{40}", args.revision):
        parser.error("expected the full git commit SHA")
    assets = ROOT / "miniprogram" / "assets"
    files = {p.relative_to(assets.parent).as_posix(): p.read_bytes()
             for folder in ("products", "covers")
             for p in sorted((assets / folder).glob("*.jpg")) if not p.is_symlink()}
    version = asset_version(files)
    with tempfile.TemporaryDirectory() as tmp:
        binary = Path(tmp) / "water"
        flags = f"-s -w -X {PKG}.Revision={args.revision} -X {PKG}.AssetVersion={version}"
        subprocess.run(["go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false",
                        "-ldflags", flags, "-o", binary, "./backend"],
                       check=True, cwd=ROOT, env=dict(os.environ, GOOS="linux",
                                                      GOARCH="arm64", CGO_ENABLED="0"))
        files["water"] = binary.read_bytes()
    verify_files(files)
    with zipfile.ZipFile(args.output, "w", zipfile.ZIP_DEFLATED, compresslevel=5) as archive:
        for name, body in files.items():
            archive.writestr(name, body)
    print(hashlib.sha256(args.output.read_bytes()).hexdigest(), args.output.name)


if __name__ == "__main__":
    main()
