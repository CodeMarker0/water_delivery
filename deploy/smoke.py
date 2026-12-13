"""Verify the release from outside the origin, without any private credentials."""
import hashlib
import json
from pathlib import Path
import re
import sys
import time
import urllib.error
import urllib.request

ORIGIN = "https://water.byterunning.cn"


def get(path, status=200):
    request = urllib.request.Request(ORIGIN + path, headers={
        "User-Agent": "WaterDelivery-ReleaseCheck/1.0 (+https://github.com/CodeMarker0/water_delivery)",
        "Accept": "image/jpeg" if path.startswith("/assets/") else
                  "text/html" if path.startswith("/merchant/") else "application/json",
    })
    try:
        response = urllib.request.urlopen(request, timeout=10)
    except urllib.error.HTTPError as e:
        response = e
    with response:
        if response.status != status or response.url != ORIGIN + path:
            raise ValueError(f"{path}: unexpected status or redirect ({response.status})")
        if not path.startswith("/assets/") and "no-store" not in response.headers.get("Cache-Control", ""):
            raise ValueError(f"{path}: cache policy missing")
        return response.read(), response.headers


def check(revision):
    health = json.loads(get("/healthz")[0])
    if health.get("revision") != revision or health.get("status") != "ok":
        raise ValueError("running revision does not match tag")
    data = json.loads(get("/api/v1/catalog")[0])
    version = data["assetVersion"]
    if not re.fullmatch("[a-f0-9]{32}", version) or not isinstance(data["orderingEnabled"], bool):
        raise ValueError("invalid catalog metadata")
    get("/merchant/")
    get("/api/v1/merchant/orders", 401)
    if not data["orderingEnabled"]:
        get("/api/v1/orders", 503)
    images = Path(__file__).resolve().parents[1] / "miniprogram" / "assets"
    for path in ("covers/island.jpg", "products/island.jpg"):
        body, headers = get(f"/assets/{version}/{path}")
        if headers.get("X-Water-Assets") != "nginx" or "immutable" not in headers.get("Cache-Control", ""):
            raise ValueError("asset route or cache policy missing")
        if hashlib.sha256(body).digest() != hashlib.sha256((images / path).read_bytes()).digest():
            raise ValueError("image mismatch")
    print(f"Verified {revision}, {len(data['products'])} products, ordering enabled: {data['orderingEnabled']}")


if __name__ == "__main__":
    for attempt in range(5):
        try:
            check(sys.argv[1])
            break
        except (OSError, ValueError, KeyError) as error:
            if attempt == 4:
                raise
            print(f"Waiting for public service ({error})")
            time.sleep(5)
