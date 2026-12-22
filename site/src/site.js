// Copyright Mattia Iaria
// SPDX-License-Identifier: Apache-2.0

// Copy buttons on every command and file.
for (const code of document.querySelectorAll("pre[data-copy], .prose pre")) {
  const box = document.createElement("div");
  box.className = "code";
  code.replaceWith(box);
  code.tabIndex = 0;
  const button = document.createElement("button");
  button.type = "button";
  button.textContent = "Copy";
  button.addEventListener("click", async () => {
    try {
      await navigator.clipboard.writeText(code.textContent.trimEnd());
      button.textContent = "Copied";
    } catch {
      getSelection().selectAllChildren(code);
      button.textContent = "Selected";
    }
    setTimeout(() => (button.textContent = "Copy"), 2000);
  });
  box.append(code, button);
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
