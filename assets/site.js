// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// A bar on every command and file: what it is, and a button that copies it.
const languages = { sh: "Shell", bash: "Shell", yaml: "YAML" };
const icons = `<svg viewBox="0 0 16 16" aria-hidden="true"><g class="copy"><rect x="5.75" y="5.75" width="7.5" height="7.5" rx="1.75"/><path d="M10.25 3.25v-.25a1.25 1.25 0 0 0-1.25-1.25H3A1.25 1.25 0 0 0 1.75 3v6A1.25 1.25 0 0 0 3 10.25h.25"/></g><path class="check" d="m3 8.5 3.25 3.25L13 4.75"/></svg>`;
for (const code of document.querySelectorAll("pre[data-copy], .prose pre")) {
  const language = code.dataset.copy ?? /language-(\w+)/.exec(code.firstElementChild?.className)?.[1];
  const box = document.createElement("div");
  box.className = "code";
  box.innerHTML = `<div class="bar"><span>${code.dataset.label ?? languages[language] ?? "Text"}</span><button type="button">${icons}<span aria-live="polite">Copy</span></button></div>`;
  code.replaceWith(box);
  code.tabIndex = 0;
  box.append(code);
  const button = box.querySelector("button");
  const label = button.querySelector("span");
  let timer;
  button.addEventListener("click", async () => {
    let copied = true;
    try {
      await navigator.clipboard.writeText(code.textContent.trimEnd());
    } catch {
      copied = false;
      getSelection().selectAllChildren(code);
    }
    button.classList.toggle("copied", copied);
    label.textContent = copied ? "Copied" : "Selected";
    clearTimeout(timer);
    timer = setTimeout(() => {
      button.classList.remove("copied");
      label.textContent = "Copy";
    }, 2000);
  });
}

// The list of pages and that of the headings are open beside the text, and closed
// above it when there is no room.
for (const list of document.querySelectorAll("details[data-narrow]")) {
  const narrow = matchMedia(`(max-width: ${list.dataset.narrow}px)`);
  const fit = () => (list.open = !narrow.matches);
  narrow.addEventListener("change", fit);
  fit();
}

// The search: every word must be in the part of the page that is found. What is in
// a title comes first.
const search = document.querySelector(".search");
if (search) {
  search.hidden = false;
  const input = search.querySelector("input");
  const found = search.querySelector(".found");
  const docs = `${search.dataset.root}docs/`;
  let entries;
  const load = () =>
    (entries ??= fetch(`${docs}search.json`).then((r) => (r.ok ? r.json() : Promise.reject(r.status))));
  const close = () => (found.hidden = true);
  const note = (text) => {
    const p = document.createElement("p");
    p.setAttribute("role", "status");
    p.textContent = text;
    found.replaceChildren(p);
  };

  const look = async () => {
    const asked = input.value;
    const words = asked.toLowerCase().split(/\s+/).filter(Boolean);
    if (!words.length) return close();
    let all;
    try {
      all = await load();
    } catch {
      entries = undefined;
      note("The search could not be loaded. Try again.");
      found.hidden = false;
      return;
    }
    if (asked !== input.value) return;
    const score = (entry) => {
      const title = `${entry.page} ${entry.title}`.toLowerCase();
      const text = entry.text.toLowerCase();
      let points = entry.title ? 0 : 0.5;
      for (const word of words) {
        if (title.includes(word)) points += 3;
        else if (text.includes(word)) points += 1;
        else return 0;
      }
      return points;
    };
    const hits = all.map((entry) => [score(entry), entry]).filter(([points]) => points >= 1);
    hits.sort((a, b) => b[0] - a[0]);
    if (!hits.length) {
      note(`Nothing about “${asked.trim()}”.`);
    } else {
      const list = document.createElement("ul");
      for (const [, entry] of hits.slice(0, 8)) {
        const link = document.createElement("a");
        link.href = docs + entry.url;
        link.textContent = entry.title ? `${entry.page}: ${entry.title}` : entry.page;
        const at = Math.max(0, entry.text.toLowerCase().indexOf(words[0]) - 30);
        const from = at && entry.text.indexOf(" ", at) + 1;
        const part = document.createElement("small");
        const to = entry.text.length > from + 110 ? entry.text.lastIndexOf(" ", from + 110) : entry.text.length;
        part.textContent = `${from ? "… " : ""}${entry.text.slice(from, to)}${to < entry.text.length ? " …" : ""}`;
        link.append(part);
        const item = document.createElement("li");
        item.append(link);
        list.append(item);
      }
      const count = document.createElement("p");
      count.setAttribute("role", "status");
      count.textContent = hits.length === 1 ? "1 result" : `${hits.length} results`;
      if (hits.length > 8) count.textContent += ", the first 8 here";
      found.replaceChildren(count, list);
    }
    found.scrollTop = 0;
    found.hidden = false;
  };

  input.addEventListener("focus", () => load().catch(() => (entries = undefined)), { once: true });
  input.addEventListener("input", look);
  search.addEventListener("submit", (event) => {
    event.preventDefault();
    found.querySelector("a")?.click();
  });
  search.addEventListener("keydown", (event) => {
    if (event.key === "Escape") {
      close();
      input.focus();
    }
    if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
    const stops = [input, ...found.querySelectorAll("a")];
    const next = stops[stops.indexOf(document.activeElement) + (event.key === "ArrowDown" ? 1 : -1)];
    if (next && !found.hidden) {
      event.preventDefault();
      next.focus();
    }
  });
  search.addEventListener("focusout", (event) => {
    if (!search.contains(event.relatedTarget)) close();
  });
  // A result on this same page only moves to its heading.
  found.addEventListener("click", (event) => event.target.closest("a") && close());
}

// The gate of the landing page: a call with a Key reaches the Backend, one without
// it, or with a revoked one, is turned back.
const gate = document.querySelector(".try");
if (gate) {
  const [ball, sent, from, reply] = ["ball", "sent", "from", "reply"].map((n) => gate.querySelector(`.${n}`));
  const buttons = [...gate.querySelectorAll("button")];
  const says = { good: "Bearer vk_3fa9…", none: "no Key", revoked: "Bearer vk_02be… (revoked)" };
  let animation;
  let timer;
  const call = (kind) => {
    const good = kind === "good";
    clearTimeout(timer);
    animation?.cancel();
    for (const button of buttons) button.setAttribute("aria-pressed", String(button.dataset.call === kind));
    gate.classList.toggle("refused", !good);
    sent.textContent = says[kind];
    const answer = () => {
      from.textContent = good ? "The Backend answers" : "The Gateway answers";
      reply.textContent = good ? "200" : "401";
    };
    if (matchMedia("(prefers-reduced-motion: reduce)").matches) return answer();
    from.textContent = "On its way";
    reply.textContent = "…";
    animation = ball.animate(
      good
        ? [{ left: "0px", easing: "ease-in-out" }, { left: "calc(100% - 26px)" }]
        : [{ left: "0px", easing: "ease-in" }, { left: "calc(50% - 74px)", offset: 0.55, easing: "ease-out" }, { left: "0px" }],
      { duration: 900 },
    );
    timer = setTimeout(answer, good ? 800 : 500);
  };
  for (const button of buttons) button.addEventListener("click", () => call(button.dataset.call));
}
