#!/usr/bin/env python3
"""check_site.py: checks a built GraphLume docs site.

    python3 -I scripts/docs-site/check_site.py site [--require-site-url]

Run after `mkdocs build --strict`. It fails, listing every problem, when:
- a JSON-LD block is not valid JSON or lacks a required key;
- any page carries aggregateRating;
- the home page's title or description differs from
  docs/growth/messaging.md or goes over its limit;
- a page description is longer than 160 characters;
- the FAQ has no FAQPage;
- robots.txt, llms.txt, llms-full.txt or the 1200x630 social card is
  missing or wrong.
When the site has an address (a canonical link on the home page), it also
checks the sitemap and the absolute og:image. --require-site-url fails a
site built without an address; the deploy job uses it.
"""
from __future__ import annotations

import argparse
import html.parser
import json
import os
import re
import struct
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import hooks  # noqa: E402

REQUIRED = {
    "SoftwareApplication": ("name", "description", "applicationCategory", "operatingSystem",
                            "license", "offers", "codeRepository"),
    "Organization": ("name", "url"),
    "WebSite": ("name", "publisher"),
    "FAQPage": ("mainEntity",),
    "BreadcrumbList": ("itemListElement",),
}


class Head(html.parser.HTMLParser):
    def __init__(self):
        super().__init__(convert_charrefs=True)
        self.title, self.meta, self.links, self.jsonld = None, {}, {}, []
        self._in, self._buf = None, []

    def handle_starttag(self, tag, attrs):
        a = dict(attrs)
        if tag == "title":
            self._in, self._buf = "title", []
        elif tag == "script" and a.get("type") == "application/ld+json":
            self._in, self._buf = "ld", []
        elif tag == "meta" and (a.get("name") or a.get("property")):
            self.meta[a.get("name") or a.get("property")] = a.get("content") or ""
        elif tag == "link" and a.get("rel"):
            self.links[a["rel"]] = a.get("href") or ""

    def handle_data(self, data):
        if self._in:
            self._buf.append(data)

    def handle_endtag(self, tag):
        if tag == "title" and self._in == "title":
            self.title = "".join(self._buf).strip()
            self._in = None
        elif tag == "script" and self._in == "ld":
            self.jsonld.append("".join(self._buf))
            self._in = None


def parse(path):
    p = Head()
    with open(path, encoding="utf-8") as f:
        p.feed(f.read())
    return p


def nodes(doc):
    return doc.get("@graph", [doc]) if isinstance(doc, dict) else []


def types(node):
    t = node.get("@type")
    return t if isinstance(t, list) else [t]


def read(path):
    try:
        with open(path, encoding="utf-8") as f:
            return f.read()
    except OSError:
        return None


def check(site_dir, require_site_url=False):
    """Returns (problems, pages checked)."""
    home_path = os.path.join(site_dir, "index.html")
    if not os.path.isfile(home_path):
        return ["%s: no index.html; build the site first" % site_dir], 0
    seo = {k: hooks.plain(v) for k, v in hooks.messaging_strings(
        read(os.path.join(hooks.REPO_ROOT, "docs", "growth", "messaging.md")) or "").items()}
    problems = []
    home = parse(home_path)
    site_url = home.links.get("canonical", "")
    if require_site_url and not site_url:
        problems.append("the site was built without an address: set GRAPHLUME_SITE_URL")

    pages = sorted(os.path.join(dp, n) for dp, _, ns in os.walk(site_dir) for n in ns if n.endswith(".html"))
    found = {}
    for path in pages:
        rel = os.path.relpath(path, site_dir).replace(os.sep, "/")
        head = parse(path)
        if len(head.meta.get("description", "")) > hooks.DESCRIPTION_LIMIT:
            problems.append("%s: meta description is longer than %d characters" % (rel, hooks.DESCRIPTION_LIMIT))
        kinds = found.setdefault(rel, {})
        for raw in head.jsonld:
            if "aggregateRating" in raw:
                problems.append("%s: JSON-LD carries aggregateRating; there is no rating data" % rel)
            try:
                doc = json.loads(raw)
            except ValueError as e:
                problems.append("%s: a JSON-LD block is not valid JSON: %s" % (rel, e))
                continue
            if doc.get("@context") != "https://schema.org":
                problems.append("%s: a JSON-LD block has no https://schema.org @context" % rel)
            for node in nodes(doc):
                for t in types(node):
                    kinds[t] = node
                    for key in REQUIRED.get(t, ()):
                        if key not in node:
                            problems.append("%s: %s JSON-LD has no %s" % (rel, t, key))

    if home.title != seo.get("site-title") or len(home.title or "") > hooks.TITLE_LIMIT:
        problems.append("index.html: home page title %r is not messaging.md's site-title" % home.title)
    if home.meta.get("description") != seo.get("site-description"):
        problems.append("index.html: meta description is not messaging.md's site-description")
    home_kinds = found.get("index.html", {})
    for t in ("SoftwareApplication", "Organization", "WebSite"):
        if t not in home_kinds:
            problems.append("index.html: no %s JSON-LD" % t)
    app = home_kinds.get("SoftwareApplication")
    if app:
        if app.get("description") != seo.get("short"):
            problems.append("index.html: SoftwareApplication description is not messaging.md's short string")
        if (app.get("offers") or {}).get("price") != "0":
            problems.append("index.html: SoftwareApplication offers.price is not \"0\"")
        if app.get("codeRepository") != hooks.REPO_URL:
            problems.append("index.html: codeRepository is not %s" % hooks.REPO_URL)
        if "apache.org/licenses/LICENSE-2.0" not in str(app.get("license")):
            problems.append("index.html: license is not Apache-2.0")

    faq = found.get("FAQ/index.html", {}).get("FAQPage")
    if not faq:
        problems.append("FAQ/index.html: no FAQPage JSON-LD")
    else:
        questions = faq.get("mainEntity") or []
        if len(questions) < 10:
            problems.append("FAQ/index.html: FAQPage has %d questions; the FAQ has more" % len(questions))
        for q in questions:
            if not str(q.get("name", "")).endswith("?") or not (q.get("acceptedAnswer") or {}).get("text"):
                problems.append("FAQ/index.html: a FAQPage question has no name or answer: %r" % q.get("name"))

    if read(os.path.join(site_dir, "robots.txt")) != hooks.robots_txt(site_url):
        problems.append("robots.txt is missing or differs from hooks.robots_txt")
    if read(os.path.join(site_dir, "llms.txt")) != read(os.path.join(hooks.REPO_ROOT, "llms.txt")):
        problems.append("llms.txt is missing from the site root or differs from the repository's")
    if not (read(os.path.join(site_dir, "llms-full.txt")) or "").startswith("# GraphLume: complete reference"):
        problems.append("llms-full.txt is missing from the site root or was not generated")
    try:
        with open(os.path.join(site_dir, "assets", "og.png"), "rb") as f:
            png = f.read(24)
        if png[:8] != b"\x89PNG\r\n\x1a\n" or struct.unpack(">II", png[16:24]) != (1200, 630):
            problems.append("assets/og.png is not a 1200x630 PNG")
    except OSError:
        problems.append("assets/og.png is missing")

    if site_url:
        if home.meta.get("og:image") != site_url + "assets/og.png":
            problems.append("index.html: og:image is not %sassets/og.png" % site_url)
        locs = re.findall(r"<loc>([^<]+)</loc>", read(os.path.join(site_dir, "sitemap.xml")) or "")
        want = len([p for p in pages if not p.endswith("404.html")])
        if len(locs) != want:
            problems.append("sitemap.xml lists %d pages; the site has %d" % (len(locs), want))
        for loc in locs:
            if not loc.startswith(site_url) or loc.endswith(".txt"):
                problems.append("sitemap.xml: %s is not a page of %s" % (loc, site_url))
    return problems, len(pages)


def main():
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("site")
    ap.add_argument("--require-site-url", action="store_true")
    a = ap.parse_args()
    problems, n = check(a.site, a.require_site_url)
    for p in problems:
        print("check_site: " + p, file=sys.stderr)
    if problems:
        return 1
    print("check_site: %s passed (%d pages)" % (a.site, n))
    return 0


if __name__ == "__main__":
    sys.exit(main())
