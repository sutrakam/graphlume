"""check_site.py must fail a broken site (prove the check can fail)."""
import os
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import check_site  # noqa: E402


class CheckSiteFails(unittest.TestCase):
    def test_a_broken_site_is_reported(self):
        with tempfile.TemporaryDirectory() as d:
            with open(os.path.join(d, "index.html"), "w", encoding="utf-8") as f:
                f.write('<html><head><title>Wrong</title>'
                        '<script type="application/ld+json">{not json</script>'
                        '<script type="application/ld+json">{"@context":"https://schema.org",'
                        '"@type":"SoftwareApplication","name":"x","aggregateRating":{}}</script>'
                        '</head><body></body></html>')
            problems, _ = check_site.check(d)
            text = "\n".join(problems)
            for want in ("not valid JSON", "aggregateRating", "has no description", "title",
                         "robots.txt", "llms.txt", "og.png", "FAQPage", "Organization"):
                self.assertIn(want, text)

    def test_an_unbuilt_site_is_reported(self):
        with tempfile.TemporaryDirectory() as d:
            problems, _ = check_site.check(d)
            self.assertEqual(len(problems), 1)
            self.assertIn("no index.html", problems[0])

    def test_require_site_url(self):
        with tempfile.TemporaryDirectory() as d:
            with open(os.path.join(d, "index.html"), "w", encoding="utf-8") as f:
                f.write("<html><head><title>x</title></head></html>")
            problems, _ = check_site.check(d, require_site_url=True)
            self.assertTrue(any("without an address" in p for p in problems))


if __name__ == "__main__":
    unittest.main()
