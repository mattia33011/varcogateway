# Menta light

The design has Menta in a dark mode only. The panel has a light mode as well
(issue #78), made here. It is the block `[data-theme="menta-light"]` of
[tokens.css](tokens.css). The dark mode is `[data-theme="menta"]`, unchanged.

## Choices

- **Same roles.** Every token of the dark block has a counterpart with the same
  name and the same job, so a component reads one variable and both modes work.
  The test `web/src/styles/tokens.test.ts` fails if the two blocks do not have
  the same tokens.
- **Surfaces** keep the order of the dark set (the page is the base, the sidebar
  a step away from it, cards on top) and have a slight green tint (hue about
  140 degrees, saturation under 20%): `--bg #F1F6F2`, `--sidebar #E7EFE9`,
  `--surface #FAFCFB`, `--surface-raised`/`--input #FFFFFF`. Code is a little
  darker than the page (`--code-bg #E9F1EC`), as it is in the dark mode.
- **Text** is near black with a green cast, not grey: `--text #0E1912`, then
  `--text-2`, `--text-3`, `--text-muted #526158` in steps. `--text-muted` is
  at least 5.4:1 on every surface.
- **Accent.** The dark accent `#4ADE9B` is 1.3:1 on white, useless for text. The
  light accent is the same mint hue, darker: `--accent #097345` (4.9:1 to 5.9:1
  on every surface, so it works as text, link, focus ring and filled button),
  `--accent-hover #075C37` (darker on hover, where the dark mode goes lighter).
  `--on-accent #FFFFFF` on it is 5.9:1 (8.1:1 on hover).
  `--accent-text #1F5C40` is the quiet text inside a mint box.
- **Soft tints** (`--accent-soft`, `--warning-soft`, `--danger-soft`,
  `--badge-*-bg`, `--avatar-bg`) are pale versions of the hue, and the text on
  them is the dark version of the hue: warning `#8F5700` (amber, kept dark so
  that it is 5:1 on the pale amber), danger `#A61E1E` for text and `#C42B2B`
  for the square mark, Protected badge `#2F4BA8` on `#E1E8FB`.
- **Borders.** `--border`, `--border-subtle` are the hairlines of the design:
  green-grey, light, not meant to be read as lines (see below).
- **`--code-strong`** is `#000000`: the emphasis in code is stronger than the
  text, as the white is in the dark mode.
- **Logo.** The mark uses the tokens (left bar `--text`, right bar and dot
  `--accent`) so it follows both modes. The favicon is a file and cannot read
  them: it uses the colors of the design's own light and dark marks
  (`varco-mark-menta-*.svg`) and switches with the system setting.

## What was added to the design (both modes)

`--control-border`: the border of inputs, selects and outlined buttons. The
design draws them with `--border`, which is 1.2:1 on the surface: the field
cannot be told from the page (WCAG 1.4.11 asks 3:1). Dark `#6B7789` (3.9:1 to
4.4:1), light `#6F8076` (3.5:1 to 4.2:1). `--border` stays for cards and
hairlines. The Tailwind color `input` is this token.

`--rail`, `--rail-hover`, `--on-rail`: the navigation of the panel is a mint
rail, `#4ADE9B` in both modes, with dark text (11:1). The mark sits on it in a
dark tile: its left bar is white, and white on mint is 1.7:1.

`--row-current`: the open row of a list. Dark `#1C2430`, light `#D8EFE2`.

## What was not changed in the dark tokens

No dark token of the design had to be corrected: text, accent, warning, danger
and the badges reach 4.5:1 on the surfaces they are used on (tightest:
`--text-muted` on `--row-hover`, 5.77:1). The original values are all still
those of the design.

## Pairs not held to 3:1

`--border`, `--border-subtle`, `--track`, `--accent-border`, `--danger-border`,
`--danger-btn-border` and the tints are not tested at 3:1. Cards, notices and
buttons that carry a text name are identified by the text (tested at 4.5:1) and
not by their edge, so WCAG 1.4.11 does not ask for the edge; making them 3:1
would draw every card with heavy lines, which the design does not have. The
controls that have no text in them (fields) use `--control-border`.

## Keeping the copies in step

`web/src/styles/tokens.css` is the copy the panel imports. The design file stays
the reference. `tokens.test.ts` compares both blocks of the panel's copy with
`docs/design/tokens.css` value by value (a list of deliberate corrections of
the dark mode, now empty, is kept in the test) and checks the contrast of every
pair in both modes. To change a color: change it in both files, run the tests.
