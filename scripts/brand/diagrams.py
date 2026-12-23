"""Draws the README's flow diagrams, light and dark, as animated SVG
(run: python3 -I scripts/brand/diagrams.py docs/assets).

They are shown through <img>, so each file stands alone: system fonts, no
script, no outside reference. Motion is CSS inside a prefers-reduced-motion
query, and every diagram reads the same with it off."""
import os
import sys
from html import escape

OUT = sys.argv[1]
KIT = {
    'light': dict(bg='#f7f8fb', card='#ffffff', ink='#12142a', mute='#5b6177', line='#dfe2ea', hub='#0e9f8e', text='#0a7468', soft='#e3f3f0', warn='#9a5b00'),
    'dark': dict(bg='#0c0e1a', card='#141728', ink='#eceef6', mute='#a3a9bf', line='#2c3250', hub='#2dd4bf', text='#2dd4bf', soft='#12332f', warn='#f5a524'),
}
SANS = "-apple-system,BlinkMacSystemFont,'Segoe UI',Helvetica,Arial,sans-serif"
MONO = "ui-monospace,SFMono-Regular,Menlo,Consolas,monospace"
# The brand mark on a 32 grid; the geometry is generate.py's.
NODES = [(5.67, 5.67, 3.93), (27.46, 8.26, 3.36), (10.86, 27.62, 3.36), (27.62, 24.91, 3.93)]


class Svg:
    def __init__(self, k, w, h, title, desc):
        self.k, self.w, self.h, self.title, self.desc, self.b = k, w, h, title, desc, []

    def add(self, s):
        self.b.append(s)

    def text(self, x, y, s, size=17, fill='ink', weight=400, anchor='start', mono=False, extra=''):
        self.add(f'<text x="{x}" y="{y}" font-size="{size}" font-weight="{weight}" fill="{self.k[fill]}" text-anchor="{anchor}"'
                 f'{" class=" + chr(34) + "m" + chr(34) if mono else ""} {extra}>{escape(s)}</text>')

    def card(self, x, y, w, h, stroke='line', sw=1.5, fill='card', r=14, extra=''):
        self.add(f'<rect x="{x}" y="{y}" width="{w}" height="{h}" rx="{r}" fill="{self.k[fill]}" stroke="{self.k[stroke]}" stroke-width="{sw}" {extra}/>')

    def pill(self, cx, y, s, stroke='line', fill='card', color='text', size=14, extra=''):
        w = len(s) * size * .61 + 22
        self.add(f'<g {extra}><rect x="{cx - w / 2:.1f}" y="{y}" width="{w:.1f}" height="{size + 13}" rx="{(size + 13) / 2}" fill="{self.k[fill]}" stroke="{self.k[stroke]}"/>'
                 f'<text x="{cx}" y="{y + size + 4}" font-size="{size}" text-anchor="middle" class="m" fill="{self.k[color]}">{escape(s)}</text></g>')

    def flow(self, d, color='hub', delay=0, extra=''):
        """A quiet rail with dashes that travel along it."""
        self.add(f'<g {extra}><path d="{d}" fill="none" stroke="{self.k["line"]}" stroke-width="3"/>'
                 f'<path d="{d}" class="f" style="animation-delay:-{delay}s" fill="none" stroke="{self.k[color]}" stroke-width="3" stroke-linecap="round" stroke-dasharray="10 18"/></g>')

    def mark(self, x, y, size):
        s, k = size / 32, self.k
        edge = ''.join(f'M16 16 {a} {b}' for a, b, _ in NODES)
        dots = ''.join(f'<circle cx="{a}" cy="{b}" r="{r}" fill="{k["ink"]}"/>' for a, b, r in NODES)
        self.add(f'<g transform="translate({x} {y}) scale({s})"><path d="{edge}" fill="none" stroke="{k["ink"]}" stroke-width="2.7" stroke-linecap="round"/>'
                 f'<circle class="p" cx="16" cy="16" r="9.4" fill="none" stroke="{k["hub"]}" stroke-width="2.1" stroke-opacity=".32"/>{dots}'
                 f'<circle cx="16" cy="16" r="5.27" fill="{k["hub"]}"/></g>')

    def save(self, name, css=''):
        style = (f'text{{font-family:{SANS}}}.m{{font-family:{MONO}}}'
                 '@media (prefers-reduced-motion:no-preference){'
                 '.f{animation:f 1.6s linear infinite}@keyframes f{to{stroke-dashoffset:-28}}'
                 '.p{animation:p 3s ease-in-out infinite}@keyframes p{50%{stroke-opacity:.75}}' + css + '}')
        with open(os.path.join(OUT, name), 'w', encoding='utf-8') as f:
            f.write(f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {self.w} {self.h}" role="img" aria-labelledby="t d">'
                    f'<title id="t">{escape(self.title)}</title><desc id="d">{escape(self.desc)}</desc><style>{style}</style>'
                    f'<rect width="{self.w}" height="{self.h}" rx="20" fill="{self.k["bg"]}"/>' + '\n'.join(self.b) + '</svg>\n')


def how(k):
    s = Svg(k, 1200, 500, 'How GraphLume works',
            'Source code, compiler facts and Git history are indexed into one local code graph. Agents, the command line, the web portal, CI and scripts all ask that graph.')
    s.text(40, 50, 'WHAT IT READS', 14, 'mute', 700, extra='letter-spacing="1.5"')
    s.text(600, 50, 'WHAT IT BUILDS', 14, 'mute', 700, 'middle', extra='letter-spacing="1.5"')
    s.text(1160, 50, 'WHO CAN ASK', 14, 'mute', 700, 'end', extra='letter-spacing="1.5"')
    left = [('Source code', '202 languages, tree-sitter'), ('Compiler facts', 'Go type checker, SCIP'), ('Git history', 'changes and owners'), ('Test coverage', 'your own reports')]
    for i, (a, b) in enumerate(left):
        y = 74 + i * 99
        s.flow(f'M300 {y + 40}C370 {y + 40} 350 270 418 270', delay=i * .4)
        s.card(40, y, 260, 80)
        s.text(62, y + 34, a, 19, weight=650)
        s.text(62, y + 59, b, 15, 'mute')
    right = [('AI agents', 'MCP'), ('Command line', '--json'), ('Web portal', 'graphlume ui'), ('Pull requests', 'CI action'), ('Scripts', 'REST API')]
    for i, (a, b) in enumerate(right):
        y = 74 + i * 79
        s.flow(f'M782 270C850 270 830 {y + 31} 900 {y + 31}', delay=i * .3)
        s.card(900, y, 260, 62)
        s.text(922, y + 38, a, 18, weight=650)
        s.text(1140, y + 37, b, 14, 'text', anchor='end', mono=True)
    s.card(418, 74, 364, 378, 'hub', 2.5)
    s.mark(560, 98, 80)
    s.text(600, 216, 'One local code graph', 25, weight=700, anchor='middle')
    s.text(600, 244, 'calls, routes, tables, events, tests', 16, 'mute', anchor='middle')
    s.add(f'<path d="M446 270H754" stroke="{k["line"]}"/>')
    rows = [('exact', 'a compiler proved it', 'hub', '', 4), ('high', 'a stated type or import', 'ink', '', 3), ('medium', 'scope and package', 'mute', '9 6', 3), ('low', 'a matching name', 'mute', '2 7', 3)]
    for i, (a, b, c, dash, w) in enumerate(rows):
        y = 300 + i * 31
        s.add(f'<path d="M450 {y - 5}H494" stroke="{k[c]}" stroke-width="{w}" stroke-linecap="round" stroke-dasharray="{dash or "none"}"/>')
        s.text(510, y, a, 16, 'text' if a == 'exact' else 'ink', 600, mono=True)
        s.text(592, y, b, 16, 'mute')
    s.pill(600, 412, 'stays in .graphlume/', 'soft', 'soft', 'text', 14)
    return s


def hub(k):
    s = Svg(k, 1200, 500, 'One portal for every repository',
            'Several indexed repositories attach to one local portal on one port. A repository can be attached or detached at any time and its index is untouched. The portal joins calls that cross repositories.')
    s.text(40, 50, 'YOUR REPOSITORIES', 14, 'mute', 700, extra='letter-spacing="1.5"')
    s.text(600, 50, 'ONE PORTAL', 14, 'mute', 700, 'middle', extra='letter-spacing="1.5"')
    s.text(1160, 50, 'ANSWERS ACROSS THEM', 14, 'mute', 700, 'end', extra='letter-spacing="1.5"')
    for i, n in enumerate(['billing-web', 'checkout-api', 'payments-core', 'ledger']):
        y, last = 74 + i * 82, i == 3
        d = f'M310 {y + 32}C380 {y + 32} 360 236 430 236'
        if last:
            s.add(f'<path d="{d}" fill="none" stroke="{k["mute"]}" stroke-width="2" stroke-dasharray="3 8"/>')
        s.flow(d, delay=i * .4, extra='class="j"' if last else '')
        s.card(40, y, 270, 64)
        s.text(62, y + 39, n, 18, weight=600, mono=True)
        if last:
            s.add(f'<circle cx="284" cy="{y + 32}" r="6" fill="none" stroke="{k["mute"]}" stroke-width="2"/>')
        s.add(f'<circle cx="284" cy="{y + 32}" r="7" fill="{k["hub"]}" {"class=" + chr(34) + "j" + chr(34) if last else ""}/>')
    s.card(430, 74, 340, 310, 'hub', 2.5)
    s.mark(565, 96, 70)
    s.text(600, 202, 'graphlume ui', 25, weight=700, anchor='middle', mono=True)
    s.text(600, 230, 'one process, one port', 16, 'mute', anchor='middle')
    for i, v in enumerate(['Map', 'Impact', 'Flow', 'Risk', 'Routes', 'Tables', 'Events', 'Estate']):
        s.pill(480 + (i % 4) * 80, 256 + (i // 4) * 38, v, 'line', 'bg', 'ink', 13)
    s.text(600, 360, 'read-only, 127.0.0.1 only', 15, 'text', 600, 'middle')
    right = [('Who calls this endpoint?', 'billing-web \u2192 checkout-api', 'POST /v1/payments'),
             ('Who uses this library?', 'checkout-api \u2192 payments-core', 'Go module calls'),
             ('What breaks elsewhere?', 'impact across every member', 'each link graded')]
    for i, (a, b, c) in enumerate(right):
        y = 74 + i * 107
        s.flow(f'M770 236C830 236 810 {y + 48} 860 {y + 48}', delay=i * .5)
        s.card(860, y, 300, 96)
        s.text(880, y + 30, a, 17, weight=650)
        s.text(880, y + 55, b, 14, 'text', mono=True)
        s.text(880, y + 79, c, 14, 'mute')
    s.card(40, 412, 1120, 62, 'line')
    for x, c, t in ((66, 'graphlume ui attach ledger', 'add it'), (420, 'graphlume ui detach ledger', 'remove it, keep the index'), (920, 'graphlume ui projects', 'list')):
        s.text(x, 449, c, 15, 'text', 600, mono=True)
        s.text(x + len(c) * 9.05 + 12, 449, t, 15, 'mute')
    return s


def loop(k):
    s = Svg(k, 1200, 250, 'A safer change, from task to pull request',
            'Five steps: scope the task, check its impact, edit, verify the finished change, and report on the pull request.')
    steps = [('Scope', 'scope', 'Files to read,', 'tests to run'), ('Impact', 'impact', 'What the change', 'can break'), ('Edit', 'your agent', 'The index updates', 'as files change'),
             ('Verify', 'verify', 'Broken callers', 'and rules'), ('Review', 'pr-impact', 'A report on the', 'pull request')]
    for i, (a, c, l1, l2) in enumerate(steps):
        x = 30 + i * 234
        if i < 4:
            s.flow(f'M{x + 204} 135H{x + 234}', delay=i * .3)
        s.card(x, 30, 204, 190)
        s.card(x, 30, 204, 190, 'hub', 3, r=14, extra=f'fill-opacity="0" class="s" style="animation-delay:{i * 1.4}s" stroke-opacity="0"')
        s.add(f'<circle cx="{x + 34}" cy="70" r="15" fill="{k["soft"]}"/>')
        s.text(x + 34, 76, str(i + 1), 16, 'text', 700, 'middle')
        s.text(x + 60, 77, a, 21, weight=700)
        s.text(x + 20, 124, c, 17, 'text', 600, mono=True)
        s.text(x + 20, 164, l1, 16, 'mute')
        s.text(x + 20, 188, l2, 16, 'mute')
    return s


for theme, kit in KIT.items():
    how(kit).save(f'flow-{theme}.svg')
    hub(kit).save(f'portal-hub-{theme}.svg', '.j{animation:j 7s ease-in-out infinite}@keyframes j{0%,45%{opacity:1}55%,90%{opacity:0}100%{opacity:1}}')
    loop(kit).save(f'change-loop-{theme}.svg', '.s{animation:s 7s ease-in-out infinite}@keyframes s{0%{stroke-opacity:0}6%,18%{stroke-opacity:1}26%,100%{stroke-opacity:0}}')
