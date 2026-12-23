# Accessibility notes of the web panel

Target: WCAG 2.2 level AA, in the light and the dark theme. Checked for
keyboard, screen reader and contrast.

## What is checked, and how to repeat it

- **In the test suite** (`make test-web`): `web/src/a11y.test.tsx` runs axe-core
  on the main screens and on a dialog, and tests the skip link, the focus after
  a navigation and the note of the one-time key window. jsdom has no layout, so
  colors and target sizes are not decided there.
- **In a real browser, in CI and locally** (`make test-browser`, see "Browser
  checks" below): axe-core with the contrast rule on, every screen and dialog,
  both themes, 1280 and 390 px.
- **By hand, keyboard only**: Tab and Shift+Tab through the rail, the list
  of the APIs, the forms and every dialog; Enter and Space on buttons; arrows and
  Enter in the theme menu; Escape in dialogs. A focus ring has to be visible
  everywhere, dialogs keep the focus inside and give it back, and the
  one-time key window stays open on Escape and says so.
- **Screen reader semantics**: read the accessibility tree
  (`locator.ariaSnapshot()`) of each page: one `h1`, landmarks, names of icon
  buttons, status carried by text, not by the color of a dot only. A real
  screen reader was not used.
- **Contrast**: ratios of the Menta tokens of `web/src/styles/tokens.css`, in
  both modes, computed with the WCAG formula by `tokens.test.ts` (4.5:1 text,
  3:1 borders of controls and focus rings); and the colors as the browser draws
  them, by axe in the browser checks.
- **Other**: no horizontal scroll at 320 px, at 200% zoom and with the text
  spacing of WCAG 1.4.12; interactive targets of 24 px at least;
  `prefers-reduced-motion` stops transitions.

## Browser checks

`web/e2e-browser/` (Playwright Test, headless Chromium) runs against the built
panel with the mock API: `npm run build:mock` builds it into `web/dist-mock`
(the mocks are in it only for `--mode mock`; the embedded `web/dist` never has
them) and `vite preview` serves it.

Run it:

```sh
cd web && npx playwright install chromium   # once
make test-browser                           # build, serve, run, screenshots
```

It is not part of `make test` or `make lint`, so those need no browser. A
different Chromium build than the one this Playwright wants (an older cache,
say) can be used with `CHROMIUM_PATH=/path/to/chrome make test-browser`.
Screenshots are written to `web/screenshots/<theme>-<width>/`, the report to
`web/playwright-report/` (CI only) and the traces of failures to
`web/test-results/`. In CI it is the job `Browser` of `ci.yml`, run only when a
pull request touches `web/`, `docs/design/` or the workflow (the job
`Browser changes` decides; a skipped `Browser` counts as passed). It uploads the
screenshots as the artifact `browser-screenshots` on every run, and the report
and traces as `browser-report` on failure.

What it checks, on every one of 41 screens and states, in the dark and the
light theme, at 1280 and 390 px (`screens.spec.ts`; 164 runs):

- axe-core with the WCAG 2.0, 2.1 and 2.2 A/AA rules **and the color-contrast
  rule on**, over the whole page, dialogs included. Any violation fails.
- no `console.error`, warning or uncaught error, and no request to another
  origin than the preview (no CDN font or script).
- the screen is the one asked for: the list with what needs a person
  next to it; an API ready, Public, stopped, waiting, deleting, a draft and a
  draft in conflict; its settings, its YAML and the Keys of a Consumer;
  the address change preparing, verifying and failed; the Consumers with Keys in
  every state; History; No access; Signed out; Sign-in required; Varco not
  available; not found; read-only views; and the dialogs (new API, refused
  name, new Consumer, create Key, a new Key shown once, revoke, grant access,
  add key, delete, withdraw).
- the access request screens (`access-requests.spec.ts`), as Dana, a Developer,
  and Omar, an approver: the catalog and its APIs (granted, pending, rejected,
  Public, to ask for) with the form that asks for access (refused name, name in
  use, request sent), My applications (Keys in every state, the limit reached,
  approved without a Key, create Key, new Key shown once, revoke, withdraw),
  Requests (to decide, asked before, answered, search, approve and reject
  dialogs) and the
  owner and Key limit of the Consumers with the Edit dialog. These also check
  that the page does not scroll sideways, and on a phone that Approve and
  Reject are inside the screen and at least 24 px.

The keyboard flows (`keyboard.spec.ts`) use no pointer after the first
address: create an API, fill its settings, save, deploy, add a Key (shown
once), close the window and revoke the Key, each control reached with Tab and
activated with Enter or typed into; ask for access in the catalog, approve in
Requests, create a Key in My applications (shown once) and revoke it (the mock
starts from its example data on every scenario, so each person acts on the
example requests and applications, and an approval is the mock's `decide`: the
controller does not run); and the choice of the theme in its menu,
kept after a reload. `rail-contrast.spec.ts` applies the WCAG formula to
the items of the rail, which axe answers "incomplete" for (the count is
drawn over the link).

Known limits of the browser checks:

- One browser engine (Chromium), no Firefox or WebKit; no real screen reader.
- The mock API, not the backend: the real answers, delays and errors are
  covered by the Go and cluster tests. The mocked state is lost on reload.
- Transitions are off (`reducedMotion`), so that axe reads final colors, not a
  blend; the motion itself is not checked. Hover and focus colors are not
  measured; the focus ring is checked by `tokens.test.ts`.
- axe cannot decide the contrast of decorative glyphs (`aria-hidden`, no text)
  nor of text drawn over another element: those are "incomplete", not
  violations, and only the items of the rail are measured by hand.
- Screenshots are saved, never compared: a comparison needs a fixed machine.
- 320 px, 200% zoom and the text spacing of WCAG 1.4.12 are still manual.
- The tests of `vitest` pick only `src/**/*.test.*`: the `e2e-browser` files
  are Playwright's.

## Decisions

- Borders of fields, selects and outline buttons use `--control-border`
  (Tailwind `border-input`), darker than the decorative `--border` so that they
  reach 3:1. Focus rings are solid, in the accent color.
- The skip link and a focus on the new page's title after a navigation (not
  after a search or when the settings of an API open) replace the loss of focus of a single-page
  app.
- An API has no tabs: its page, its settings (Edit) and its YAML are links with
  their own addresses.
- The gate drawn for each state is a decoration (`aria-hidden`): the word of the
  state is always written next to it, so neither its shape nor its color is
  needed to know it. Its dot runs twice when an API opens, and not at all with
  `prefers-reduced-motion`.

## Known limits

- An action the person may not do is a disabled button with a `title`. A
  disabled button is not reached by Tab, so the reason is seen with the mouse
  or in the reading mode of a screen reader; the rail says "Read-only
  access" in text.
- Menu items (theme) show the focus with a ring and a background, as Radix
  moves the focus there.
