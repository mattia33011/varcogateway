# The website of Varco

The landing page and the documentation, at <https://mattia33011.github.io/varcogateway/>.
This branch holds the website alone and is not merged into `main`.

- `src/`: the landing page, the template of the documentation, the styles and the script.
- `pages.mjs`: which Markdown of `main` becomes which page.
- `build.mjs`: builds `dist/`.
- `publish.sh`: publishes it.

To see it, with a checkout of `main` in another folder:

```sh
npm ci
VARCO_DIR=../varcogateway npm run dev   # http://localhost:4321
```

## Publishing

`publish.sh` builds the site and puts it on the branch `release`, which GitHub Pages serves together with the Helm
repository. It runs:

- on a push to this branch, for a change of the site itself;
- at the end of a stable release of Varco (`release.yml` in `main`), with the documentation of that version.

Both use the documentation of the last stable version in the Helm repository (of `main` before the first one). So a
change of the documentation in `main` goes online with the next release.
