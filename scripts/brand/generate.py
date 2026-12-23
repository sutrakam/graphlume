"""Generates docs/brand/*.svg (run: python3 -I scripts/brand/generate.py docs/brand) for GraphLume from one geometry, traced from the
Sutrakam kit (github.com/sutrakam/.github assets/card-graphlume-*.png)."""
import os, sys

OUT = sys.argv[1]
os.makedirs(OUT, exist_ok=True)

KIT = {
    'light': dict(ink='#12142a', hub='#0e9f8e', text='#0a7468', bg='#ffffff', mute='#5b6177', line='#dfe2ea'),
    'dark': dict(ink='#eceef6', hub='#2dd4bf', text='#2dd4bf', bg='#141728', mute='#8e94ab', line='#262b42'),
}
NAVY = '#0c0e1a'

# The mark on a 32 grid, hub at (16, 16): four nodes of two sizes, a halo ring
# that crosses the edges, a teal hub. Measured off the kit's 1200px card.
NODES = [(5.67, 5.67, 3.93), (27.46, 8.26, 3.36), (10.86, 27.62, 3.36), (27.62, 24.91, 3.93)]
HUB = (16, 16, 5.27)
RING = (16, 16, 9.4, 2.1)
EDGE = 2.7


def mark(ink, hub, ring_opacity='.32', cls=False):
    ink_attr = 'class="i"' if cls else 'fill="%s"' % ink
    edge = ''.join(f'M16 16 {x} {y}' for x, y, _ in NODES)
    out = []
    e_attr = 'class="e"' if cls else 'stroke="%s"' % ink
    r_attr = 'class="r"' if cls else 'stroke="%s"' % hub
    h_attr = 'class="h"' if cls else 'fill="%s"' % hub
    out.append(f'<path {e_attr} d="{edge}" fill="none" stroke-width="{EDGE}" stroke-linecap="round"/>')
    out.append(f'<circle {r_attr} cx="{RING[0]}" cy="{RING[1]}" r="{RING[2]}" fill="none" stroke-width="{RING[3]}" stroke-opacity="{ring_opacity}"/>')
    for x, y, r in NODES:
        out.append(f'<circle {ink_attr} cx="{x}" cy="{y}" r="{r}"/>')
    out.append(f'<circle {h_attr} cx="{HUB[0]}" cy="{HUB[1]}" r="{HUB[2]}"/>')
    return '\n  '.join(out)


# The wordmark: lowercase, monoline, round caps, on a 392 x 88 box; baseline
# 64, x-height 24, ascender 0, descender 84 (outer edges, stroke 8).
WORD = ' '.join([
    'M20 28a16 16 0 1 0 0 32a16 16 0 1 0 0-32M36 28V70a12 12 0 0 1-12 12H12',   # g
    'M54 60V28M54 44a16 16 0 0 1 16-16',                                       # r
    'M98 28a16 16 0 1 0 0 32a16 16 0 1 0 0-32M114 28V60',                      # a
    'M146 28a16 16 0 1 0 0 32a16 16 0 1 0 0-32M130 28V80',                     # p
    'M178 4V60M178 44a16 16 0 0 1 32 0V60',                                    # h
    'M226 4V60',                                                               # l
    'M242 28V44a16 16 0 0 0 32 0M274 28V60',                                   # u
    'M290 28V60M290 40a12 12 0 0 1 24 0V60M314 40a12 12 0 0 1 24 0V60',        # m
    'M354 44H386A16 16 0 1 0 381.3 55.3',                                      # e
])


def word(color):
    return f'<path d="{WORD}" fill="none" stroke="{color}" stroke-width="9.5" stroke-linecap="round" stroke-linejoin="round"/>'


def write(name, body):
    with open(os.path.join(OUT, name), 'w') as f:
        f.write(body)


HEAD = '<svg xmlns="http://www.w3.org/2000/svg"'

# 1. The mark: light, dark, and one that follows the system (favicons).
for t, c in KIT.items():
    write(f'graphlume-mark-{t}.svg', f'{HEAD} viewBox="0 0 32 32" role="img" aria-label="GraphLume">\n  <title>GraphLume</title>\n  {mark(c["ink"], c["hub"])}\n</svg>\n')
L, D = KIT['light'], KIT['dark']
write('graphlume-mark.svg', f'''{HEAD} viewBox="0 0 32 32">
  <style>
    .e {{ stroke: {L["ink"]}; }} .i {{ fill: {L["ink"]}; }} .h {{ fill: {L["hub"]}; }} .r {{ stroke: {L["hub"]}; }}
    @media (prefers-color-scheme: dark) {{ .e {{ stroke: {D["ink"]}; }} .i {{ fill: {D["ink"]}; }} .h {{ fill: {D["hub"]}; }} .r {{ stroke: {D["hub"]}; }} }}
  </style>
  {mark(None, None, cls=True)}
</svg>
''')

# 2. The wordmark alone.
for t, c in KIT.items():
    write(f'graphlume-wordmark-{t}.svg', f'{HEAD} viewBox="-4 0 396 88" role="img" aria-label="graphlume">\n  <title>graphlume</title>\n  {word(c["ink"])}\n</svg>\n')

# 3. The lockup: mark at the wordmark's height, then the wordmark.
for t, c in KIT.items():
    write(f'graphlume-lockup-{t}.svg', f'''{HEAD} viewBox="0 0 488 88" role="img" aria-label="graphlume">
  <title>graphlume</title>
  <g transform="translate(0 7.2) scale(2.3)">
  {mark(c["ink"], c["hub"])}
  </g>
  <g transform="translate(92 0)">
  {word(c["ink"])}
  </g>
</svg>
''')

# 4. The app icon: the dark mark on the kit's navy, for stores, avatars and
#    extension galleries, where a mark needs a ground of its own.
write('graphlume-app-icon.svg', f'''{HEAD} viewBox="0 0 512 512" role="img" aria-label="GraphLume">
  <title>GraphLume</title>
  <rect width="512" height="512" rx="112" fill="{NAVY}"/>
  <g transform="translate(96 96) scale(10)">
  {mark(D["ink"], D["hub"], ring_opacity='.38')}
  </g>
</svg>
''')

# 5. The card (1200 x 480), as the kit draws it: the lockup left, a graph
#    reaching out from a lit hub right, a teal rule along the foot.
NET = [(775, 170, 7), (865, 120, 6), (975, 145, 7), (1040, 220, 6), (755, 245, 5), (800, 310, 7), (1015, 325, 8), (915, 360, 6)]
NHUB = (958, 255)
STRONG = [0, 1, 2, 3, 5, 6, 7]
FAINT = [(0, 1), (2, 3), (4, 0), (4, 5), (7, 6)]
for t, c in KIT.items():
    lines = ''.join(f'<line x1="0" y1="{y}" x2="1200" y2="{y}"/>' for y in range(36, 480, 22))
    strong = ''.join(f'<line x1="{NHUB[0]}" y1="{NHUB[1]}" x2="{NET[i][0]}" y2="{NET[i][1]}"/>' for i in STRONG)
    faint = ''.join(f'<line x1="{NET[a][0]}" y1="{NET[a][1]}" x2="{NET[b][0]}" y2="{NET[b][1]}"/>' for a, b in FAINT)
    nodes = ''.join(f'<circle cx="{x}" cy="{y}" r="{r}"/>' for x, y, r in NET)
    write(f'graphlume-card-{t}.svg', f'''{HEAD} viewBox="0 0 1200 480" role="img" aria-label="graphlume: a local code knowledge graph">
  <title>graphlume</title>
  <defs>
    <radialGradient id="glow" cx="{NHUB[0]}" cy="{NHUB[1]}" r="420" gradientUnits="userSpaceOnUse">
      <stop offset="0" stop-color="{c["hub"]}" stop-opacity=".16"/>
      <stop offset="1" stop-color="{c["hub"]}" stop-opacity="0"/>
    </radialGradient>
    <clipPath id="card"><rect width="1200" height="480" rx="24"/></clipPath>
  </defs>
  <g clip-path="url(#card)">
    <rect width="1200" height="480" fill="{c["bg"]}"/>
    <rect width="1200" height="480" fill="url(#glow)"/>
    <g stroke="{c["line"]}" stroke-width="1" opacity=".7">{lines}</g>
    <g stroke="{c["mute"]}" stroke-width="2.4" stroke-linecap="round" opacity=".85">{strong}</g>
    <g stroke="{c["mute"]}" stroke-width="1.6" stroke-linecap="round" opacity=".45">{faint}</g>
    <g fill="{c["ink"]}">{nodes}</g>
    <circle cx="{NHUB[0]}" cy="{NHUB[1]}" r="28" fill="none" stroke="{c["hub"]}" stroke-width="5" stroke-opacity=".35"/>
    <circle cx="{NHUB[0]}" cy="{NHUB[1]}" r="15" fill="{c["hub"]}"/>
    <g transform="translate(90 196)">
      <g transform="translate(0 6) scale(2.4)">
      {mark(c["ink"], c["hub"])}
      </g>
      <g transform="translate(94 -6) scale(1.12)">
      {word(c["ink"])}
      </g>
    </g>
    <rect y="472" width="1200" height="8" fill="{c["hub"]}"/>
  </g>
  <rect x=".5" y=".5" width="1199" height="479" rx="23.5" fill="none" stroke="{c["line"]}"/>
</svg>
''')
print('ok', sorted(os.listdir(OUT)))
