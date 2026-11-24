# GraphLume Studio mock

The design specification for Studio: 22 boards plus 4 components, as authored on the "GraphLume Studio — Enterprise UX Mock" canvas. Sample data is fictional.

- `*.dc.html`: one file per board. Markup and copy are the spec.
- `studio.css`: the design tokens and the spacing system (4, 8, 12, 16, 24, 32).
- `canvas.json`: board positions.

The files need the canvas runtime to render (`support.js`, not included). To view them, load the canvas artifact, or serve this folder with that file beside it.

Purple "New backend" and amber "Partial" tags on the boards are design annotations. They are not shipped UI. See `docs/internal/studio-ui-implementation-plan.md`.
