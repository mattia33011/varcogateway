# The website of Varco

The landing page and the documentation, at <https://mattia33011.github.io/varcogateway/>.
This branch holds the website alone and is not merged into `main`.

- `src/`: the landing page, the template of the documentation, the styles and the script.
- `pages.mjs`: which Markdown of `main` becomes which page.
- `build.mjs`: builds `dist/`.

To see it, with a checkout of `main` in another folder:

```sh
npm ci
VARCO_DIR=../varcogateway npm run dev   # http://localhost:4321
```

A push to this branch publishes it to the branch `release`, which GitHub Pages serves together with the Helm
repository. The text of the documentation is changed in `main`: then run the last run of the workflow again.
