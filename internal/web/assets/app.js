// SPDX-License-Identifier: GPL-3.0-or-later
//
// WheelHouse in a browser: the start page, choosing features, the flows and
// the iPod Screen, over the API of internal/web/server.go, or (data-mode
// "demo", the homepage) over demo.js, which has the same three functions:
//   connect(onEvent)            state and flow events, as JSON lines are
//   post(path, body)            an action
//   openScreen(onEvent)         pictures and states; returns a close function

import { Screen } from "./screen.js";

const live = document.documentElement.dataset.mode === "live";
const $ = (id) => document.getElementById(id);
const page = $("page"), dialog = $("dialog");

const server = {
  async info() { return (await fetch("api/info")).json(); },
  connect(onEvent) {
    const es = new EventSource("api/events");
    es.onopen = () => { es.onopen = null; onEvent({ event: "online" }); };
    es.onmessage = (m) => onEvent(JSON.parse(m.data));
    es.onerror = () => {
      es.close();
      onEvent({ event: "offline" });
      setTimeout(() => this.connect(onEvent), 1500);
    };
  },
  async post(path, body = {}) {
    const r = await fetch("api/" + path, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
    if (!r.ok) throw new Error((await r.text()).trim());
  },
  openScreen(onEvent) {
    const es = new EventSource("api/screen");
    es.onmessage = (m) => onEvent(JSON.parse(m.data));
    es.onerror = () => onEvent({ event: "state", screen: "WheelHouse is not answering\nIs it still running?", caption: "" });
    return () => es.close();
  },
};
const api = live ? server : (await import("./demo.js")).demo;

/** el("p.dim", {…}, …children): an element; text is never read as HTML. */
function el(what, props = {}, ...children) {
  const [tag, ...classes] = what.split(".");
  const e = document.createElement(tag);
  if (classes.length) e.className = classes.join(" ");
  for (const [k, v] of Object.entries(props)) if (v !== undefined) e[k] = v;
  e.append(...children.filter((c) => c !== null && c !== undefined && c !== false));
  return e;
}
const row = (title, line, end) => el("div.row", {}, el("span", {}, title, el("small", {}, line)), end);
const button = (text, onclick, cls = "") => el("button" + cls, { type: "button", onclick }, text);
const icon = () => {
  const t = document.createElement("template");
  t.innerHTML = `<svg viewBox="0 0 62 104" aria-hidden="true"><rect x="1" y="1" width="60" height="102" rx="9" fill="#d9dce1" stroke="#8d929b" stroke-width="2"/><rect x="7" y="9" width="48" height="36" rx="2" fill="#2b2f36"/><circle cx="31" cy="74" r="19" fill="#fff" stroke="#a9aeb6"/><circle cx="31" cy="74" r="7.5" fill="#cfd3d9"/></svg>`;
  return t.content.firstChild;
};

let info = null;                  // {about, features}
let status = null, ipod = null;   // what is connected
let run = null;                   // the flow running, or the one that ended
let route = "start";
let leave = null;                 // what to do when the page shown goes

const running = () => run && !run.ended;

function show(name, title, ...children) {
  if (leave) { leave(); leave = null; }
  const same = route === name;
  route = name;
  document.title = name === "start" ? "WheelHouse" : title + " – WheelHouse";
  $("title").textContent = title;
  $("help").hidden = name !== "screen";
  $("menu").hidden = name === "screen";
  $("back").hidden = name === "start" || running();
  page.replaceChildren(...children.filter(Boolean));
  if (!same) { scrollTo(0, 0); page.focus({ preventScroll: true }); }
}
$("back").onclick = () => start();

/** Whether the page's last "more" was open, when it is drawn again. */
const opened = (name) => route === name && !!page.querySelector("details")?.open;

/** ask shows a dialog; resolves to the chosen button's value (null: none). */
function ask(title, body, buttons, extra) {
  return new Promise((done) => {
    let answer = null;
    dialog.replaceChildren(el("h2", {}, title), ...[body].flat().map((b) => typeof b === "string" ? el("p", {}, b) : b), extra ?? "",
      el("div.actions", {}, ...buttons.map(([text, value, cls]) => button(text, () => { answer = value; dialog.close(); }, cls ?? ""))));
    dialog.onclose = () => done(answer);
    dialog.showModal();
  });
}
const tell = (title, text) => ask(title, text, [["Close", null]]);

async function act(path, body) {
  try { await api.post(path, body); return true; } catch (e) { await tell("That didn't work", e.message); return false; }
}

// --- the start page ---------------------------------------------------------

/** What is connected, in words: {title, sub, state, ok, install}. */
function connection() {
  const s = status;
  if (!s) return { title: "Looking for the iPod…", sub: "" };
  if (s.ipods_error) return { title: "More than one iPod", sub: s.ipods_error, bad: true };
  if (s.dfu) return { title: "iPod in DFU mode", sub: "Its model can't be read there: you choose the firmware.", ready: true };
  if (s.disk_mode && ipod) {
    const t = ipod.summary;
    return { title: t.title, sub: t.subtitle, state: t.status, note: t.status_note, bad: t.warning, ready: true, details: t.details };
  }
  if (s.disk_mode) return { title: "iPod connected", sub: "WheelHouse reads its model when it needs it.", ready: true };
  const back = "To install, set Settings › USB Mode › Disk on the iPod and connect it again.";
  if (s.ipod_video) return { title: "iPod with video", sub: "This page works with the iPod classic. For this iPod, use the WheelHouse app or its command line." };
  if (s.usb_mode === "screen") return { title: "iPod in Screen Sharing", sub: back, screen: true };
  if (s.usb_mode === "audio") return { title: "iPod as a USB sound card", sub: back };
  return { title: "No iPod connected", sub: live ? "Connect it to the computer WheelHouse runs on." : "Connect it to this computer." };
}

function start() {
  const c = connection();
  const install = button(ipod?.running_profile ? "Update or change features…" : "Install custom firmware…", () => choose(), ".main");
  install.disabled = !c.ready;
  const restore = button("Restore…", () => restoreFlow());
  restore.disabled = !c.ready;
  const check = button("Check…", () => partitionFlow());
  check.disabled = !c.ready || !!status?.dfu;
  const open = opened("start");
  show("start", "WheelHouse",
    el("div.ipod", {}, icon(), el("div", {}, el("h2", {}, c.title), el("div.dim", {}, c.sub),
      c.state && el("div." + (c.bad ? "warn" : "ok"), {}, c.state), c.note && el("div.dim", {}, c.note))),
    // In Screen Sharing the iPod Screen is the one thing to do: not a tool too.
    el("div.actions", {}, c.screen ? button("Open the iPod Screen", screenPage, ".main") : install),
    status && !status.usb_access && el("p.do", {}, "WheelHouse can't reach the iPod yet: " + status.usb_access_note),
    el("h3", {}, "Tools"),
    el("div.card", {},
      !c.screen && row("iPod Screen", "See and control the iPod here", button("Open", screenPage)),
      row("Music partition", "Check it, or format it", check),
      row("Apple's firmware", "Put the original firmware back", restore)),
    c.details && el("details.card", { style: "margin-top:16px", open }, el("summary.row", {}, el("span", {}, "About this iPod")),
      ...c.details.map((d) => el("div.row", {}, el("span", {}, d.label), el("output", {}, d.value)))));
}

// --- choosing features --------------------------------------------------------

const firmwares = {
  "2.0.4": "iPod classic, late 2009 (the thin 160 GB)",
  "2.0.3": "iPod classic, late 2009, not updated to 2.0.4", "2.0.2": "iPod classic, late 2009, not updated since 2.0.2",
  "2.0.5": "iPod classic, late 2009, a later one that came with 2.0.5",
  "2.0.1": "iPod classic, 2008 (120 GB)", "1.1.2": "iPod classic, 2007 (80 or 160 GB)",
};

async function choose() {
  let fw = ipod?.firmware;
  if (ipod && !ipod.supported) return tell("WheelHouse can't install on this iPod", ipod.support_note ?? "");
  if (!fw) {
    const pick = el("select", { ariaLabel: "Firmware", style: "max-width:100%;width:100%" },
      ...Object.entries(firmwares).map(([v, t]) => el("option", { value: v }, v + " – " + t)));
    if (!await ask("Which iPod is it?", "Its model can't be read now. WheelHouse checks it again before it writes anything.",
      [["Cancel", null], ["Continue", true, ".main"]], pick)) return;
    fw = pick.value;
  }
  const f = info.features, groups = f.offers[fw];
  if (!groups?.length) return tell("Nothing to install", "This build of WheelHouse has nothing for firmware " + fw + ".");

  const runs = ipod?.bootloader_how === "running";
  const now = ipod?.running_profile ? ipod.running_profile.split("+") : f.manifest.presets.default?.[fw] ?? f.manifest.presets.full?.[fw] ?? [];
  const chosen = new Set(now);
  let update = runs, demo = chosen.has("demo");
  const names = () => groups.flatMap((g) => g.features.map((o) => o.name)).filter((n) => chosen.has(n)).sort();
  const toggle = (o, on, set) => el("label.row", {}, el("span", {}, o.title, el("small", {}, o.line)),
    el("input", { type: "checkbox", checked: on, onchange: (e) => set(e.target.checked) }));
  const feature = (o) => toggle(o, chosen.has(o.name), (on) => on ? chosen.add(o.name) : chosen.delete(o.name));

  const cards = [];
  for (const g of groups) {
    const card = el("div.card", {});
    if (g.choice) {
      const line = el("small", {}, g.line);
      card.append(el("label.row", {}, el("span", {}, g.title, line),
        el("select", { onchange: (e) => { g.features.forEach((o) => chosen.delete(o.name)); if (e.target.value) chosen.add(e.target.value); } },
          el("option", { value: "" }, "Off"),
          ...g.features.map((o) => el("option", { value: o.name, selected: chosen.has(o.name) }, o.title)))));
      cards.push(card);
      continue;
    }
    if (!g.advanced) {
      card.append(...g.features.map(feature));
      cards.push(el("h3", {}, g.title), card);
    }
  }
  const advanced = groups.filter((g) => g.advanced).flatMap((g) => g.features.map(feature));
  if (f.demos.includes(fw)) advanced.push(toggle(f.demo, demo, (on) => { demo = on; }));
  if (ipod) {
    advanced.unshift(toggle({ title: "Update only", line: runs ? "It has the patched bootloader: only the firmware is written"
      : "Only if it already has the patched bootloader; else it won't start" }, update, (on) => { update = on; }));
  }
  cards.push(el("details.card", { style: "margin-top:20px" }, el("summary.row", {}, el("span", {}, "Advanced",
    el("small", {}, "Update only, accessories, demo Bluetooth module"))), ...advanced));

  show("choose", "Choose features", el("p.dim", {}, (ipod?.model ?? "iPod classic") + ", firmware " + fw), ...cards,
    el("div.foot", {}, button(runs ? "Update…" : "Install…", async () => {
      const list = names();
      const bluetooth = f.manifest.variants.demo.needs_any.some((n) => list.includes(n));
      const profile = (list.join("+") || "core") + (demo && bluetooth ? "+demo" : "");
      const titles = groups.flatMap((g) => g.features.filter((o) => list.includes(o.name)).map((o) => g.choice ? "Bluetooth " + o.title.toLowerCase() : o.title));
      if (demo && bluetooth) titles.push(f.demo.title);
      const what = titles.length ? "With " + titles.join(", ") + "." : "With no features: only to check that the iPod starts custom firmware.";
      const ok = await ask(update ? "Update the custom firmware?" : "Install custom firmware?", [what,
        update ? "Keep the iPod connected until it is done." : "Keep the iPod connected until it is done. WheelHouse will ask you to hold two of its buttons. "
          + "Your music stays, and you can put Apple's firmware back at any time."],
        [["Cancel", null], [update ? "Update" : "Install", true, ".main"]]);
      if (ok) act("flow", { flow: update ? "update" : "install", firmware: fw, profile, freebooted: update && !runs });
    }, ".main")));
}

async function restoreFlow() {
  if (await ask("Restore Apple's firmware?", "WheelHouse downloads Apple's firmware for this iPod, checks it and writes it. The music on the iPod stays. "
    + "If the iPod's firmware partition is too small for it (a new or wiped disk), WheelHouse asks before it erases anything.\n\nKeep the iPod connected until it is done.",
  [["Cancel", null], ["Restore", true, ".main"]])) act("flow", { flow: "restore" });
}

async function partitionFlow() {
  if (await ask("Check the music partition?", "WheelHouse compares the music partition with the iPod's disk and offers to fix it if they don't match, or to format it. "
    + "Nothing is written unless you say yes to it.", [["Cancel", null], ["Check", true, ".main"]])) act("flow", { flow: "partition" });
}

// --- a flow ---------------------------------------------------------------------

const flows = { install: ["Installing", "Installed"], update: ["Updating", "Updated"], restore: ["Restoring", "Restored"], partition: ["Checking", "Checked"] };

let known = false;

function flowEvent(e) {
  if (e.event === "start") {
    // The server tells a flow from its start to a page that connects (again):
    // one seen to its end already is not news.
    known = run?.ended && run.id === e.id;
    if (known) return;
    run = { id: e.id, flow: e.flow, stage: 0, title: "Starting…", log: [], at: null };
    dialog.close();
    return drawRun(true);
  }
  if (!run || known) return;
  switch (e.event) {
    case "step": {
      const i = stagesOf(run.flow).indexOf(e.stage);
      if (i >= 0) run.stage = i;
      run.title = e.title; run.do = run.note = ""; run.at = null;
      run.log.push("== " + e.title);
      break;
    }
    case "info": run.note = e.text.split("\n")[0]; run.log.push(e.text); break;
    case "log": run.log.push(e.text); break;
    case "instruct": run.do = e.text; run.log.push("> " + e.text); break;
    case "progress": run.do = ""; run.at = e.fraction; run.label = e.label; break;
    case "abortable": run.stop = e.value; break;
    case "confirm": run.log.push("? " + e.text); question(e); break;
    case "done": run.ended = true; run.do = ""; break;
    case "error": Object.assign(run, { ended: true, do: "", error: e.message, aborted: e.aborted, written: e.written, hint: e.note }); run.log.push("error: " + e.message); break;
    default: return;
  }
  if (run.ended) { run.question?.(); ipod = null; }
  drawRun(run.ended);
}
const stagesOf = (flow) => info.features.stages[flow] ?? [];

// The flow's questions (internal/flow's ErasePrompter): title, no, yes, and
// whether the yes destroys something. One not here is answered no.
const questions = {
  "erase-data": ["Erase the music partition?", "Don't erase", "Erase", true],
  "format": ["Format the disk?", "Don't format", "Format", false],
  "fix-table": ["Fix the partition table?", "Leave it", "Fix it", false],
};

async function question(e) {
  if (!questions[e.kind]) return act("answer", { erase: false });
  const [title, no, go, destroys] = questions[e.kind];
  const names = { fat32: "FAT32 (Windows and Linux)", hfsplus: "HFS+ (Mac)" };
  const pick = e.choices.length > 1 ? el("select", { ariaLabel: "Filesystem", style: "max-width:100%" },
    ...e.choices.map((c) => el("option", { value: c }, names[c] ?? c))) : null;
  let over = false;
  run.question = () => { over = true; dialog.close(); };
  const yes = await ask(title, e.text, [[no, null], [go, true, destroys ? ".danger" : ".main"]], pick);
  run.question = null;
  if (!over) act("answer", { erase: !!yes, filesystem: yes ? pick?.value ?? e.choices[0] : "" });
}

function drawRun(fresh) {
  if (!fresh && route !== "run") return;
  const [doing, did] = flows[run.flow] ?? ["Working", "Done"];
  const open = opened("run");
  const list = stagesOf(run.flow);
  const title = !run.ended ? doing : run.error ? (run.aborted ? "Stopped" : "Not finished") : did;
  const head = !run.ended ? run.title : run.error ? (run.aborted ? "Stopped" : "Something went wrong") : "Done";
  const line = !run.ended ? (run.stop ? run.note || "Keep the iPod connected." : "Keep the iPod connected. This step can't be stopped.")
    : run.error ? run.error + (run.hint ? "\n" + run.hint : "")
    : run.flow === "partition" ? run.note : "You can disconnect the iPod once it shows its menu.";
  const log = el("pre", {}, run.log.join("\n"));
  const end = [];
  if (!run.ended) {
    const stop = button("Stop", () => { stop.disabled = true; act("stop"); });
    stop.disabled = !run.stop;
    end.push(stop);
  } else {
    if (run.error && run.written && run.flow !== "partition") end.push(button("Restore Apple's firmware…", restoreFlow));
    end.push(button("Back to start", start, ".main"));
  }
  show("run", title,
    el("div.ipod", { style: "margin-bottom:6px" }, icon(), el("div", {}, el("h2", {}, head), el("div.dim", { style: "white-space:pre-line" }, line))),
    run.do && el("div.do", { role: "alert" }, run.do),
    run.at !== null && !run.ended && el("progress", { value: run.at, max: 1, ariaLabel: run.label }),
    run.at !== null && !run.ended && el("div.dim", {}, `${run.label}: ${Math.round(run.at * 100)}%`),
    el("ol.stages", {}, ...list.map((s, i) => el("li" + (i < run.stage || (run.ended && !run.error) ? ".done"
      : i > run.stage ? "" : run.ended ? ".failed" : ".now"), {}, s))),
    el("details.card", { open }, el("summary.row", {}, el("span", {}, "Details")), log),
    el("div.foot", {}, ...end));
  log.scrollTop = log.scrollHeight;
}

// --- the iPod Screen ------------------------------------------------------------

function screenPage() {
  // One request at a time, with all that came meanwhile: the lines stay in order.
  let waiting = [], sending = false;
  const screen = new Screen(async (line) => {
    waiting.push(line);
    if (sending) return;
    sending = true;
    while (waiting.length) {
      const lines = waiting;
      waiting = [];
      try { await api.post("input", { lines }); } catch { /* the page says it when the iPod is gone */ }
    }
    sending = false;
  });
  show("screen", "iPod Screen", screen.front, screen.caption);
  const close = api.openScreen((e) => screen.event(e));
  leave = () => { close(); screen.close(); };
  screen.front.focus({ preventScroll: true });
}

function controls() {
  const mac = /Mac|iP(hone|ad)/.test(navigator.platform);
  const k = (...keys) => el("span", {}, ...keys.flatMap((x, i) => [i ? " " : "", el("kbd", {}, x)]));
  const table = (rows) => el("table", {}, ...rows.map(([a, b]) => el("tr", {}, el("td", {}, a), el("td", {}, b))));
  return ask("Controls", [
    table([["Move, or change the volume", "Scroll, or drag the ring or the screen"], ["Press a button", "Click it"]]), el("h3", {}, "Keyboard"),
    table([["Move, or change the volume", k("↑", "↓")], ["Open", k("→", mac ? "Return" : "Enter")], ["Back", k("←", "Esc")],
      ["Play or pause", k("Space")], ["Previous or next track", k(mac ? "⌘" : "Ctrl", "←", "→")]])], [["Close", null, ".main"]]);
}

// --- about, and the events ----------------------------------------------------------

// The keys go back to the iPod (the page's first element) afterwards: "?",
// which had the focus, would open again on Enter.
$("help").onclick = async () => { await controls(); page.firstElementChild?.focus({ preventScroll: true }); };
$("menu").onclick = () => {
  const a = info?.about ?? {};
  ask("WheelHouse " + (a.version ?? ""), ["Custom firmware for the iPod Classic and iPod with video.", (a.recipes_summary ?? []).join("\n"),
    el("p", {}, el("a", { href: "https://github.com/d3vil-st/ipod-classic-wheelhouse", target: "_blank", rel: "noopener" }, "Project page")), !live && el("p.dim", {}, "This is a demo with a pretend iPod: nothing on your computer or your iPod is touched.")]
    .filter(Boolean), [["Close", null, ".main"]]);
};

function note(text) { $("note").hidden = !text; $("note").textContent = text ?? ""; }

info = await api.info();
if (!live) {
  note("Demo with a pretend iPod: nothing is installed.");
  if (location.pathname.endsWith("/try/")) $("note").append(" ", el("a", { href: "../" }, "Homepage"));
}
if (location.hash === "#screen") screenPage(); else start();
api.connect((e) => {
  switch (e.event) {
    case "online": note(""); break;
    case "offline": note("WheelHouse is not answering. Is it still running?"); break;
    case "state": status = e.status; ipod = e.ipod; if (route === "start") start(); break;
    default: flowEvent(e);
  }
});
