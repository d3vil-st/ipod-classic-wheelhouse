// SPDX-License-Identifier: GPL-3.0-or-later
//
// The homepage's screenshots follow the visitor's system (Linux, Windows,
// macOS; tabs to switch), and the visitor's download is highlighted.
(function () {
  const ua = navigator.userAgent;
  // ?os=linux|windows|macos previews the page as that system's visitor sees it.
  const forced = new URLSearchParams(location.search).get("os");
  const os = ["linux", "windows", "macos"].includes(forced) ? forced
    : /Windows/.test(ua) ? "windows" : /Mac OS X|Macintosh/.test(ua) ? "macos" : "linux";

  // Each platform's screenshots are at img/<platform>/<page>-<scheme>.png.
  const tabs = [...document.querySelectorAll(".platforms [data-platform]")];
  let platform = "linux"; // the screenshots shown

  function show(p) {
    platform = p;
    for (const t of tabs) t.setAttribute("aria-selected", String(t.dataset.platform === platform));
    for (const fig of document.querySelectorAll(".shot[data-page]")) {
      const page = fig.dataset.page;
      fig.querySelector("source").srcset = `img/${platform}/${page}-dark.png`;
      fig.querySelector("img").src = `img/${platform}/${page}-light.png`;
    }
  }

  // The platforms with screenshots (scripts/site-build.sh lists them).
  const have = (document.body.dataset.platforms || "linux").split(" ");
  for (const t of tabs) t.hidden = !have.includes(t.dataset.platform);
  if (have.includes(os)) show(os);
  for (const t of tabs) t.addEventListener("click", () => show(t.dataset.platform));

  // How it works: the screenshot follows the chosen step.
  const steps = [...document.querySelectorAll(".steps [data-step]")];
  const stepShot = document.querySelector(".step-shot");
  for (const b of steps) {
    b.addEventListener("click", () => {
      for (const o of steps) o.setAttribute("aria-pressed", String(o === b));
      stepShot.dataset.page = b.dataset.step;
      show(platform);
    });
  }

  // The visitor's download: highlighted, and the hero's button goes to it.
  const card = document.querySelector(`.downloads [data-os="${os}"]`);
  if (card) {
    card.classList.add("mine");
    const primary = card.querySelector(".button.primary");
    const get = document.getElementById("get");
    if (primary && get) {
      get.href = primary.href;
      get.textContent = primary.textContent;
    }
  }
})();
