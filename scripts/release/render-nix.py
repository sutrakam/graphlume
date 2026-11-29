#!/usr/bin/env python3
"""Write packaging/nix/sources.json for one release from its SHA256SUMS.

    python3 -I scripts/release/render-nix.py v1.1.0 dist/SHA256SUMS > packaging/nix/sources.json

flake.nix reads it: one URL and one SRI hash per Nix system. The file is
committed with the release, so `nix run github:...` installs that release.
It refuses a missing checksum rather than write an entry that cannot be
verified.
"""
import base64
import json
import sys

REPO = "https://github.com/satyendrakumarsingh/graphlume"
SYSTEMS = {
    "aarch64-darwin": "darwin_arm64",
    "x86_64-darwin": "darwin_amd64",
    "x86_64-linux": "linux_amd64",
    "aarch64-linux": "linux_arm64",
}


def main():
    if len(sys.argv) != 3:
        sys.exit("usage: render-nix.py <tag> <SHA256SUMS>")
    tag, sums_path = sys.argv[1], sys.argv[2]
    ver = tag[1:] if tag.startswith("v") else tag
    sums = {}
    with open(sums_path) as f:
        for line in f:
            parts = line.split()
            if len(parts) == 2:
                sums[parts[1].lstrip("*")] = parts[0]
    out = {"version": ver, "platforms": {}}
    for system, plat in SYSTEMS.items():
        name = "graphlume_v%s_%s.tar.gz" % (ver, plat)
        if name not in sums:
            sys.exit("render-nix: no checksum for %s in %s" % (name, sums_path))
        sri = "sha256-" + base64.b64encode(bytes.fromhex(sums[name])).decode()
        out["platforms"][system] = {"url": "%s/releases/download/v%s/%s" % (REPO, ver, name), "hash": sri}
    json.dump(out, sys.stdout, indent=2, sort_keys=True)
    sys.stdout.write("\n")


if __name__ == "__main__":
    main()
