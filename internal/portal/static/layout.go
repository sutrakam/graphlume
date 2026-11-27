package static

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// Geometry. A label's width is estimated from its length in a monospace face:
// close enough to size a box, and computed without a font, which keeps the
// layout the same on every machine.
const (
	pad      = 24.0
	charW    = 7.2
	tagW     = 6.2
	msgW     = 5.6
	nodeH    = 38.0
	rowGap   = 12.0
	colGap   = 80.0
	colHeadH = 24.0
	minBoxW  = 110.0
	maxBoxW  = 300.0
	ringStep = 150.0
	ringPad  = 200.0
	dotR     = 7.0
	cellW    = 300.0
	cellGap  = 48.0
	memberH  = 20.0
	seqRow   = 28.0
	minSeqW  = 140.0
	maxSeqW  = 240.0
	lineH    = 18.0
)

type box struct{ x, y, w, h float64 }

func (b box) cx() float64 { return b.x + b.w/2 }
func (b box) cy() float64 { return b.y + b.h/2 }

func runes(s string) int { return len([]rune(s)) }

// cut shortens s to at most n runes, marking the cut.
func cut(s string, n int) string {
	if n < 2 {
		n = 2
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

// f formats a coordinate the same way everywhere.
func f(v float64) string {
	s := fmt.Sprintf("%.1f", v)
	if s == "-0.0" {
		return "0.0"
	}
	return s
}

// figure is a laid-out view: the SVG body and its size.
type figure struct {
	body string
	w, h float64
}

func layout(d *Doc) figure {
	switch d.Layout {
	case Radial:
		return radial(d)
	case Clusters:
		return clusters(d)
	case Sequence:
		return sequence(d)
	}
	return layered(d)
}

// nodeText is what the filter matches a node against.
func nodeText(n Node) string {
	return strings.ToLower(strings.TrimSpace(n.Label + " " + n.Tag + " " + n.Path))
}

// nodeTitle is a node's tooltip: its full name and where it is.
func nodeTitle(n Node) string {
	t := n.Label
	if n.Tag != "" {
		t += " · " + n.Tag
	}
	if n.Path != "" {
		t += "\n" + n.Path
		if n.Line > 0 {
			t += fmt.Sprintf(":%d", n.Line)
		}
	}
	return t
}

func openNode(b *strings.Builder, class string, n Node) {
	fmt.Fprintf(b, `<g class="%s" data-node="%s" data-text="%s" tabindex="0" role="button"><title>%s</title>`,
		class, esc(n.ID), esc(nodeText(n)), esc(nodeTitle(n)))
}

func drawBox(b *strings.Builder, n Node, at box) {
	openNode(b, "box", n)
	fmt.Fprintf(b, `<rect x="%s" y="%s" width="%s" height="%s" rx="5"/>`, f(at.x), f(at.y), f(at.w), f(at.h))
	chars := int((at.w - 14) / charW)
	if n.Tag != "" {
		fmt.Fprintf(b, `<text class="tag" x="%s" y="%s">%s</text>`, f(at.x+8), f(at.y+14), esc(cut(n.Tag, int((at.w-14)/tagW))))
		fmt.Fprintf(b, `<text x="%s" y="%s">%s</text>`, f(at.x+8), f(at.y+30), esc(cut(n.Label, chars)))
	} else {
		fmt.Fprintf(b, `<text x="%s" y="%s">%s</text>`, f(at.x+8), f(at.y+at.h/2+4), esc(cut(n.Label, chars)))
	}
	b.WriteString("</g>\n")
}

func edgeTitle(e Edge, from, to string) string {
	t := from + " → " + to
	if e.Kind != "" {
		t += " · " + e.Kind
	}
	t += " · " + tier(e.Confidence)
	if e.Count > 1 {
		t += fmt.Sprintf(" · %d relationships", e.Count)
	}
	return t
}

func drawEdge(b *strings.Builder, e Edge, d string, title string, width float64) {
	c := tier(e.Confidence)
	sw := ""
	if width > 0 {
		sw = fmt.Sprintf(` stroke-width="%s"`, f(width))
	}
	fmt.Fprintf(b, `<path class="e c-%s" data-from="%s" data-to="%s" d="%s" marker-end="url(#m-%s)"%s><title>%s</title></path>`+"\n",
		c, esc(e.From), esc(e.To), d, c, sw, esc(title))
}

func countLabel(b *strings.Builder, e Edge, x, y float64) {
	if e.Count > 1 {
		fmt.Fprintf(b, `<text class="n" x="%s" y="%s" text-anchor="middle">%d</text>`+"\n", f(x), f(y), e.Count)
	}
}

// layered places Node.Col columns left to right, each node under the last in
// its column in the order given.
func layered(d *Doc) figure {
	cols := len(d.Columns)
	for _, n := range d.Nodes {
		if n.Col+1 > cols {
			cols = n.Col + 1
		}
	}
	per := make([][]int, cols)
	for i, n := range d.Nodes {
		c := max(n.Col, 0)
		per[c] = append(per[c], i)
	}
	widths := make([]float64, cols)
	for c := range cols {
		w := minBoxW
		if c < len(d.Columns) {
			w = math.Max(w, float64(runes(d.Columns[c]))*tagW+12)
		}
		for _, i := range per[c] {
			n := d.Nodes[i]
			w = math.Max(w, math.Max(float64(runes(n.Label))*charW+20, float64(runes(n.Tag))*tagW+20))
		}
		widths[c] = clamp(w, minBoxW, maxBoxW)
	}
	at := make(map[string]box, len(d.Nodes))
	colOf := make(map[string]int, len(d.Nodes))
	x := pad
	var maxY float64
	for c := range cols {
		for k, i := range per[c] {
			bx := box{x, pad + colHeadH + float64(k)*(nodeH+rowGap), widths[c], nodeH}
			at[d.Nodes[i].ID] = bx
			colOf[d.Nodes[i].ID] = c
			maxY = math.Max(maxY, bx.y+bx.h)
		}
		x += widths[c] + colGap
	}
	var b strings.Builder
	x = pad
	for c := range cols {
		if c < len(d.Columns) && d.Columns[c] != "" {
			fmt.Fprintf(&b, `<text class="colhead" x="%s" y="%s">%s</text>`+"\n", f(x), f(pad+12), esc(d.Columns[c]))
		}
		x += widths[c] + colGap
	}
	labels := labelsByID(d)
	for _, e := range d.Edges {
		a, okA := at[e.From]
		z, okZ := at[e.To]
		if !okA || !okZ {
			continue
		}
		var path string
		var mx, my float64
		switch {
		case e.From == e.To:
			x1, y1, y2 := a.x+a.w, a.y+a.h*0.3, a.y+a.h*0.7
			path = fmt.Sprintf("M%s,%s C%s,%s %s,%s %s,%s", f(x1), f(y1), f(x1+34), f(y1-10), f(x1+34), f(y2+10), f(x1), f(y2))
			mx, my = x1+38, a.cy()
		case colOf[e.To]-colOf[e.From] > 1:
			// Over the columns between, along the gap above the higher end's
			// row rather than through the boxes in between. A cubic whose
			// control points share a height peaks three quarters of the way
			// to them.
			x1, y1, x2, y2 := a.x+a.w, a.cy(), z.x, z.cy()
			low := math.Min(y1, y2)
			peak := low - nodeH/2 - rowGap/2
			ctl := low + (peak-low)/0.75
			path = fmt.Sprintf("M%s,%s C%s,%s %s,%s %s,%s", f(x1), f(y1), f(x1+60), f(ctl), f(x2-60), f(ctl), f(x2), f(y2))
			mx, my = (x1+x2)/2, peak-3
		case z.x > a.x:
			x1, y1, x2, y2 := a.x+a.w, a.cy(), z.x, z.cy()
			dx := (x2 - x1) / 2
			path = fmt.Sprintf("M%s,%s C%s,%s %s,%s %s,%s", f(x1), f(y1), f(x1+dx), f(y1), f(x2-dx), f(y2), f(x2), f(y2))
			mx, my = (x1+x2)/2, (y1+y2)/2-4
		case z.x == a.x:
			x1, y1, x2, y2 := a.x+a.w, a.cy(), z.x+z.w, z.cy()
			bend := 30 + math.Abs(y2-y1)/6
			path = fmt.Sprintf("M%s,%s C%s,%s %s,%s %s,%s", f(x1), f(y1), f(x1+bend), f(y1), f(x2+bend), f(y2), f(x2), f(y2))
			mx, my = x1+bend, (y1+y2)/2
		default:
			x1, y1, x2, y2 := a.x, a.cy(), z.x+z.w, z.cy()
			path = fmt.Sprintf("M%s,%s C%s,%s %s,%s %s,%s", f(x1), f(y1), f(x1-40), f(y1-34), f(x2+40), f(y2-34), f(x2), f(y2))
			mx, my = (x1+x2)/2, math.Min(y1, y2)-22
		}
		drawEdge(&b, e, path, edgeTitle(e, labels[e.From], labels[e.To]), 0)
		countLabel(&b, e, mx, my)
	}
	for _, n := range d.Nodes {
		drawBox(&b, n, at[n.ID])
	}
	w := x - colGap + pad
	if cols == 0 {
		w = 2 * pad
	}
	return figure{b.String(), math.Max(w, 320), maxY + pad}
}

func labelsByID(d *Doc) map[string]string {
	m := make(map[string]string, len(d.Nodes))
	for _, n := range d.Nodes {
		m[n.ID] = n.Label
	}
	return m
}

// radial places ring 0 at the centre and each further ring on a circle,
// evenly spaced in the order given, starting at twelve o'clock.
func radial(d *Doc) figure {
	maxRing := 0
	for _, n := range d.Nodes {
		maxRing = max(maxRing, n.Col)
	}
	per := make([][]int, maxRing+1)
	for i, n := range d.Nodes {
		per[max(n.Col, 0)] = append(per[max(n.Col, 0)], i)
	}
	outer := float64(maxRing) * ringStep
	size := 2 * (outer + ringPad)
	cx, cy := size/2, size/2
	type dot struct{ x, y float64 }
	at := make(map[string]dot, len(d.Nodes))
	for r, list := range per {
		radius := float64(r) * ringStep
		if r == 0 && len(list) > 1 {
			radius = 40
		}
		offset := 0.0
		if r%2 == 0 && len(list) > 0 {
			offset = math.Pi / float64(len(list))
		}
		for k, i := range list {
			angle := -math.Pi/2 + offset + 2*math.Pi*float64(k)/float64(len(list))
			at[d.Nodes[i].ID] = dot{cx + radius*math.Cos(angle), cy + radius*math.Sin(angle)}
		}
	}
	var b strings.Builder
	for r := 1; r <= maxRing; r++ {
		fmt.Fprintf(&b, `<circle class="ring" cx="%s" cy="%s" r="%s"/>`+"\n", f(cx), f(cy), f(float64(r)*ringStep))
		// Left of twelve o'clock, where a ring's first label never is: a label
		// at the top runs to the right of its dot.
		fmt.Fprintf(&b, `<text class="colhead" x="%s" y="%s" text-anchor="end">%s</text>`+"\n",
			f(cx-dotR-8), f(cy-float64(r)*ringStep-10), esc(ringTitle(d, r)))
	}
	labels := labelsByID(d)
	for _, e := range d.Edges {
		a, okA := at[e.From]
		z, okZ := at[e.To]
		if !okA || !okZ || e.From == e.To {
			continue
		}
		dx, dy := z.x-a.x, z.y-a.y
		l := math.Hypot(dx, dy)
		if l < 2*(dotR+2) {
			continue
		}
		ux, uy := dx/l, dy/l
		x1, y1 := a.x+ux*(dotR+2), a.y+uy*(dotR+2)
		x2, y2 := z.x-ux*(dotR+3), z.y-uy*(dotR+3)
		drawEdge(&b, e, fmt.Sprintf("M%s,%s L%s,%s", f(x1), f(y1), f(x2), f(y2)), edgeTitle(e, labels[e.From], labels[e.To]), 0)
		countLabel(&b, e, (x1+x2)/2, (y1+y2)/2-3)
	}
	for _, n := range d.Nodes {
		p := at[n.ID]
		openNode(&b, "dot", n)
		r := dotR
		if n.Col == 0 {
			r = dotR + 4
		}
		fmt.Fprintf(&b, `<circle cx="%s" cy="%s" r="%s"/>`, f(p.x), f(p.y), f(r))
		anchor, tx := "start", p.x+r+5
		if p.x < cx-1 {
			anchor, tx = "end", p.x-r-5
		}
		if n.Col == 0 {
			anchor, tx = "middle", p.x
			fmt.Fprintf(&b, `<text x="%s" y="%s" text-anchor="%s">%s</text>`, f(tx), f(p.y-r-6), anchor, esc(cut(n.Label, 40)))
		} else {
			fmt.Fprintf(&b, `<text x="%s" y="%s" text-anchor="%s">%s</text>`, f(tx), f(p.y+4), anchor, esc(cut(n.Label, 26)))
		}
		b.WriteString("</g>\n")
	}
	return figure{b.String(), size, size}
}

func ringTitle(d *Doc, r int) string {
	if r < len(d.Columns) {
		return d.Columns[r]
	}
	return ""
}

// clusters draws each group as a box listing its members, on a grid in the
// order given, and joins groups by their edges, thicker for more.
func clusters(d *Doc) figure {
	var groups []int
	members := map[string][]int{}
	for i, n := range d.Nodes {
		if n.Group == "" {
			groups = append(groups, i)
		} else {
			members[n.Group] = append(members[n.Group], i)
		}
	}
	ncol := int(math.Ceil(math.Sqrt(float64(len(groups)))))
	ncol = max(1, min(ncol, 4))
	heights := make([]float64, len(groups))
	for k, gi := range groups {
		heights[k] = math.Max(56, 44+memberH*float64(len(members[d.Nodes[gi].ID])))
	}
	rows := (len(groups) + ncol - 1) / ncol
	rowY := make([]float64, rows+1)
	rowY[0] = pad
	for r := range rows {
		h := 0.0
		for c := range ncol {
			if k := r*ncol + c; k < len(groups) {
				h = math.Max(h, heights[k])
			}
		}
		rowY[r+1] = rowY[r] + h + cellGap
	}
	at := make(map[string]box, len(groups))
	for k, gi := range groups {
		r, c := k/ncol, k%ncol
		at[d.Nodes[gi].ID] = box{pad + float64(c)*(cellW+cellGap), rowY[r], cellW, heights[k]}
	}
	maxCount := 1
	for _, e := range d.Edges {
		maxCount = max(maxCount, e.Count)
	}
	var b strings.Builder
	labels := labelsByID(d)
	for _, e := range d.Edges {
		a, okA := at[e.From]
		z, okZ := at[e.To]
		if !okA || !okZ || e.From == e.To {
			continue
		}
		x1, y1 := exitPoint(a, z.cx()-a.cx(), z.cy()-a.cy())
		x2, y2 := exitPoint(z, a.cx()-z.cx(), a.cy()-z.cy())
		dx, dy := x2-x1, y2-y1
		l := math.Max(math.Hypot(dx, dy), 1)
		qx, qy := (x1+x2)/2-dy/l*24, (y1+y2)/2+dx/l*24
		width := 1.2 + 3.8*float64(max(e.Count, 1))/float64(maxCount)
		drawEdge(&b, e, fmt.Sprintf("M%s,%s Q%s,%s %s,%s", f(x1), f(y1), f(qx), f(qy), f(x2), f(y2)),
			edgeTitle(e, labels[e.From], labels[e.To]), width)
		countLabel(&b, e, qx, qy)
	}
	for _, gi := range groups {
		g := d.Nodes[gi]
		bx := at[g.ID]
		fmt.Fprintf(&b, `<g class="grp" data-node="%s" data-text="%s" tabindex="0" role="button"><title>%s</title>`,
			esc(g.ID), esc(nodeText(g)), esc(nodeTitle(g)))
		fmt.Fprintf(&b, `<rect x="%s" y="%s" width="%s" height="%s" rx="7"/>`, f(bx.x), f(bx.y), f(bx.w), f(bx.h))
		if g.Tag != "" {
			fmt.Fprintf(&b, `<text class="tag" x="%s" y="%s">%s</text>`, f(bx.x+10), f(bx.y+15), esc(cut(g.Tag, int((bx.w-20)/tagW))))
		}
		fmt.Fprintf(&b, `<text x="%s" y="%s" font-weight="700">%s</text>`, f(bx.x+10), f(bx.y+32), esc(cut(g.Label, int((bx.w-20)/charW))))
		b.WriteString("</g>\n")
		for k, mi := range members[g.ID] {
			m := d.Nodes[mi]
			y := bx.y + 52 + float64(k)*memberH
			openNode(&b, "grp", m)
			fmt.Fprintf(&b, `<text x="%s" y="%s">%s</text>`, f(bx.x+16), f(y), esc(cut(m.Label, int((bx.w-90)/charW))))
			if m.Tag != "" {
				fmt.Fprintf(&b, `<text class="tag" x="%s" y="%s" text-anchor="end">%s</text>`, f(bx.x+bx.w-10), f(y), esc(cut(m.Tag, 12)))
			}
			b.WriteString("</g>\n")
		}
	}
	w := pad + float64(min(ncol, max(len(groups), 1)))*(cellW+cellGap) - cellGap + pad
	return figure{b.String(), math.Max(w, 320), rowY[rows] - cellGap + pad}
}

// exitPoint is where a line from the centre of b in direction (dx, dy) leaves
// the box.
func exitPoint(b box, dx, dy float64) (float64, float64) {
	hw, hh := b.w/2, b.h/2
	t := math.Inf(1)
	if dx != 0 {
		t = math.Min(t, hw/math.Abs(dx))
	}
	if dy != 0 {
		t = math.Min(t, hh/math.Abs(dy))
	}
	if math.IsInf(t, 1) {
		return b.cx(), b.cy()
	}
	return b.cx() + dx*t, b.cy() + dy*t
}

// sequence draws a lifeline per node, in the order given, and a message per
// edge, in Seq order.
func sequence(d *Doc) figure {
	colW := minSeqW
	for _, n := range d.Nodes {
		colW = math.Max(colW, float64(runes(n.Label))*charW+24)
	}
	colW = math.Min(colW, maxSeqW)
	at := make(map[string]float64, len(d.Nodes))
	for i, n := range d.Nodes {
		at[n.ID] = pad + float64(i)*colW + colW/2
	}
	msgs := make([]Edge, 0, len(d.Edges))
	for _, e := range d.Edges {
		_, okA := at[e.From]
		_, okZ := at[e.To]
		if okA && okZ {
			msgs = append(msgs, e)
		}
	}
	sort.SliceStable(msgs, func(i, j int) bool { return msgs[i].Seq < msgs[j].Seq })
	top := pad + nodeH + 24
	bottom := top + float64(len(msgs))*seqRow + 12
	var b strings.Builder
	for _, n := range d.Nodes {
		x := at[n.ID]
		fmt.Fprintf(&b, `<line class="life" x1="%s" y1="%s" x2="%s" y2="%s"/>`+"\n", f(x), f(pad+nodeH), f(x), f(bottom))
	}
	labels := labelsByID(d)
	for k, e := range msgs {
		x1, x2 := at[e.From], at[e.To]
		y := top + float64(k)*seqRow
		text := e.Label
		if text == "" {
			text = e.Kind
		}
		var path string
		var tx float64
		anchor := "middle"
		if e.From == e.To {
			path = fmt.Sprintf("M%s,%s C%s,%s %s,%s %s,%s", f(x1), f(y-6), f(x1+36), f(y-6), f(x1+36), f(y+8), f(x1+2), f(y+8))
			tx, anchor = x1+42, "start"
		} else {
			if x2 > x1 {
				x2 -= 2
			} else {
				x2 += 2
			}
			path = fmt.Sprintf("M%s,%s L%s,%s", f(x1), f(y), f(x2), f(y))
			tx = (x1 + x2) / 2
		}
		drawEdge(&b, e, path, fmt.Sprintf("%d. %s", k+1, edgeTitle(e, labels[e.From], labels[e.To])), 0)
		span := math.Max(math.Abs(x2-x1), colW)
		fmt.Fprintf(&b, `<text class="n" x="%s" y="%s" text-anchor="%s">%s</text>`+"\n",
			f(tx), f(y-5), anchor, esc(cut(fmt.Sprintf("%d. %s", k+1, text), int(span/msgW)-2)))
	}
	for _, n := range d.Nodes {
		x := at[n.ID]
		drawBox(&b, n, box{x - colW/2 + 6, pad, colW - 12, nodeH})
	}
	w := pad + float64(len(d.Nodes))*colW + pad + 40
	return figure{b.String(), math.Max(w, 320), bottom + pad}
}

// wrap breaks text into lines of at most n runes at spaces.
func wrap(text string, n int) []string {
	var out []string
	line := ""
	for _, w := range strings.Fields(text) {
		switch {
		case line == "":
			line = w
		case runes(line)+1+runes(w) <= n:
			line += " " + w
		default:
			out = append(out, line)
			line = w
		}
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}

// drawSVG writes the <svg> element: the figure, and, for a standalone file,
// the header and the sections as text around it.
func drawSVG(b *strings.Builder, d *Doc, standalone bool) {
	fig := layout(d)
	width := fig.w
	var head, tail strings.Builder
	headH, tailH := 0.0, 0.0
	if standalone {
		width = math.Max(width, 720)
		chars := int((width - 2*pad) / 6.6)
		y := pad + 6
		fmt.Fprintf(&head, `<text class="hdr t" x="%s" y="%s">%s</text>`+"\n", f(pad), f(y), esc(d.Title))
		y += lineH + 4
		facts := "Index revision " + d.revision()
		for _, fa := range d.Facts {
			facts += " · " + fa[0] + " " + fa[1]
		}
		for _, l := range wrap(facts, chars) {
			fmt.Fprintf(&head, `<text class="hdr m" x="%s" y="%s">%s</text>`+"\n", f(pad), f(y), esc(l))
			y += lineH - 3
		}
		y += 6
		x := pad
		for _, c := range confidences {
			fmt.Fprintf(&head, `<line class="e c-%s" x1="%s" y1="%s" x2="%s" y2="%s"/>`, c[0], f(x), f(y-4), f(x+26), f(y-4))
			label := c[0] + " " + c[1]
			fmt.Fprintf(&head, `<text class="hdr m" x="%s" y="%s">%s</text>`+"\n", f(x+32), f(y), esc(label))
			x += 32 + float64(runes(label))*6.2 + 22
			if x > width-260 {
				x = pad
				y += lineH
			}
		}
		y += lineH
		notes := append([]string{"Only exact is proof. An edge that is not drawn is unresolved, not absent: the index did not find it."}, d.Notes...)
		if n := d.withheldNote(); n != "" {
			notes = append([]string{n}, notes...)
		}
		for _, n := range notes {
			for _, l := range wrap(n, chars) {
				fmt.Fprintf(&head, `<text class="hdr m" x="%s" y="%s">%s</text>`+"\n", f(pad), f(y), esc(l))
				y += lineH - 3
			}
		}
		headH = y + 4

		ty := 0.0
		for _, s := range d.Sections {
			ty += lineH + 6
			fmt.Fprintf(&tail, `<text class="hdr" x="%s" y="%s" font-weight="600">%s</text>`+"\n", f(pad), f(ty), esc(s.Title))
			ty += lineH
			if s.Note != "" {
				for _, l := range wrap(s.Note, chars) {
					fmt.Fprintf(&tail, `<text class="hdr m" x="%s" y="%s">%s</text>`+"\n", f(pad), f(ty), esc(l))
					ty += lineH - 3
				}
			}
			for _, r := range append([][]string{s.Header}, s.Rows...) {
				fmt.Fprintf(&tail, `<text class="hdr m" x="%s" y="%s"><tspan font-family="monospace">%s</tspan></text>`+"\n",
					f(pad), f(ty), esc(cut(strings.Join(r, "  ·  "), chars)))
				ty += lineH - 2
			}
		}
		tailH = ty
		if tailH > 0 {
			tailH += pad
		}
	}
	height := headH + fig.h + tailH
	xmlns := ""
	if standalone {
		xmlns = ` xmlns="http://www.w3.org/2000/svg"`
	}
	fmt.Fprintf(b, `<svg%s viewBox="0 0 %s %s" width="%s" height="%s" role="img" aria-label="%s">`+"\n",
		xmlns, f(width), f(height), f(width), f(height), esc(d.Title))
	if standalone {
		fmt.Fprintf(b, "<style><![CDATA[\n%s]]></style>\n", pageCSS)
		fmt.Fprintf(b, `<rect class="bg" width="%s" height="%s"/>`+"\n", f(width), f(height))
	}
	b.WriteString("<defs>")
	for _, c := range confidences {
		fmt.Fprintf(b, `<marker id="m-%s" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path class="mk-%s" d="M0,0L10,5L0,10z"/></marker>`, c[0], c[0])
	}
	b.WriteString("</defs>\n")
	b.WriteString(head.String())
	if headH > 0 {
		fmt.Fprintf(b, `<g transform="translate(0,%s)">`+"\n", f(headH))
	} else {
		b.WriteString("<g>\n")
	}
	b.WriteString(fig.body)
	b.WriteString("</g>\n")
	if tailH > 0 {
		fmt.Fprintf(b, `<g transform="translate(0,%s)">`+"\n", f(headH+fig.h))
		b.WriteString(tail.String())
		b.WriteString("</g>\n")
	}
	b.WriteString("</svg>\n")
}

// AssignLayers sets each node's Col for a Layered view from the edges: a node
// nothing points to is in column 0, and every other node is one column right
// of the first node, in the order given, from which a breadth-first walk
// reaches it. A cycle has no such start, so its first node in order is taken
// as one. Only the order of nodes and edges decides the result.
func AssignLayers(nodes []Node, edges []Edge) {
	index := make(map[string]int, len(nodes))
	for i, n := range nodes {
		index[n.ID] = i
	}
	out := make([][]int, len(nodes))
	indeg := make([]int, len(nodes))
	for _, e := range edges {
		a, okA := index[e.From]
		z, okZ := index[e.To]
		if !okA || !okZ || a == z {
			continue
		}
		out[a] = append(out[a], z)
		indeg[z]++
	}
	layer := make([]int, len(nodes))
	done := make([]bool, len(nodes))
	visit := func(root int) {
		if done[root] {
			return
		}
		done[root] = true
		layer[root] = 0
		queue := []int{root}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for _, next := range out[cur] {
				if !done[next] {
					done[next] = true
					layer[next] = layer[cur] + 1
					queue = append(queue, next)
				}
			}
		}
	}
	for i := range nodes {
		if indeg[i] == 0 {
			visit(i)
		}
	}
	for i := range nodes {
		visit(i)
	}
	for i := range nodes {
		nodes[i].Col = layer[i]
	}
}
