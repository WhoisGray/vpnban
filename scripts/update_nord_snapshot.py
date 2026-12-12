#!/usr/bin/env python3
"""Download the complete NordVPN server catalog for the offline mirror."""

import json
import os
import tempfile
import urllib.request
from datetime import datetime, timezone


API = "https://api.nordvpn.com/v1/servers?limit=1000&offset={}"
DEST = "data/nord-servers.json"
PAGE_SIZE = 1000


def fetch_page(offset):
    request = urllib.request.Request(
        API.format(offset),
        headers={"Accept": "application/json", "User-Agent": "vpnban-snapshot/1"},
    )
    with urllib.request.urlopen(request, timeout=45) as response:
        data = json.load(response)
    if not isinstance(data, list):
        raise ValueError(f"NordVPN returned a non-list page at offset {offset}")
    return data


def main():
    event = os.environ.get("GITHUB_EVENT_NAME", "workflow_dispatch")
    if event == "schedule":
        day_number = datetime.now(timezone.utc).date().toordinal()
        if day_number % 2:
            print("Scheduled snapshot refresh runs every other UTC day; skipping today")
            return

    servers = []
    offset = 0
    while True:
        page = fetch_page(offset)
        servers.extend(page)
        print(f"Fetched {len(page)} servers at offset {offset}")
        if len(page) < PAGE_SIZE:
            break
        offset += PAGE_SIZE

    if not servers:
        raise RuntimeError("NordVPN returned an empty server catalog")

    os.makedirs(os.path.dirname(DEST), exist_ok=True)
    fd, temp_path = tempfile.mkstemp(dir=os.path.dirname(DEST), prefix="nord-servers-")
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as output:
            json.dump(servers, output, ensure_ascii=False, separators=(",", ":"))
            output.write("\n")
        os.replace(temp_path, DEST)
    finally:
        if os.path.exists(temp_path):
            os.unlink(temp_path)
    print(f"Saved {len(servers)} NordVPN servers to {DEST}")


if __name__ == "__main__":
    main()
