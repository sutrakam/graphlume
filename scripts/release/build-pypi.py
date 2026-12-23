#!/usr/bin/env python3
"""Build the PyPI wheels from the release archives.

    python3 -I scripts/release/build-pypi.py <version> <dist-dir> <out-dir>

Each wheel holds one platform's release binary as a script, so `pipx install
graphlume`, `uv tool install graphlume` and `uvx graphlume` put the same
binary on PATH that the GitHub release ships, byte for byte. Nothing is
compiled and nothing runs at install time: there is no Python code in the
package at all. The platform tag in each wheel's name makes pip choose the one
the machine can run:

    graphlume_<tag>_darwin_arm64.tar.xz -> macosx_12_0_arm64
    graphlume_<tag>_darwin_amd64.tar.xz -> macosx_12_0_x86_64
    graphlume_<tag>_linux_amd64.tar.xz  -> manylinux_2_17_x86_64 (+ musllinux)
    graphlume_<tag>_linux_arm64.tar.xz  -> manylinux_2_17_aarch64 (+ musllinux)
    graphlume_<tag>_windows_amd64.zip   -> win_amd64
    graphlume_<tag>_windows_arm64.zip   -> win_arm64

The Linux binaries are static (CGO off), so one wheel serves glibc and musl.
macOS 12 is the oldest the Go release used to build them runs on.

<version> is the release tag, with or without the leading "v". Standard
library only.
"""

import base64
import hashlib
import io
import os
import sys
import tarfile
import zipfile

NAME = "graphlume"
SUMMARY = "Compiler-proven code intelligence for AI coding agents: callers, blast radius and tests over MCP, each with file:line evidence and a confidence level. Local, one Go binary."
KEYWORDS = "code-intelligence,scip,mcp-server,mcp,model-context-protocol,claude-code,codex,cursor,coding-agents,ai-coding,knowledge-graph,code-graph,call-graph,impact-analysis,static-analysis,tree-sitter,context-engineering,local-first,developer-tools,antigravity"
HOMEPAGE = "https://github.com/sutrakam/graphlume"

PLATFORMS = [
    ("darwin_arm64", "tar.xz", "graphlume", "macosx_12_0_arm64"),
    ("darwin_amd64", "tar.xz", "graphlume", "macosx_12_0_x86_64"),
    ("linux_amd64", "tar.xz", "graphlume",
     "manylinux_2_17_x86_64.manylinux2014_x86_64.musllinux_1_1_x86_64"),
    ("linux_arm64", "tar.xz", "graphlume",
     "manylinux_2_17_aarch64.manylinux2014_aarch64.musllinux_1_1_aarch64"),
    ("windows_amd64", "zip", "graphlume.exe", "win_amd64"),
    ("windows_arm64", "zip", "graphlume.exe", "win_arm64"),
]


def die(msg):
    sys.stderr.write("build-pypi: " + msg + "\n")
    sys.exit(1)


def read_member(archive, fmt, member):
    if fmt == "zip":
        with zipfile.ZipFile(archive) as z:
            return z.read(member)
    with tarfile.open(archive, "r:xz") as t:
        f = t.extractfile(member)
        if f is None:
            die("%s has no file %s" % (archive, member))
        return f.read()


def record_hash(data):
    digest = hashlib.sha256(data).digest()
    return "sha256=" + base64.urlsafe_b64encode(digest).rstrip(b"=").decode()


def metadata(version, readme):
    lines = [
        "Metadata-Version: 2.1",
        "Name: " + NAME,
        "Version: " + version,
        "Summary: " + SUMMARY,
        "Keywords: " + KEYWORDS,
        "Home-page: " + HOMEPAGE,
        "License: Apache-2.0",
        "Project-URL: Source, " + HOMEPAGE,
        "Project-URL: Changelog, " + HOMEPAGE + "/blob/main/CHANGELOG.md",
        "Requires-Python: >=3.8",
        "Classifier: License :: OSI Approved :: Apache Software License",
        "Classifier: Environment :: Console",
        "Classifier: Topic :: Software Development",
        "Description-Content-Type: text/markdown",
        "",
        readme,
    ]
    return "\n".join(lines)


def build(version, src_tag, dist, out, plat, fmt, member, tag):
    archive = os.path.join(dist, "%s_%s_%s.%s" % (NAME, src_tag, plat, fmt))
    if not os.path.isfile(archive):
        die("missing %s" % archive)
    binary = read_member(archive, fmt, member)
    readme = read_member(archive, fmt, "README.md").decode("utf-8", "replace")
    license_text = read_member(archive, fmt, "LICENSE")

    data_dir = "%s-%s.data" % (NAME, version)
    info_dir = "%s-%s.dist-info" % (NAME, version)
    wheel_meta = "\n".join([
        "Wheel-Version: 1.0",
        "Generator: graphlume build-pypi.py",
        "Root-Is-Purelib: false",
    ] + ["Tag: py3-none-" + t for t in tag.split(".")]) + "\n"

    files = [
        (data_dir + "/scripts/" + member, binary, 0o755),
        (info_dir + "/METADATA", metadata(version, readme).encode(), 0o644),
        (info_dir + "/WHEEL", wheel_meta.encode(), 0o644),
        (info_dir + "/licenses/LICENSE", license_text, 0o644),
    ]
    record = "".join("%s,%s,%d\n" % (n, record_hash(d), len(d)) for n, d, _ in files)
    record += info_dir + "/RECORD,,\n"
    files.append((info_dir + "/RECORD", record.encode(), 0o644))

    name = "%s-%s-py3-none-%s.whl" % (NAME, version, tag)
    path = os.path.join(out, name)
    with zipfile.ZipFile(path, "w", zipfile.ZIP_DEFLATED) as z:
        for n, d, mode in files:
            zi = zipfile.ZipInfo(n, date_time=(2026, 1, 1, 0, 0, 0))
            zi.external_attr = (0o100000 | mode) << 16
            zi.compress_type = zipfile.ZIP_DEFLATED
            z.writestr(zi, d)
    return name


def main():
    if len(sys.argv) != 4:
        die("usage: build-pypi.py <version> <dist-dir> <out-dir>")
    tag, dist, out = sys.argv[1], sys.argv[2], sys.argv[3]
    version = tag[1:] if tag.startswith("v") else tag
    src_tag = "v" + version
    os.makedirs(out, exist_ok=True)
    built = [build(version, src_tag, dist, out, *p) for p in PLATFORMS]
    with open(os.path.join(out, "PYPI_PACKAGES"), "w") as f:
        f.write("\n".join(built) + "\n")
    for b in built:
        print(b)


if __name__ == "__main__":
    main()
