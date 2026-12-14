"""MkDocs hooks for the GraphLume docs site (mkdocs.yml `hooks:`).

on_config        reads the site title and description from
                 docs/growth/messaging.md, the one source for public strings.
on_page_markdown rewrites relative links that leave the site (README.md,
                 BENCHMARKS.md, source files, pages the site excludes) to the
                 file on GitHub, so the same Markdown works in both places.
on_page_content  collects the FAQ's questions for FAQPage JSON-LD.
on_page_context  hands overrides/main.html its JSON-LD blocks and strings.
on_post_build    writes robots.txt, llms.txt and the generated llms-full.txt
                 at the site root.

The logic lives in pure functions, so test_hooks.py runs without MkDocs.
"""
from __future__ import annotations

import html
import json
import logging
import os
import posixpath
import re
import shutil
import subprocess

log = logging.getLogger("mkdocs.hooks.graphlume")

REPO_ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
REPO_URL = "https://github.com/sutrakam/graphlume"
ORG_URL = "https://github.com/sutrakam"
AI_CRAWLERS = ("GPTBot", "ClaudeBot", "PerplexityBot", "Google-Extended", "CCBot")
SEO_KEYS = ("name", "short", "definition", "site-title", "site-description")
TITLE_LIMIT = 60
DESCRIPTION_LIMIT = 160

_ROW = re.compile(r"^\| `([a-z0-9-]+)` \| [^|]* \| (.+) \|$")
_LINK = re.compile(r"(\]\()([^)\s]+)(\))")
_FENCE = re.compile(r"^\s*(```|~~~)")
_H2 = re.compile(r"<h2[^>]*>(.*?)</h2>", re.S)
_TAG = re.compile(r"<[^>]+>")

_seo = {}


def messaging_strings(text):
    """The Strings table of messaging.md: rows "| `key` | where | text |"."""
    out = {}
    for line in text.splitlines():
        m = _ROW.match(line)
        if m:
            out[m.group(1)] = m.group(2)
    return out


def plain(text):
    """A string for a meta tag: Markdown backticks dropped."""
    return text.replace("`", "")


def check_seo(seo):
    problems = ["docs/growth/messaging.md has no %r string" % k for k in SEO_KEYS if not seo.get(k)]
    if len(seo.get("site-title", "")) > TITLE_LIMIT:
        problems.append("site-title is longer than %d characters" % TITLE_LIMIT)
    if len(seo.get("site-description", "")) > DESCRIPTION_LIMIT:
        problems.append("site-description is longer than %d characters" % DESCRIPTION_LIMIT)
    return problems


def rewrite_links(markdown, src_uri, on_site, in_repo, repo_url):
    """Point relative links that leave the site at the file on GitHub.

    src_uri is the page's path under docs/. on_site(rel) says whether a path
    under docs/ is built into the site; in_repo(path) returns "file", "dir" or
    None for a repository-relative path. A link to nothing is left as it is,
    so the strict build reports it. Fenced code is not touched.
    """
    page_dir = posixpath.dirname("docs/" + src_uri)

    def repl(m):
        target = m.group(2)
        if "://" in target or target.startswith(("#", "mailto:", "/")):
            return m.group(0)
        path, sep, anchor = target.partition("#")
        if not path:
            return m.group(0)
        repo_path = posixpath.normpath(posixpath.join(page_dir, path))
        if repo_path.startswith("docs/") and on_site(repo_path[len("docs/"):]):
            return m.group(0)
        what = None if repo_path.startswith("../") else in_repo(repo_path)
        if what is None:
            return m.group(0)
        url = "%s/%s/main/%s" % (repo_url, "tree" if what == "dir" else "blob", repo_path)
        return m.group(1) + url + sep + anchor + m.group(3)

    out, fenced = [], False
    for line in markdown.splitlines(keepends=True):
        if _FENCE.match(line):
            fenced = not fenced
            out.append(line)
        elif fenced:
            out.append(line)
        else:
            out.append(_LINK.sub(repl, line))
    return "".join(out)


def _text(fragment):
    return " ".join(html.unescape(_TAG.sub(" ", fragment)).split()).replace(" .", ".").replace(" ,", ",")


def faq_entities(page_html):
    """FAQPage Question entities from a rendered page: each <h2> ending in a
    question mark, answered by the text up to the next <h2> or <hr>."""
    parts = _H2.split(page_html)
    out = []
    for i in range(1, len(parts), 2):
        question = _text(parts[i]).rstrip("¶").strip()
        body = parts[i + 1] if i + 1 < len(parts) else ""
        answer = _text(body.split("<hr", 1)[0])
        if question.endswith("?") and answer:
            out.append({"@type": "Question", "name": question,
                        "acceptedAnswer": {"@type": "Answer", "text": answer}})
    return out


def jsonld_home(seo, base):
    """Organization, WebSite and SoftwareApplication for the home page. URLs
    only when the site has an address (base); never a rating."""
    root = base or ORG_URL + "/"
    org_id = root + "#organization"
    org = {"@type": "Organization", "@id": org_id, "name": "Sutrakam", "url": ORG_URL}
    site = {"@type": "WebSite", "@id": root + "#website", "name": seo["name"],
            "description": seo["site-description"], "publisher": {"@id": org_id}}
    app = {"@type": ["SoftwareApplication", "SoftwareSourceCode"], "@id": root + "#software",
           "name": seo["name"], "description": seo["short"],
           "applicationCategory": "DeveloperApplication", "operatingSystem": "macOS, Linux, Windows",
           "license": "https://www.apache.org/licenses/LICENSE-2.0", "isAccessibleForFree": True,
           "offers": {"@type": "Offer", "price": "0", "priceCurrency": "USD"},
           "codeRepository": REPO_URL, "programmingLanguage": "Go",
           "author": {"@id": org_id}, "publisher": {"@id": org_id}}
    if base:
        site["url"] = base
        app["url"] = base
        app["image"] = base + "assets/og.png"
    return {"@context": "https://schema.org", "@graph": [org, site, app]}


def jsonld_faq(entities, page_url):
    doc = {"@context": "https://schema.org", "@type": "FAQPage", "mainEntity": entities}
    if page_url:
        doc["url"] = page_url
    return doc


def jsonld_breadcrumb(base, site_name, title, page_url):
    return {"@context": "https://schema.org", "@type": "BreadcrumbList", "itemListElement": [
        {"@type": "ListItem", "position": 1, "name": site_name, "item": base},
        {"@type": "ListItem", "position": 2, "name": title, "item": page_url}]}


def script_json(obj):
    """JSON for a <script> element: "</" escaped so it cannot end the element."""
    return json.dumps(obj, ensure_ascii=False, separators=(",", ":")).replace("</", "<\\/")


def robots_txt(site_url):
    lines = ["# Every crawler, AI crawlers included, may read every page.", "User-agent: *", "Allow: /", ""]
    for bot in AI_CRAWLERS:
        lines += ["User-agent: %s" % bot, "Allow: /", ""]
    if site_url:
        lines.append("Sitemap: %ssitemap.xml" % site_url)
    return "\n".join(lines).rstrip("\n") + "\n"


# MkDocs events.

def github_slug(text, sep="-"):
    """GitHub's heading anchor: lower case, punctuation dropped, each space a
    hyphen (runs are not collapsed, so "A -- B" gives "a----b" as on GitHub).
    pymdownx's slugify would strip a <tag>-looking word from a heading such as
    `rename <old> <new>`, which GitHub keeps."""
    text = re.sub(r"[^\w\- ]", "", text.strip().lower())
    return text.replace(" ", sep)


def on_config(config):
    from mkdocs.exceptions import PluginError
    config["mdx_configs"].setdefault("toc", {})["slugify"] = github_slug
    with open(os.path.join(REPO_ROOT, "docs", "growth", "messaging.md"), encoding="utf-8") as f:
        strings = messaging_strings(f.read())
    seo = {k: plain(strings.get(k, "")) for k in SEO_KEYS}
    problems = check_seo(seo)
    if problems:
        raise PluginError("; ".join(problems))
    _seo.clear()
    _seo.update(seo)
    config["site_description"] = seo["site-description"]
    return config


def on_page_markdown(markdown, page, config, files):
    def on_site(rel):
        f = files.get_file_from_path(rel)
        return f is not None and f.inclusion.is_included()

    def in_repo(p):
        full = os.path.join(REPO_ROOT, *p.split("/"))
        return "dir" if os.path.isdir(full) else "file" if os.path.isfile(full) else None

    return rewrite_links(markdown, page.file.src_uri, on_site, in_repo, REPO_URL)


def on_page_content(html_text, page, config, files):
    if page.file.src_uri == "FAQ.md":
        page.meta["graphlume_faq"] = faq_entities(html_text)
    return html_text


def on_page_context(context, page, config, nav):
    base = config.site_url or ""
    blocks = []
    if page.is_homepage:
        blocks.append(jsonld_home(_seo, base))
    elif base and page.canonical_url:
        blocks.append(jsonld_breadcrumb(base, _seo["name"], page.title, page.canonical_url))
    if page.meta.get("graphlume_faq"):
        blocks.append(jsonld_faq(page.meta["graphlume_faq"], page.canonical_url))
    context["graphlume_seo"] = dict(_seo)
    context["graphlume_jsonld"] = [script_json(b) for b in blocks]
    return context


def on_post_build(config):
    site_dir = config.site_dir
    with open(os.path.join(site_dir, "robots.txt"), "w", encoding="utf-8") as f:
        f.write(robots_txt(config.site_url or ""))
    shutil.copyfile(os.path.join(REPO_ROOT, "llms.txt"), os.path.join(site_dir, "llms.txt"))
    # The consolidated text is generated here, not committed to the public
    # tree; the sitemap lists pages only, so it stays out of it.
    subprocess.run(["sh", os.path.join(REPO_ROOT, "scripts", "gen-llms-full.sh"),
                    os.path.join(site_dir, "llms-full.txt")], cwd=REPO_ROOT, check=True)
