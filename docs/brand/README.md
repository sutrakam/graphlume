# GraphLume brand kit

GraphLume is a Sutrakam tool, and its brand is the one in the Sutrakam kit
([sutrakam/.github](https://github.com/sutrakam/.github), `assets/card-graphlume-*.png`).
These SVGs are drawn from that kit and come from one script, so they agree with each other:

    python3 -I scripts/brand/generate.py docs/brand

Edit the script, not the SVGs. `internal/portal/brand_test.go` fails when the portal, its
favicon or Studio stop matching these files.

## Files

| File | What it is | Where it is used |
|---|---|---|
| `graphlume-mark.svg` | The mark; follows the system's light or dark setting | Portal and Studio favicon (byte for byte) |
| `graphlume-mark-light.svg`, `-dark.svg` | The mark for a known background | Docs, slides |
| `graphlume-wordmark-light.svg`, `-dark.svg` | `graphlume`, lowercase, monoline | Next to the mark when it is not a lockup |
| `graphlume-lockup-light.svg`, `-dark.svg` | Mark and wordmark together | README header, website, social posts |
| `graphlume-app-icon.svg` | The dark mark on navy, 512 × 512 | Marketplaces, avatars, app stores |
| `graphlume-card-light.svg`, `-dark.svg` | The 1200 × 480 card | Org profile, link previews |
| `colors.json` | The colours below | Anything that needs them as data |

## The mark

Four ink nodes in an X, joined through a teal hub with a halo ring. It has no
tile: on a coloured or busy ground use the app icon instead.

- Clear space: half the mark's width on every side.
- Smallest size: 16 px (favicon). Below 24 px the halo may disappear; the hub and nodes must not.
- Do not recolour the nodes, rotate the mark, add a tile, outline, shadow or gradient.

## Colours

| Role | Light | Dark | Notes |
|---|---|---|---|
| Hub (the mark's teal) | `#0e9f8e` | `#2dd4bf` | A graphic colour: 3.3:1 on white, so never for text in light |
| Ink (nodes, wordmark) | `#12142a` | `#eceef6` | |
| Text teal (links, buttons) | `#0a7468` | `#2dd4bf` | `#0a7468` is 5.5:1 on white |
| Ground | `#ffffff` | `#0c0e1a` | |
| Sheet | `#ffffff` | `#141728` | |
| Sutrakam (parent) | `#f5a524` | `#f5a524` | The parent brand only, never a GraphLume accent |

Green, yellow and red mean state (healthy, caution, error) and are not brand colours.

## The wordmark

Always lowercase: `graphlume`. In running text the product is GraphLume.
The wordmark is drawn as strokes, not set in a font, so it looks the same
everywhere; the portal header sets `graphlume` in the system face as a stand-in.
