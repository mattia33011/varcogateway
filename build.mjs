// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Builds the website into dist/: the landing page (src/index.html) and the
// documentation, made from the Markdown of the repository (pages.mjs). Links are
// relative, so the site works under any path. VARCO_DIR is a checkout of a version of Varco; by
// default the folder varco/ next to this file.
//
//   node build.mjs           build once
//   node build.mjs --serve   build, serve on http://localhost:4321, build again on a change

import { cpSync, existsSync, mkdirSync, readFileSync, rmSync, watch, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { dirname, extname, join, normalize, posix, relative, resolve as resolvePath } from "node:path";
import { fileURLToPath } from "node:url";
import hljs from "highlight.js/lib/core";
import bash from "highlight.js/lib/languages/bash";
import yaml from "highlight.js/lib/languages/yaml";
import MarkdownIt from "markdown-it";
import { groups, skipped } from "./pages.mjs";

const here = dirname(fileURLToPath(import.meta.url));
const repo = resolvePath(process.env.VARCO_DIR ?? join(here, "varco"));
const dist = join(here, "dist");
const github = "https://github.com/mattia33011/varcogateway";
// Where the site is served: search engines want whole addresses.
const site = "https://mattia33011.github.io/varcogateway/";
// The version of the documentation, for the links to its files on GitHub.
const ref = process.env.DOCS_REF ?? "main";

if (!existsSync(join(repo, "README.md"))) {
  console.error(`No checkout of main in ${repo}: set VARCO_DIR to one.`);
  process.exit(1);
}

hljs.registerLanguage("bash", bash);
hljs.registerLanguage("yaml", yaml);
const languages = { sh: "bash", bash: "bash", yaml: "yaml" };

const escape = (text) =>
  text.replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]);

const md = new MarkdownIt({
  highlight: (code, name) =>
    languages[name] ? hljs.highlight(code, { language: languages[name] }).value : escape(code),
});
md.renderer.rules.table_open = () => '<div class="table" tabindex="0"><table>';
md.renderer.rules.table_close = () => "</table></div>";

/** The text of a heading without its markup. */
const plain = (inline) =>
  inline.children.filter((t) => t.type === "text" || t.type === "code_inline").map((t) => t.content).join("");

/** The anchor GitHub gives to a heading. */
const slugify = (text) =>
  text.toLowerCase().replace(/[^\p{L}\p{N}\s_-]/gu, "").trim().replace(/\s/g, "-");

/** Reads a file, gives its headings their anchors, and cuts it at the second level. */
function parse(file) {
  const tokens = md.parse(readFileSync(join(repo, file), "utf8"), {});
  const sections = [{ title: "", anchors: [], tokens: [] }];
  const seen = new Map();
  tokens.forEach((token, i) => {
    if (token.type === "heading_open") {
      const text = plain(tokens[i + 1]);
      const base = slugify(text);
      const count = seen.get(base) ?? 0;
      seen.set(base, count + 1);
      token.attrSet("id", count ? `${base}-${count}` : base);
      if (token.tag === "h2") sections.push({ title: text, anchors: [], tokens: [] });
      sections.at(-1).anchors.push(token.attrGet("id"));
    }
    sections.at(-1).tokens.push(token);
  });
  return sections;
}

function has({ file, section }) {
  return existsSync(join(repo, file)) && (section === undefined || parse(file).some((s) => s.title === section));
}

function readPages() {
  const files = new Map();
  const pages = groups.flatMap((group) =>
    // A page that older versions do not have, for its file or its section, says since which one it is there.
    group.pages.filter((page) => !page.since || has(page)).map((page) => {
      if (!files.has(page.file)) files.set(page.file, parse(page.file));
      const all = files.get(page.file);
      const sections = page.section === undefined ? all : all.filter((s) => s.title === page.section);
      if (!sections.length) throw new Error(`${page.file} has no section "${page.section}"`);
      if (!page.head || !page.description) throw new Error(`${page.slug} lacks its head or description in pages.mjs`);
      return { ...page, group: group.title, title: page.title ?? page.section, sections };
    }),
  );
  for (const [file, sections] of files) {
    const shown = pages.filter((p) => p.file === file).flatMap((p) => p.sections);
    for (const section of sections) {
      const empty = section.title === "" && section.tokens.length <= 6;
      if (!shown.includes(section) && !empty && !skipped[file]?.includes(section.title)) {
        throw new Error(`${file}: no page shows "${section.title}". Add it to pages.mjs in the branch website.`);
      }
    }
  }
  return pages;
}

/** Turns a link of the Markdown into one of the site, or of GitHub when no page has it. */
function resolve(href, page, pages) {
  if (/^[a-z]+:/i.test(href)) return href;
  const [path, anchor] = href.split("#");
  const file = path ? posix.normalize(posix.join(posix.dirname(page.file), path)) : page.file;
  if (!existsSync(join(repo, file))) throw new Error(`${page.file}: the link ${href} goes nowhere`);
  const candidates = pages.filter((p) => p.file === file);
  const target = anchor
    ? candidates.find((p) => p.sections.some((s) => s.anchors.includes(anchor)))
    : candidates[0];
  if (target) {
    // The heading that became the title of the page has no anchor there.
    const top = !anchor || (target.section !== undefined && target.sections[0].anchors[0] === anchor);
    return target === page && !top ? `#${anchor}` : `../${target.slug}/${top ? "" : `#${anchor}`}`;
  }
  return `${github}/blob/${ref}/${file}${anchor ? `#${anchor}` : ""}`;
}

/** Copies a picture of the repository beside the other assets, and gives its address there. */
function picture(src, page) {
  if (/^[a-z]+:/i.test(src)) return src;
  const file = join(repo, dirname(page.file), src);
  if (!existsSync(file)) throw new Error(`${page.file}: the picture ${src} is not there`);
  cpSync(file, join(dist, "assets", posix.basename(src)));
  return `../../assets/${posix.basename(src)}`;
}

function renderPage(page, pages) {
  let tokens = page.sections.flatMap((s) => s.tokens);
  // The first heading is the title of the page, written by the template.
  if (tokens[0]?.type === "heading_open") tokens = tokens.slice(3);
  const lift = page.section ? 1 : 0;
  const contents = [];
  tokens = tokens.map((token, i) => {
    if (token.type === "heading_open" || token.type === "heading_close") {
      const tag = `h${Number(token.tag[1]) - lift}`;
      if (token.type === "heading_open" && tag === "h2") {
        contents.push({ id: token.attrGet("id"), text: plain(tokens[i + 1]) });
      }
      return Object.assign(Object.create(Object.getPrototypeOf(token)), token, { tag });
    }
    for (const child of token.children ?? []) {
      if (child.type === "link_open") child.attrSet("href", resolve(child.attrGet("href"), page, pages));
      if (child.type === "image") child.attrSet("src", picture(child.attrGet("src"), page));
    }
    return token;
  });
  return { body: md.renderer.render(tokens, md.options, {}), contents };
}

/** What the search looks in: one entry for each part of a page under a heading. */
function searchEntries(page) {
  const entries = [{ page: page.title, url: `${page.slug}/`, title: "", text: "" }];
  // The first heading is the title of the page.
  const tokens = page.sections.flatMap((s) => s.tokens);
  const first = tokens[0]?.type === "heading_open" ? 3 : 0;
  tokens.slice(first).forEach((token, i, all) => {
    if (token.type === "heading_open") {
      const title = plain(all[i + 1]);
      entries.push({ page: page.title, url: `${page.slug}/#${token.attrGet("id")}`, title, text: "" });
    } else if (token.type === "inline" && all[i - 1]?.type !== "heading_open") {
      const text = token.children.map((t) => (/break$/.test(t.type) ? " " : t.content)).join("");
      entries.at(-1).text += `${text} `;
    } else if (token.type === "fence") {
      entries.at(-1).text += `${token.content} `;
    }
  });
  return entries.filter((e) => e.title === "" || e.text !== "").map((e) => ({ ...e, text: e.text.replace(/\s+/g, " ").trim() }));
}

const fill = (template, values) =>
  template.replace(/\{\{(\w+)\}\}/g, (_, name) => {
    if (!(name in values)) throw new Error(`the template asks for ${name}`);
    return values[name];
  });

function write(path, text) {
  mkdirSync(dirname(join(dist, path)), { recursive: true });
  writeFileSync(join(dist, path), text);
}

export function build() {
  const src = (name) => readFileSync(join(here, "src", name), "utf8");
  const pages = readPages();
  rmSync(dist, { recursive: true, force: true });

  const template = src("docs.html");
  pages.forEach((page, i) => {
    const { body, contents } = renderPage(page, pages);
    const nav = groups
      .map((group) => {
        const links = pages
          .filter((p) => p.group === group.title)
          .map((p) => `<li><a href="../${p.slug}/"${p === page ? ' aria-current="page"' : ""}>${escape(p.title)}</a></li>`)
          .join("");
        return `<p>${group.title}</p><ul>${links}</ul>`;
      })
      .join("");
    const step = (p, label, name) =>
      p ? `<a class="${name}" href="../${p.slug}/"><span>${label}</span><b>${escape(p.title)}</b></a>` : "";
    write(
      `docs/${page.slug}/index.html`,
      fill(template, {
        root: "../../",
        site,
        url: `${site}docs/${page.slug}/`,
        title: escape(page.title),
        head: escape(page.head),
        description: escape(page.description),
        breadcrumbs: JSON.stringify({
          "@context": "https://schema.org",
          "@type": "BreadcrumbList",
          itemListElement: [["Varco", site], ["Documentation", `${site}docs/${pages[0].slug}/`], [page.title, `${site}docs/${page.slug}/`]]
            .slice(0, page === pages[0] ? 2 : 3)
            .map(([name, item], n) => ({ "@type": "ListItem", position: n + 1, name, item })),
        }).replace(/</g, "\\u003c"),
        version: ref === "main" ? "Unreleased" : `Version ${escape(ref.replace(/^v/, ""))}`,
        nav,
        body,
        contents: contents.length > 1
          ? `<details class="contents" data-narrow="1180" open><summary>On this page</summary><nav aria-label="On this page"><p>On this page</p><ul>${contents.map((c) => `<li><a href="#${c.id}">${escape(c.text)}</a></li>`).join("")}</ul></nav></details>`
          : "",
        source: `${github}/blob/${ref}/${page.file}`,
        steps: step(pages[i - 1], "Previous", "previous") + step(pages[i + 1], "Next", "next"),
      }),
    );
  });
  write("docs/search.json", JSON.stringify(pages.flatMap(searchEntries)));
  write("docs/index.html", `<!doctype html><html lang="en"><meta charset="utf-8"><title>Varco docs</title><link rel="canonical" href="${site}docs/${pages[0].slug}/"><meta http-equiv="refresh" content="0; url=${pages[0].slug}/"><a href="${pages[0].slug}/">Varco docs</a></html>\n`);
  write("index.html", src("index.html"));
  // GitHub Pages serves it at any address that is not there: its links are whole.
  write("404.html", fill(src("404.html"), { site }));
  const addresses = [site, ...pages.map((page) => `${site}docs/${page.slug}/`)];
  write("sitemap.xml", `<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n${addresses.map((a) => `  <url><loc>${a}</loc></url>\n`).join("")}</urlset>\n`);
  cpSync(join(here, "src/og.png"), join(dist, "assets/og.png"));
  // The icon of the Helm chart: its Chart.yaml in `main` has this address.
  cpSync(join(here, "src/icon.svg"), join(dist, "assets/icon.svg"));
  const hub = src("artifacthub-repo.yml");
  if (!/^repositoryID: [0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/m.test(hub)) throw new Error("src/artifacthub-repo.yml lacks the repositoryID that Artifact Hub gives");
  write("artifacthub-repo.yml", hub);
  for (const name of ["style.css", "site.js"]) write(`assets/${name}`, src(name));
  cpSync(join(repo, "web/public/favicon.svg"), join(dist, "assets/favicon.svg"));
  for (const font of ["inter", "jetbrains-mono", "space-grotesk"]) {
    const name = `${font}-latin-wght-normal.woff2`;
    cpSync(join(here, "node_modules/@fontsource-variable", font, "files", name), join(dist, "assets", name));
    cpSync(join(here, "node_modules/@fontsource-variable", font, "LICENSE"), join(dist, "assets", `${font}-LICENSE.txt`));
  }
  console.log(`built ${pages.length} pages of documentation and the landing page`);
}

function serve(port) {
  const types = { ".html": "text/html; charset=utf-8", ".css": "text/css", ".js": "text/javascript", ".json": "application/json", ".svg": "image/svg+xml", ".woff2": "font/woff2", ".txt": "text/plain" };
  createServer((request, response) => {
    let path = normalize(decodeURIComponent(new URL(request.url, "http://localhost").pathname));
    if (path.endsWith("/")) path += "index.html";
    const file = join(dist, path);
    if (relative(dist, file).startsWith("..") || !existsSync(file) || !extname(file)) {
      response.writeHead(404).end("Not found");
      return;
    }
    response.writeHead(200, { "content-type": types[extname(file)] ?? "application/octet-stream" }).end(readFileSync(file));
  }).listen(port, "localhost", () => console.log(`http://localhost:${port}`));
  let timer;
  const again = () => {
    clearTimeout(timer);
    timer = setTimeout(() => {
      try {
        build();
      } catch (error) {
        console.error(error.message);
      }
    }, 150);
  };
  watch(join(here, "src"), again);
  for (const file of new Set(groups.flatMap((g) => g.pages.map((p) => p.file)))) watch(join(repo, file), again);
}

build();
if (process.argv.includes("--serve")) serve(4321);
