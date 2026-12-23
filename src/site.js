// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// A bar on every command and file: what it is, and a button that copies it.
const languages = { sh: "Shell", bash: "Shell", yaml: "YAML" };
const icons = `<svg viewBox="0 0 16 16" aria-hidden="true"><g class="copy"><rect x="5.75" y="5.75" width="7.5" height="7.5" rx="1.75"/><path d="M10.25 3.25v-.25a1.25 1.25 0 0 0-1.25-1.25H3A1.25 1.25 0 0 0 1.75 3v6A1.25 1.25 0 0 0 3 10.25h.25"/></g><path class="check" d="m3 8.5 3.25 3.25L13 4.75"/></svg>`;
for (const code of document.querySelectorAll("pre[data-copy], .prose pre")) {
  const language = code.dataset.copy ?? /language-(\w+)/.exec(code.firstElementChild?.className)?.[1];
  const box = document.createElement("div");
  box.className = "code";
  box.innerHTML = `<div class="bar"><span>${languages[language] ?? "Text"}</span><button type="button">${icons}<span aria-live="polite">Copy</span></button></div>`;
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

// The list of pages is open beside the text, and closed above it on a phone.
const sidebar = document.querySelector(".sidebar");
if (sidebar) {
  const narrow = matchMedia("(max-width: 860px)");
  const fit = () => (sidebar.open = !narrow.matches);
  narrow.addEventListener("change", fit);
  fit();
}

// The gate of the landing page: a request with a Key passes, one without is
// turned back. It plays by itself until somebody uses it, and never with
// reduced motion.
const gate = document.querySelector(".gate");
if (gate) {
  const [key, noKey, bar] = ["key", "no-key", "bar"].map((n) => gate.querySelector(`.${n}`));
  const sent = gate.querySelector(".sent");
  const reply = gate.querySelector(".reply");
  const still = matchMedia("(prefers-reduced-motion: reduce)");
  const at = (y, scale) => `translate(0px, ${y}px) scale(${scale})`;
  let running = [];
  let replyTimer;
  let loop;
  let used = false;

  const show = (withKey) => {
    sent.textContent = withKey ? "Bearer vk_…" : "no Key";
    reply.textContent = withKey ? "200 OK" : "401";
    reply.classList.toggle("refused", !withKey);
  };

  const stop = () => {
    clearInterval(loop);
    clearTimeout(replyTimer);
    for (const animation of running) animation.cancel();
    running = [];
  };

  const call = (withKey) => {
    if (still.matches) return show(withKey);
    const play = (element, frames) => element.animate(frames, { duration: 2000 });
    const back = [
      { transform: at(0, 0.4), opacity: 0, offset: 0.85, easing: "ease-out" },
      { transform: at(0, 1), opacity: 1, offset: 1 },
    ];
    running = withKey
      ? [
          play(key, [
            { transform: at(-34, 1), opacity: 0, offset: 0, easing: "ease-in" },
            { transform: at(0, 1), opacity: 1, offset: 0.3 },
            { transform: at(0, 1), opacity: 1, offset: 0.42, easing: "ease-in" },
            { transform: at(44, 0.48), opacity: 1, offset: 0.76 },
            { transform: at(54, 0.48), opacity: 0, offset: 0.84 },
            ...back,
          ]),
        ]
      : [
          play(key, [{ transform: at(0, 0.4), opacity: 0, offset: 0 }, ...back]),
          play(noKey, [
            { transform: at(-34, 1), opacity: 0, offset: 0, easing: "ease-in" },
            { transform: at(0, 1), opacity: 1, offset: 0.3 },
            { transform: at(0, 1), opacity: 1, offset: 0.4, easing: "ease-in" },
            { transform: at(15.5, 0.7), opacity: 1, offset: 0.52, easing: "ease-out" },
            { transform: at(-8, 1), opacity: 1, offset: 0.7, easing: "ease-in" },
            { transform: at(-34, 1), opacity: 0, offset: 0.85 },
            { transform: at(-34, 1), opacity: 0, offset: 1 },
          ]),
          play(bar, [
            { opacity: 0, transform: "scaleX(0)", offset: 0 },
            { opacity: 1, transform: "scaleX(0)", offset: 0.36, easing: "ease-out" },
            { opacity: 1, transform: "scaleX(1)", offset: 0.46 },
            { opacity: 1, transform: "scaleX(1)", offset: 0.78 },
            { opacity: 0, transform: "scaleX(1)", offset: 0.9 },
            { opacity: 0, transform: "scaleX(1)", offset: 1 },
          ]),
        ];
    clearTimeout(replyTimer);
    replyTimer = setTimeout(show, 1050, withKey);
  };

  const start = () => {
    stop();
    if (still.matches || used) return;
    let next = false;
    loop = setInterval(() => {
      call(next);
      next = !next;
    }, 3200);
  };

  for (const button of gate.querySelectorAll("button")) {
    button.addEventListener("click", () => {
      used = true;
      stop();
      call(button.dataset.key === "yes");
    });
  }
  still.addEventListener("change", start);
  start();
}
