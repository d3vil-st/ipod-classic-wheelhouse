// SPDX-License-Identifier: GPL-3.0-or-later
//
// The drawn iPod classic: its picture, and the mouse, the touch and the
// keyboard on it, as the other apps' iPod Screen (internal/remote's shell.go,
// session.go and keys.go). It sends `wheelhouse remote serve`'s input lines.

const CX = 30.9, CY = 75.5, R = 19.3, C = 7.6;                    // the click wheel, in millimetres
const SCREEN = { x: 5.5, y: 8, w: 50.8, h: 38.1 };
const STEPS = 96, ROW = 4, ROW_MM = SCREEN.h * 24.5 / 240;        // steps a turn and a row; a row on the screen
const CLICK = 0.12;                                               // radians: less is a click, not a turn
const LABEL = (R + C) / 2;
const PIXELS = 4;                                                 // a touchpad's pixels for a step
const KEYS = { ArrowLeft: "menu", Escape: "menu", Backspace: "menu", ArrowRight: "select", Enter: "select", " ": "play" };
const ROWS = { ArrowUp: -1, ArrowDown: 1, PageUp: -8, PageDown: 8 };
const SEEN = "wheelhouse-ring-seen";

const deg = (r) => r * 180 / Math.PI;
const at = (d, r) => [CX + r * Math.cos(d * Math.PI / 180), CY + r * Math.sin(d * Math.PI / 180)];
const arc = (a, b, r, style) => { const [x, y] = at(a, r), [u, v] = at(b, r); return `<path d="M${x} ${y}A${r} ${r} 0 0 ${b > a ? 1 : 0} ${u} ${v}" fill="none" stroke="#1a73e8" stroke-linecap="round" ${style}/>`; };
const head = (d, r, dir) => {
  const [x, y] = at(d, r), t = d + dir * 90, p = (o) => `${x - 2 * Math.cos((t + o) * Math.PI / 180)} ${y - 2 * Math.sin((t + o) * Math.PI / 180)}`;
  return `<path d="M${p(38)}L${x} ${y}L${p(-38)}" fill="none" stroke="#1a73e8" stroke-width=".9" stroke-linecap="round" stroke-linejoin="round"/>`;
};
const arrows = () => arc(-62, -24, 16.3, 'stroke-width=".9"') + head(-24, 16.3, 1) + arc(-118, -156, 16.3, 'stroke-width=".9"') + head(-156, 16.3, -1);
let seen = false;
try { seen = !!localStorage.getItem(SEEN); } catch { /* private browsing */ }

export class Screen {
  constructor(send) {
    this.send = send;
    this.front = document.createElement("div");
    this.front.id = "front";
    this.front.tabIndex = 0;
    this.front.setAttribute("role", "application");
    this.front.setAttribute("aria-label", "iPod classic: arrow keys move, Enter opens, Escape goes back, Space plays");
    this.front.innerHTML = `<svg class="shell" viewBox="-.8 -.8 63.4 105.1"><defs><linearGradient id="body" x2="0" y2="1"><stop style="stop-color:var(--a)"/><stop offset="1" style="stop-color:var(--b)"/></linearGradient></defs>
      <rect width="61.8" height="103.5" rx="8.5" fill="url(#body)" style="stroke:var(--edge)" stroke-width=".35"/><rect x="3.9" y="6.4" width="54" height="41.3" rx="1.4" fill="#08080a"/><rect x="5.5" y="8" width="50.8" height="38.1" fill="#1a1a1c"/>
      <circle cx="${CX}" cy="${CY}" r="${R}" style="fill:var(--ring);stroke:var(--ringedge)" stroke-width=".3"/><g class="press"></g>
      <g style="fill:var(--mark)"><text x="${CX}" y="${CY - LABEL + 1}" font-size="2.7" font-weight="700" text-anchor="middle" font-family="Helvetica,Arial,sans-serif">MENU</text>
      <path d="M${CX + LABEL - 2.6} ${CY - 1.3}l2 1.3-2 1.3zm2.1 0l2 1.3-2 1.3zm2.1 0h.6v2.6h-.6z"/><path d="M${CX - LABEL + 2.6} ${CY - 1.3}l-2 1.3 2 1.3zm-2.1 0l-2 1.3 2 1.3zm-2.1 0h-.6v2.6h.6z"/><path d="M${CX - 2.2} ${CY + LABEL - 1.3}l2 1.3-2 1.3zm2.9 0h.6v2.6h-.6zm1.2 0h.6v2.6h-.6z"/></g>
      <g class="cue"></g><circle class="centre" cx="${CX}" cy="${CY}" r="${C}" style="fill:var(--centre);stroke:var(--ringedge)" stroke-width=".25"/><g class="coach"></g></svg><canvas width="960" height="720"></canvas><div class="says"></div>`;
    const q = (s) => this.front.querySelector(s);
    [this.svg, this.pressed, this.cue, this.centre, this.coach, this.says] = ["svg", ".press", ".cue", ".centre", ".coach", ".says"].map(q);
    this.canvas = q("canvas");
    this.ctx = this.canvas.getContext("2d");
    this.caption = document.createElement("p");
    this.caption.className = "dim";
    this.caption.style.textAlign = "center";
    this.say("Looking for the iPod…");
    this.hint(!seen);

    this.steps = 0;
    this.scrolled = 0;
    this.held = new Set();
    this.queue = Promise.resolve();
    const f = this.front;
    f.addEventListener("pointerdown", (e) => this.down(e));
    f.addEventListener("pointermove", (e) => this.move(e));
    f.addEventListener("pointerup", () => this.up());
    f.addEventListener("pointercancel", () => this.up(true));
    f.addEventListener("pointerleave", () => { if (!this.g) this.draw(""); });
    f.addEventListener("wheel", (e) => {
      e.preventDefault();
      this.wheel(e.deltaMode ? e.deltaY * ROW / 3 : Math.abs(e.deltaY) >= 100 && e.deltaY % 1 === 0 ? Math.sign(e.deltaY) * ROW : e.deltaY / PIXELS);
    }, { passive: false });
    this.onkey = (e) => this.key(e);
    addEventListener("keydown", this.onkey);
    addEventListener("keyup", this.onkey);
  }

  close() {
    removeEventListener("keydown", this.onkey);
    removeEventListener("keyup", this.onkey);
    for (const b of this.held) this.send("up " + b);
    clearTimeout(this.timer);
  }

  // --- the picture

  async event(e) {
    if (e.event === "state") {
      this.caption.textContent = e.caption ?? "";
      if (e.screen) this.say(e.screen);
      return;
    }
    let img = e.canvas; // the demo's
    if (!img) {
      img = new Image();
      img.src = "data:image/png;base64," + e.png;
      try { await img.decode(); } catch { return; }
    }
    // Sharp: each of the iPod's pixels a block of 3 x 3, then fitted.
    this.ctx.imageSmoothingEnabled = false;
    this.ctx.drawImage(img, 0, 0, this.canvas.width, this.canvas.height);
    if (this.said) this.say("");
  }

  say(text) {
    this.said = text;
    if (text) this.ctx.clearRect(0, 0, this.canvas.width, this.canvas.height);
    const [first, ...rest] = text.split("\n");
    const b = document.createElement("b");
    b.textContent = first;
    this.says.replaceChildren(...(text ? [b, rest.join(" ")] : []));
  }

  hint(on) {
    this.coaching = on;
    this.coach.innerHTML = on ? arrows() + `<path d="M12.9 49.5h36a2 2 0 0 1 2 2v5a2 2 0 0 1-2 2h-16.300l-1.700 2.300-1.700-2.300H12.900a2 2 0 0 1-2-2v-5a2 2 0 0 1 2-2z" fill="#1a62c4"/><text x="${CX}" y="55" font-size="2.8" font-weight="700" fill="#fff" text-anchor="middle" font-family="Helvetica,Arial,sans-serif">Drag round the ring to scroll</text>` : "";
  }

  draw(mode, press = "") {
    const f = this.front;
    f.style.cursor = { ring: "grab", turning: "grabbing", screen: "ns-resize", centre: "pointer" }[mode] ?? "";
    this.cue.innerHTML = mode === "ring" && !press && !this.coaching ? arrows() : "";
    if (mode === "turning") {
      const d = deg(this.g.angle), [x, y] = at(d, LABEL);
      this.cue.innerHTML = arc(d - 50, d, LABEL, 'stroke-width="7" opacity=".25"') + `<circle cx="${x}" cy="${y}" r="4" fill="#1a73e8" opacity=".9"/>`;
    }
    const q = { next: 0, play: 90, previous: 180, menu: 270 }[press], p = (d) => at(d, R).join(" ");
    this.pressed.innerHTML = q === undefined ? "" : `<path d="M${CX} ${CY}L${p(q - 45)}A${R} ${R} 0 0 1 ${p(q + 45)}z" opacity=".14"/>`;
    this.centre.style.fill = press === "select" ? "var(--ringedge)" : "var(--centre)";
  }

  // --- the wheel: steps add up to whole rows' worth of lines, one request at a time

  wheel(steps) {
    this.steps += steps;
    if (this.timer) return;
    const go = () => {
      this.timer = null;
      const n = Math.trunc(this.steps);
      this.steps -= n;
      if (n) { this.send("wheel " + n); this.timer = setTimeout(go, 30); }
    };
    go();
  }

  button(name, down) { this.send((down ? "down " : "up ") + name); }

  // --- the pointer

  point(e) {
    const b = this.svg.getBoundingClientRect();
    return [(e.clientX - b.left) / b.width * 63.4 - .8, (e.clientY - b.top) / b.height * 105.1 - .8];
  }

  part(x, y) {
    const r = Math.hypot(x - CX, y - CY);
    if (r <= C) return "centre";
    if (r <= R) return "ring";
    return x >= SCREEN.x && x < SCREEN.x + SCREEN.w && y >= SCREEN.y && y < SCREEN.y + SCREEN.h ? "screen" : "";
  }

  down(e) {
    if (e.button || this.g) return;
    try { this.front.setPointerCapture(e.pointerId); } catch { /* gone already */ }
    const [x, y] = this.point(e), part = this.part(x, y), angle = Math.atan2(y - CY, x - CX);
    this.g = { part, angle, y, turned: 0, press: "" };
    if (part === "centre") { this.g.press = "select"; this.button("select", true); }
    if (part === "ring") this.g.press = ["next", "play", "previous", "menu"][Math.floor((deg(angle) + 405) % 360 / 90)];
    this.draw(part, this.g.press);
  }

  move(e) {
    const [x, y] = this.point(e), g = this.g;
    if (!g) return this.draw(this.part(x, y));
    if (g.part === "ring") {
      const now = Math.atan2(y - CY, x - CX);
      let d = now - g.angle;
      if (d > Math.PI) d -= 2 * Math.PI; else if (d < -Math.PI) d += 2 * Math.PI;
      g.angle = now;
      g.turned += Math.abs(d);
      this.wheel(d / (2 * Math.PI) * STEPS);
      if (g.turned >= CLICK) {
        g.press = "";
        if (this.coaching) { this.hint(false); try { localStorage.setItem(SEEN, "1"); } catch { /* private browsing */ } }
        this.draw("turning");
      }
    } else if (g.part === "screen") {
      this.wheel((y - g.y) / ROW_MM * ROW);
      g.y = y;
    }
  }

  up(cancelled) {
    const g = this.g;
    this.g = null;
    if (!g) return;
    if (g.part === "centre") this.button("select", false);
    if (g.part === "ring" && g.press && !cancelled) { this.button(g.press, true); this.button(g.press, false); }
    this.draw(g.part);
  }

  // --- the keyboard

  key(e) {
    if (document.querySelector("dialog[open]") || e.altKey || (document.activeElement?.matches("button, a, select") && [" ", "Enter"].includes(e.key))) return;
    const down = e.type === "keydown", ctrl = e.ctrlKey || e.metaKey;
    if (!ctrl && ROWS[e.key]) {
      if (down) this.send("rows " + ROWS[e.key]);
    } else {
      const name = ctrl ? { ArrowLeft: "previous", ArrowRight: "next" }[e.key] : KEYS[e.key];
      const up = down ? null : [...this.held].find((b) => b === name || (b === "previous" && e.key === "ArrowLeft") || (b === "next" && e.key === "ArrowRight"));
      if (!name && !up) return;
      if (down && !this.held.has(name)) {
        this.held.add(name);
        this.button(name, true);
        this.draw("", name);
        // A Mac sends no keyup for a key let go while Command is held.
        if (e.metaKey) { this.held.delete(name); this.button(name, false); setTimeout(() => this.draw(""), 120); }
      } else if (!down && up) {
        this.held.delete(up);
        this.button(up, false);
        this.draw("");
      }
    }
    e.preventDefault();
  }
}
