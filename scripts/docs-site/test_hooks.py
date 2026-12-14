"""Tests for hooks.py's pure functions. They need no MkDocs:

    python3 -m unittest discover -s scripts/docs-site -p 'test_*.py' -v
"""
import json
import os
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import hooks  # noqa: E402

REPO = "https://github.com/sutrakam/graphlume"


def files_in(*paths):
    def in_repo(p):
        if p in paths:
            return "file"
        if any(x.startswith(p + "/") for x in paths):
            return "dir"
        return None
    return in_repo


class MessagingStrings(unittest.TestCase):
    def test_the_site_strings_exist_and_fit(self):
        with open(os.path.join(hooks.REPO_ROOT, "docs", "growth", "messaging.md"), encoding="utf-8") as f:
            strings = hooks.messaging_strings(f.read())
        seo = {k: hooks.plain(strings.get(k, "")) for k in hooks.SEO_KEYS}
        self.assertEqual(hooks.check_seo(seo), [])
        self.assertEqual(seo["name"], "GraphLume")

    def test_check_seo_reports_a_long_title(self):
        seo = {k: "x" for k in hooks.SEO_KEYS}
        seo["site-title"] = "x" * 61
        self.assertTrue(any("site-title" in p for p in hooks.check_seo(seo)))


class RewriteLinks(unittest.TestCase):
    def test_a_file_outside_docs_goes_to_github(self):
        got = hooks.rewrite_links("[B](../BENCHMARKS.md#at-a-glance)", "FAQ.md",
                                  lambda r: False, files_in("BENCHMARKS.md"), REPO)
        self.assertEqual(got, "[B](%s/blob/main/BENCHMARKS.md#at-a-glance)" % REPO)

    def test_a_site_page_is_left_alone(self):
        got = hooks.rewrite_links("[C](confidence.md#exact)", "FAQ.md",
                                  lambda r: r == "confidence.md", files_in("docs/confidence.md"), REPO)
        self.assertEqual(got, "[C](confidence.md#exact)")

    def test_a_page_the_site_excludes_goes_to_github(self):
        got = hooks.rewrite_links("[D](development.md#engineering-rules)", "architecture.md",
                                  lambda r: False, files_in("docs/development.md"), REPO)
        self.assertEqual(got, "[D](%s/blob/main/docs/development.md#engineering-rules)" % REPO)

    def test_a_directory_uses_tree(self):
        got = hooks.rewrite_links("[E](../../editors/vscode)", "guides/editor-extension.md",
                                  lambda r: False, files_in("editors/vscode/package.json"), REPO)
        self.assertEqual(got, "[E](%s/tree/main/editors/vscode)" % REPO)

    def test_a_dead_link_is_left_for_the_strict_build(self):
        got = hooks.rewrite_links("[F](nowhere.md)", "FAQ.md", lambda r: False, files_in(), REPO)
        self.assertEqual(got, "[F](nowhere.md)")

    def test_fenced_code_is_not_touched(self):
        md = "```\n[B](../BENCHMARKS.md)\n```\n"
        got = hooks.rewrite_links(md, "FAQ.md", lambda r: False, files_in("BENCHMARKS.md"), REPO)
        self.assertEqual(got, md)

    def test_external_and_anchor_links_are_left_alone(self):
        md = "[a](https://x.org/y.md) [b](#here) [c](mailto:a@b.c)"
        self.assertEqual(hooks.rewrite_links(md, "FAQ.md", lambda r: False, files_in(), REPO), md)


class Slug(unittest.TestCase):
    def test_a_slug_follows_github(self):
        self.assertEqual(hooks.github_slug("rename <old> <new>"), "rename-old-new")
        self.assertEqual(hooks.github_slug("Path A -- wire it in"), "path-a----wire-it-in")
        self.assertEqual(hooks.github_slug("What does `exact` mean?"), "what-does-exact-mean")


class FAQ(unittest.TestCase):
    def test_questions_and_answers_are_extracted(self):
        page = ('<h1 id="faq">FAQ</h1><p>Intro.</p><hr>'
                '<h2 id="a">Is GraphLume a code knowledge graph?<a class="headerlink" href="#a">&para;</a></h2>'
                '<p>Yes: <code>exact</code> &amp; graded.</p>'
                '<h2 id="b">Where next<a class="headerlink" href="#b">&para;</a></h2><p>Docs.</p>')
        got = hooks.faq_entities(page)
        self.assertEqual(len(got), 1)
        self.assertEqual(got[0]["name"], "Is GraphLume a code knowledge graph?")
        self.assertEqual(got[0]["acceptedAnswer"]["text"], "Yes: exact & graded.")


class JSONLD(unittest.TestCase):
    seo = {"name": "GraphLume", "short": "S", "definition": "D", "site-title": "T", "site-description": "W"}

    def test_home_without_an_address_has_no_urls(self):
        doc = hooks.jsonld_home(self.seo, "")
        kinds = {}
        for n in doc["@graph"]:
            for t in (n["@type"] if isinstance(n["@type"], list) else [n["@type"]]):
                kinds[t] = n
        app = kinds["SoftwareApplication"]
        self.assertEqual(app["offers"]["price"], "0")
        self.assertEqual(app["codeRepository"], REPO)
        self.assertIn("apache.org/licenses/LICENSE-2.0", app["license"])
        self.assertNotIn("url", app)
        self.assertNotIn("aggregateRating", json.dumps(doc))
        self.assertEqual(kinds["Organization"]["name"], "Sutrakam")
        self.assertIn("WebSite", kinds)

    def test_home_with_an_address_has_urls(self):
        doc = hooks.jsonld_home(self.seo, "https://docs.example/")
        app = [n for n in doc["@graph"] if "SoftwareApplication" in n["@type"]][0]
        self.assertEqual(app["url"], "https://docs.example/")
        self.assertEqual(app["image"], "https://docs.example/assets/og.png")

    def test_script_json_cannot_close_the_script_tag(self):
        self.assertNotIn("</", hooks.script_json({"a": "</script>"}))
        self.assertEqual(json.loads(hooks.script_json({"a": "</script>"}))["a"], "</script>")


class Robots(unittest.TestCase):
    def test_every_ai_crawler_is_allowed_and_the_sitemap_needs_an_address(self):
        text = hooks.robots_txt("")
        for bot in ("*", "GPTBot", "ClaudeBot", "PerplexityBot", "Google-Extended", "CCBot"):
            self.assertIn("User-agent: %s\nAllow: /" % bot, text)
        self.assertNotIn("Sitemap:", text)
        self.assertIn("Sitemap: https://docs.example/sitemap.xml", hooks.robots_txt("https://docs.example/"))


if __name__ == "__main__":
    unittest.main()
