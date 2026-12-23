// Package static draws one portal view as a single self-contained file: an
// HTML page, or a bare SVG, that a reader can attach to a ticket, archive with
// a review or open on a machine with no GraphLume and no network.
//
// # What makes the file safe to hand around
//
// The file is everything it needs. Its CSS, its SVG and its few lines of
// script are inline, and its Content-Security-Policy allows exactly those two
// blocks by their SHA-256 and nothing else: no fetch, no image, no font, no
// form, no frame. So a viewer of the page makes no request, and a name in the
// index that looks like markup cannot run, because only the hashed script may.
//
// No text in the file can read as a link either. Every "://" that comes from
// the index is written with its colon as a character reference, which a
// browser shows as the same text and a link scanner, a mail filter or a
// reviewer grepping for URLs does not see as one. The SVG namespace of a bare
// SVG file is the only "http" in it, and it is a name, not an address.
//
// # What is drawn
//
// Only what the caller hands over: this package does not read the index. The
// caller decides which nodes and edges a view has and which paths are withheld
// (internal/cli leaves out every secret-bearing path); this package lays them
// out and draws them. The layout is computed from the order it is given, with
// no randomness, no map iteration and no clock, so the same Doc draws the same
// bytes.
package static

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"strings"
)

// Layout is how a view's nodes are placed.
type Layout int

const (
	// Layered places nodes in columns, left to right: Node.Col is the column.
	Layered Layout = iota
	// Radial places nodes on rings around one centre: Node.Col is the ring,
	// 0 being the centre.
	Radial
	// Clusters draws group boxes with their members listed inside: a node with
	// an empty Group is a group, and a node whose Group names one is its
	// member. Edges join groups.
	Clusters
	// Sequence draws each node as a lifeline and each edge as a message, in
	// Edge.Seq order, top to bottom.
	Sequence
)

// Doc is one view, ready to draw.
type Doc struct {
	// Title names the view, as the page heading.
	Title string
	// Revision is the git revision the index was built from. Empty is drawn
	// as "not recorded".
	Revision string
	// Facts are further header lines, label then value, in the order given.
	Facts [][2]string
	// Notes say what the view shows and what it leaves out, one paragraph each.
	Notes []string
	// Withheld is how many items from secret-bearing paths the caller left
	// out. Stated in the header as a count, never by name.
	Withheld int

	Layout  Layout
	Columns []string // a title per column for Layered; ignored otherwise
	Nodes   []Node
	Edges   []Edge

	// Sections are tables drawn below the figure.
	Sections []Section
}

// Node is one box, dot or lifeline.
type Node struct {
	ID    string
	Label string
	// Tag is a short line above the label: a kind, a service, a role.
	Tag  string
	Path string
	Line int
	// Col is the column for Layered and the ring for Radial.
	Col int
	// Group is the group a member belongs to, for Clusters.
	Group string
}

// Edge is one relationship. Confidence is exact, high, medium or low; anything
// else is drawn as low.
type Edge struct {
	From, To   string
	Kind       string
	Confidence string
	// Count is how many relationships the edge stands for, when it sums
	// several; zero and one draw no count.
	Count int
	// Seq orders a Sequence view's messages.
	Seq int
	// Label is the text on a Sequence message.
	Label string
}

// Section is a table of rows below the figure.
type Section struct {
	Title  string
	Header []string
	Rows   [][]string
	Note   string
}

// pageCSS is the page's whole style sheet. Colours are tokens with a dark set,
// and no rule is an inline style attribute, which the policy would refuse.
const pageCSS = `:root{--bg:#ffffff;--fg:#1b1f24;--muted:#5b6573;--box:#eef2f7;--line:#8a94a3;--exact:#1f6f43;--high:#2f5f9e;--medium:#8a5a00;--low:#a33b3b;--focus:#c2410c}
@media (prefers-color-scheme:dark){:root{--bg:#14181d;--fg:#e6e9ee;--muted:#9aa5b4;--box:#232a33;--line:#5d6877;--exact:#5fc28c;--high:#7fa8e8;--medium:#e0a35c;--low:#e57d7d;--focus:#fb923c}}
*{box-sizing:border-box}
body{margin:0;padding:16px;background:var(--bg);color:var(--fg);font:14px/1.45 system-ui,-apple-system,"Segoe UI",sans-serif}
header{max-width:72rem;margin:0 0 12px}
h1{font-size:18px;margin:0 0 6px}
h2{font-size:15px;margin:20px 0 6px}
.facts{display:flex;flex-wrap:wrap;gap:4px 18px;margin:0 0 8px;padding:0;list-style:none;color:var(--muted)}
.facts b{color:var(--fg);font-weight:600}
code{font:12px ui-monospace,SFMono-Regular,Menlo,monospace}
.legend{display:flex;flex-wrap:wrap;gap:4px 18px;margin:0 0 8px;padding:0;list-style:none}
.legend svg{display:inline-block;vertical-align:middle;margin-right:6px}
.note{margin:0 0 6px;color:var(--muted);max-width:72rem}
.withheld{color:var(--fg);font-weight:600}
.tools{margin:8px 0}
.tools input{font:inherit;padding:4px 8px;border:1px solid var(--line);border-radius:4px;background:var(--bg);color:var(--fg);width:min(24rem,100%)}
figure{margin:0;overflow:auto;border:1px solid var(--line);border-radius:6px}
svg{display:block}
.box rect,.grp>rect{fill:var(--box);stroke:var(--line)}
.box text,.grp text,.ll text{fill:var(--fg);font:12px ui-monospace,SFMono-Regular,Menlo,monospace}
.box .tag,.grp .tag,.colhead{fill:var(--muted);font:10px system-ui,sans-serif;letter-spacing:.04em}
.dot circle{fill:var(--box);stroke:var(--line);stroke-width:1.5}
.dot text{fill:var(--fg);font:11px ui-monospace,SFMono-Regular,Menlo,monospace}
.ring{fill:none;stroke:var(--line);stroke-dasharray:2 6}
.life{stroke:var(--line);stroke-dasharray:4 4}
.e{fill:none;stroke-width:1.4}
.c-exact{stroke:var(--exact)}.c-high{stroke:var(--high)}
.c-medium{stroke:var(--medium);stroke-dasharray:6 4}.c-low{stroke:var(--low);stroke-dasharray:2 4}
.n{fill:var(--muted);font:10px system-ui,sans-serif}
.mk-exact{fill:var(--exact)}.mk-high{fill:var(--high)}.mk-medium{fill:var(--medium)}.mk-low{fill:var(--low)}
.hdr{fill:var(--fg);font:13px system-ui,sans-serif}.hdr.t{font-size:16px;font-weight:600}.hdr.m{fill:var(--muted);font-size:11px}
.bg{fill:var(--bg)}
.dim{opacity:.18}
.on rect,.on circle{stroke:var(--focus);stroke-width:2.5}
.on.e,.e.on{stroke-width:3}
[data-node]{cursor:pointer}
[data-node]:focus{outline:none}
[data-node]:focus rect,[data-node]:focus circle{stroke:var(--focus);stroke-width:2.5}
table{border-collapse:collapse;margin:0 0 8px;font-size:13px}
th,td{border:1px solid var(--line);padding:3px 8px;text-align:left;vertical-align:top}
th{background:var(--box)}
`

// pageJS filters and focuses the drawn view. It reads only the page it is in.
const pageJS = `(function () {
  var nodes = Array.prototype.slice.call(document.querySelectorAll('[data-node]'));
  var edges = Array.prototype.slice.call(document.querySelectorAll('[data-from]'));
  var input = document.getElementById('gl-filter');
  var focused = '';
  function paint(match) {
    nodes.forEach(function (n) {
      var id = n.getAttribute('data-node');
      n.classList.toggle('dim', !match[id]);
      n.classList.toggle('on', focused !== '' && id === focused);
    });
    edges.forEach(function (e) {
      var a = e.getAttribute('data-from'), b = e.getAttribute('data-to');
      e.classList.toggle('dim', !(match[a] && match[b]));
      e.classList.toggle('on', focused !== '' && (a === focused || b === focused));
    });
  }
  function update() {
    var q = input ? input.value.trim().toLowerCase() : '';
    var match = {};
    nodes.forEach(function (n) {
      var id = n.getAttribute('data-node');
      match[id] = q === '' || (n.getAttribute('data-text') || '').indexOf(q) >= 0;
    });
    if (focused !== '') {
      var near = {};
      near[focused] = true;
      edges.forEach(function (e) {
        var a = e.getAttribute('data-from'), b = e.getAttribute('data-to');
        if (a === focused) { near[b] = true; }
        if (b === focused) { near[a] = true; }
      });
      Object.keys(match).forEach(function (id) { match[id] = match[id] && near[id] === true; });
    }
    paint(match);
  }
  function toggle(id) { focused = focused === id ? '' : id; update(); }
  nodes.forEach(function (n) {
    n.addEventListener('click', function () { toggle(n.getAttribute('data-node')); });
    n.addEventListener('keydown', function (ev) {
      if (ev.key === 'Enter' || ev.key === ' ') { ev.preventDefault(); toggle(n.getAttribute('data-node')); }
    });
  });
  if (input) { input.addEventListener('input', update); }
})();
`

// csp is the page's policy: nothing from anywhere, except the one style sheet
// and the one script above, each named by its hash.
var csp = "default-src 'none'; style-src " + hashSource(pageCSS) +
	"; script-src " + hashSource(pageJS) +
	"; img-src 'none'; font-src 'none'; connect-src 'none'; media-src 'none'; object-src 'none'" +
	"; frame-src 'none'; worker-src 'none'; manifest-src 'none'; base-uri 'none'; form-action 'none'"

func hashSource(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// CSP returns the Content-Security-Policy the page carries.
func CSP() string { return csp }

// Script returns the page's script, as it appears in the page.
func Script() string { return pageJS }

// confidences are the tiers, strongest first, with what each means.
var confidences = [...][2]string{
	{"exact", "a compiler proved it"},
	{"high", "inferred from strong evidence"},
	{"medium", "inferred; verify before acting on it"},
	{"low", "inferred; a lead, not a fact"},
}

// tier is the confidence an edge is drawn with.
func tier(c string) string {
	switch c {
	case "exact", "high", "medium":
		return c
	}
	return "low"
}

// esc makes index text safe as XML text or as a quoted attribute, in HTML and
// in SVG alike. Control characters are dropped, since one is enough to stop an
// SVG parsing, and "://" loses its colon to a character reference so that no
// text from the index reads as a URL.
func esc(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\r' || r == '\n' || r == '\t':
			b.WriteByte(' ')
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == 0xfffe || r == 0xffff:
		case r == '&':
			b.WriteString("&amp;")
		case r == '<':
			b.WriteString("&lt;")
		case r == '>':
			b.WriteString("&gt;")
		case r == '"':
			b.WriteString("&#34;")
		case r == '\'':
			b.WriteString("&#39;")
		default:
			b.WriteRune(r)
		}
	}
	return strings.ReplaceAll(b.String(), "://", "&#58;//")
}

// revision is the revision as the header names it.
func (d *Doc) revision() string {
	if strings.TrimSpace(d.Revision) == "" {
		return "not recorded"
	}
	return d.Revision
}

// withheldNote is the header's sentence on what was left out, or "".
func (d *Doc) withheldNote() string {
	switch {
	case d.Withheld <= 0:
		return ""
	case d.Withheld == 1:
		return "1 item from a secret-bearing path was left out of this export."
	}
	return fmt.Sprintf("%d items from secret-bearing paths were left out of this export.", d.Withheld)
}

// WriteHTML writes the view as one self-contained HTML page.
func WriteHTML(w io.Writer, d *Doc) error {
	var b strings.Builder
	t := esc(d.Title)
	b.WriteString("<!doctype html>\n<html lang=\"en\"><head><meta charset=\"utf-8\">\n")
	fmt.Fprintf(&b, "<meta http-equiv=\"Content-Security-Policy\" content=\"%s\">\n", csp)
	b.WriteString("<meta name=\"referrer\" content=\"no-referrer\">\n")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n")
	fmt.Fprintf(&b, "<title>%s</title>\n<style>%s</style>\n</head><body>\n<header>\n<h1>%s</h1>\n", t, pageCSS, t)

	b.WriteString("<ul class=\"facts\">")
	fmt.Fprintf(&b, "<li>Index revision <b><code>%s</code></b></li>", esc(d.revision()))
	for _, f := range d.Facts {
		fmt.Fprintf(&b, "<li>%s <b>%s</b></li>", esc(f[0]), esc(f[1]))
	}
	b.WriteString("</ul>\n<ul class=\"legend\" aria-label=\"Confidence\">")
	for _, c := range confidences {
		fmt.Fprintf(&b, "<li><svg width=\"28\" height=\"8\" aria-hidden=\"true\"><line class=\"e c-%s\" x1=\"0\" y1=\"4\" x2=\"28\" y2=\"4\"/></svg><b>%s</b> %s</li>",
			c[0], c[0], esc(c[1]))
	}
	b.WriteString("</ul>\n")
	b.WriteString("<p class=\"note\">Only exact is proof. An edge that is not drawn is unresolved, not absent: the index did not find it.</p>\n")
	if n := d.withheldNote(); n != "" {
		fmt.Fprintf(&b, "<p class=\"note withheld\">%s</p>\n", esc(n))
	}
	for _, n := range d.Notes {
		fmt.Fprintf(&b, "<p class=\"note\">%s</p>\n", esc(n))
	}
	b.WriteString("</header>\n<main>\n")
	if len(d.Nodes) > 0 {
		b.WriteString("<p class=\"tools\"><label>Filter <input id=\"gl-filter\" type=\"search\" autocomplete=\"off\" placeholder=\"name or path\"></label> Select a node to show only what it touches.</p>\n")
		b.WriteString("<figure>\n")
		drawSVG(&b, d, false)
		b.WriteString("</figure>\n")
	}
	for _, s := range d.Sections {
		fmt.Fprintf(&b, "<h2>%s</h2>\n", esc(s.Title))
		if s.Note != "" {
			fmt.Fprintf(&b, "<p class=\"note\">%s</p>\n", esc(s.Note))
		}
		b.WriteString("<table><thead><tr>")
		for _, h := range s.Header {
			fmt.Fprintf(&b, "<th>%s</th>", esc(h))
		}
		b.WriteString("</tr></thead><tbody>\n")
		for _, r := range s.Rows {
			b.WriteString("<tr>")
			for _, c := range r {
				fmt.Fprintf(&b, "<td>%s</td>", esc(c))
			}
			b.WriteString("</tr>\n")
		}
		b.WriteString("</tbody></table>\n")
	}
	fmt.Fprintf(&b, "</main>\n<script>%s</script>\n</body></html>\n", pageJS)
	_, err := io.WriteString(w, b.String())
	return err
}

// WriteSVG writes the view as one standalone SVG file, its header drawn as
// text at the top. It carries no script: an SVG is opened as an image as often
// as a document, and the filter is the HTML page's.
func WriteSVG(w io.Writer, d *Doc) error {
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n")
	drawSVG(&b, d, true)
	_, err := io.WriteString(w, b.String())
	return err
}
