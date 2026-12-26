// SPDX-License-Identifier: GPL-3.0-or-later
//
// The demo: a pretend iPod classic and pretend flows, all in the browser.
// demo.json is what the real `wheelhouse features` says, cut down
// (TestDemoData writes and checks it).

const wait = (ms) => new Promise((r) => setTimeout(r, ms));
let tell = () => {};               // the page's events
let feature = null;                // demo.json
let profile = null;                // the custom firmware's features; null: Apple's
let stop = false, answer = null, busy = false;

function state() {
  const custom = profile !== null;
  const names = (profile ?? "").split("+").filter((n) => n && n !== "core");
  return {
    event: "state",
    status: { disk_mode: true, dfu: false, usb_mode: "", ipods_error: "", usb_access: true, usb_access_note: "", sandbox: "" },
    ipod: {
      model: "iPod classic (late 2009)", firmware: "2.0.4", supported: true, bootloader_how: custom ? "running" : "", running_profile: profile ?? "",
      summary: {
        title: "iPod classic (late 2009)", subtitle: custom ? "Custom firmware 2.0.4" : "Apple's firmware 2.0.4",
        status: custom ? "Up to date" : "Ready for custom firmware", status_note: custom ? `${names.length} features installed` : "",
        details: [{ label: "Disk", value: "160 GB" }, { label: "Formatted for", value: "Windows (FAT32)" }, { label: "Serial number", value: "DEMO0000000" }],
      },
    },
  };
}

const done = Symbol("stopped");
async function flow(what, q) {
  busy = true;
  stop = false;
  let n = 0;
  const step = (title, stage) => tell({ event: "step", n: ++n, title, stage });
  const say = (text) => tell({ event: "info", text });
  const can = (value) => tell({ event: "abortable", value });
  const pause = async (ms) => { for (let t = 0; t < ms; t += 50) { await wait(50); if (stop) throw done; } };
  const bar = async (label, ms) => { for (let i = 0; i <= 50; i++) { tell({ event: "progress", label, fraction: i / 50 }); await pause(ms / 50); } };
  const [prepare, boot, write, check] = feature.stages.install;
  tell({ event: "start", flow: what, id: Date.now() });
  try {
    can(true);
    if (what === "partition") {
      const [find, look] = feature.stages.partition;
      step("Wait for the iPod in disk mode", find); await pause(900);
      step("Check the music partition", look); await pause(900);
      say("The music partition matches the disk: FAT32, 160.0 GB of 160.0 GB.");
      const yes = await new Promise((r) => {
        answer = r;
        tell({ event: "confirm", kind: "erase-data", choices: ["fat32", "hfsplus"],
          text: "It matches the disk: nothing to fix. You can still erase and format it.\n\nThis ERASES EVERYTHING on it (here: nothing, this is a demo)." });
      });
      if (yes.erase) { can(false); await bar("Formatting the music partition", 1500); }
      say(yes.erase ? "The music partition is formatted and empty." : "The music partition is left as it is.");
      return tell({ event: "done" });
    }
    if (what === "install") {
      step("Read the iPod", prepare); say("iPod classic (late 2009), firmware 2.0.4"); await pause(1000);
      step("Put the iPod into DFU mode", prepare);
      tell({ event: "instruct", text: "Hold Menu and the centre button for about 8 seconds, until the screen goes black." });
      await pause(3500); say("The iPod is in DFU mode.");
      step("Get and decrypt Apple's firmware", prepare); await bar("Decrypting", 3000); say("Custom firmware built and checked.");
      can(false);
      step("Install the bootloader patch", boot); await pause(1500);
      step("Restart into Apple's firmware", write); await pause(1500);
    } else {
      step(what === "update" ? "Identify the iPod" : "Wait for the iPod in disk mode", prepare); await pause(900);
      step("Get Apple's firmware 2.0.4", prepare); say(what === "update" ? "Custom firmware built and checked." : "Apple's firmware is checked."); await pause(1200);
      can(false);
    }
    step(what === "restore" ? "Flash Apple's firmware" : "Flash the custom firmware", write); await bar("Flashing", 3500);
    step("Restart", check); await pause(1500);
    step("Check that it started", check); await pause(1000);
    profile = what === "restore" ? null : q.profile;
    ipod.installed(profile);
    tell({ event: "done" });
  } catch (e) {
    if (e !== done) throw e;
    tell({ event: "error", message: "Nothing was written to the iPod; it's as it was.", aborted: true, written: false });
  } finally {
    busy = false;
    tell(state());
  }
}

// --- the pretend iPod ---------------------------------------------------------------

const ALBUMS = [["Paper Boats", "The Harbour Lights", 2004, "#3f7d8c"], ["Night Bus", "Ada Winter", 2011, "#4a3f73"], ["Small Hours", "Ada Winter", 2015, "#273a5c"],
  ["Copper Wire", "Tin Roof Radio", 1998, "#a5562f"], ["Long Way Down the Hill", "Fern & Moss", 2007, "#5c7a3a"], ["Static Garden", "Low Orbit", 2019, "#8c3f5f"],
  ["Tram Lines", "The Harbour Lights", 2009, "#7a6a4a"], ["Winter Coats", "Marlow Quartet", 1987, "#5b6470"], ["Yellow Kitchen", "Fern & Moss", 2012, "#c29a2e"]];
const SONGS = ["Opening", "Second Street", "Glass Door", "Half Asleep", "The Long Room", "Postcards", "Low Tide", "Signal", "Home by Ten"];
const W = 320, H = 240, BAR = 21, LINE = 24.4;

class IPod {
  constructor() {
    this.canvas = Object.assign(document.createElement("canvas"), { width: W, height: H });
    this.c = this.canvas.getContext("2d");
    this.volume = 55;
    this.playing = false;
    this.track = { album: 0, song: 0, at: 0 };
    this.off = new Set();
    this.steps = 0;
    this.installed(null);
  }

  has(name) { return this.names.includes(name); }

  installed(p) {
    this.names = p === null ? feature?.offers["2.0.4"].flatMap((g) => g.features.map((f) => f.name)) ?? [] : p.split("+");
    this.stack = [{ title: "iPod", items: () => this.main(), row: 0, top: 0 }];
  }

  main() {
    return [["Music", () => this.open("Music", () => this.music())], ["Settings", () => this.open("Settings", () => this.settings())],
      ["Shuffle Songs", () => { this.play(Math.floor(Math.random() * ALBUMS.length), Math.floor(Math.random() * SONGS.length)); }],
      ["Now Playing", () => this.open("Now Playing")]];
  }
  music() {
    const name = ([n, , year]) => this.has("albumyear") ? `${year} - ${n}` : n;
    const album = (i) => () => this.open(ALBUMS[i][0], () => SONGS.map((s, j) => [s, () => this.play(i, j)]));
    const artists = [...new Set(ALBUMS.map((a) => a[1]))].sort();
    return [["Albums", () => this.open("Albums", () => ALBUMS.map((a, i) => [name(a), album(i)]))],
      ["Artists", () => this.open("Artists", () => artists.map((a) => [a, () => this.open(a, () => ALBUMS.flatMap((x, i) => x[1] === a ? [[name(x), album(i)]] : []))]))],
      ["Songs", () => this.open("Songs", () => ALBUMS.flatMap((a, i) => SONGS.map((s, j) => [s, () => this.play(i, j)])))]];
  }
  settings() {
    const toggles = [["Shuffle"], ["Repeat"], ["Clicker", "clicker"], ["24 Hour Clock", "clock24"], ["Bluetooth", "bt", "ble"]].filter(([, ...n]) => !n.length || n.some((x) => this.has(x)));
    const flip = (k) => () => { this.off.has(k) ? this.off.delete(k) : this.off.add(k); };
    const list = toggles.map(([t]) => [t, flip(t), this.off.has(t) ? "Off" : "On"]);
    const plugins = () => feature.offers["2.0.4"].flatMap((g) => g.features).filter((f) => this.has(f.name)).map((f) => [f.title, flip(f.name), this.off.has(f.name) ? "Off" : "On"]);
    if (this.has("plugins")) list.push(["Plugins", () => this.open("Plugins", plugins)]);
    return list;
  }

  get page() { return this.stack.at(-1); }
  open(title, items) { this.stack.push({ title, items, row: 0, top: 0 }); }
  play(album, song) { this.track = { album, song, at: 0 }; this.playing = true; this.open("Now Playing"); }
  skip(n) { const t = this.track; t.song = (t.song + n + SONGS.length) % SONGS.length; t.at = 0; }

  move(rows, keys) {
    const p = this.page;
    if (!p.items) {
      this.volume = Math.max(0, Math.min(100, this.volume + (keys ? -rows : rows) * 4));
      this.shown = Date.now();
      return;
    }
    p.row = Math.max(0, Math.min(p.items().length - 1, p.row + rows));
    p.top = Math.max(p.row - 8, Math.min(p.top, p.row));
  }

  input(line) {
    const [what, arg] = line.split(" ");
    if (what === "rows") this.move(+arg, true);
    if (what === "wheel") {
      this.steps += +arg;
      const rows = Math.trunc(this.steps / 4);
      this.steps -= rows * 4;
      if (rows) this.move(rows, false);
    }
    if (what === "down") {
      if (arg === "menu" && this.stack.length > 1) this.stack.pop();
      if (arg === "select") this.page.items?.()[this.page.row]?.[1]();
      if (arg === "play") this.playing = !this.playing;
      if (arg === "next") this.skip(1);
      if (arg === "previous") this.track.at > 3 ? this.track.at = 0 : this.skip(-1);
    }
    this.draw();
  }

  text(s, x, y, size, colour, align = "left", max) {
    const c = this.c;
    c.font = `bold ${size}px Helvetica, Arial, sans-serif`;
    c.fillStyle = colour;
    c.textAlign = align;
    if (max && c.measureText(s).width > max) { while (s && c.measureText(s + "…").width > max) s = s.slice(0, -1); s += "…"; }
    c.fillText(s, x, y);
  }
  shade(y, h, ...stops) {
    const g = this.c.createLinearGradient(0, y, 0, y + h);
    stops.forEach((s, i) => g.addColorStop(i / (stops.length - 1), s));
    return g;
  }

  draw() {
    const c = this.c, p = this.page;
    c.fillStyle = "#fff"; c.fillRect(0, 0, W, H);
    if (p.items) {
      const items = p.items();
      for (let i = p.top; i < Math.min(items.length, p.top + 9); i++) {
        const y = BAR + (i - p.top) * LINE, on = i === p.row;
        if (on) { c.fillStyle = this.shade(y, LINE, "#09a4e1", "#0068d4"); c.fillRect(0, y, W, LINE); }
        const right = items[i][2];
        this.text(items[i][0], 6, y + 17.5, 15.5, on ? "#fff" : "#000", "left", right ? 240 : 285);
        if (right) this.text(right, W - 10, y + 17.5, 15.5, on ? "#fff" : "#666", "right");
        else if (on) { c.strokeStyle = "#fff"; c.lineWidth = 2; c.beginPath(); c.moveTo(302, y + 7); c.lineTo(307, y + 12); c.lineTo(302, y + 17); c.stroke(); }
      }
    } else this.now();
    c.fillStyle = this.shade(0, BAR, "#f4f4f4", "#b9bbbe"); c.fillRect(0, 0, W, BAR);
    this.text(p.title, 6, 15, 13, "#111", "left", 200);
    if (this.has("battery")) { c.fillStyle = "#3fae49"; c.fillRect(288, 5, 25, 11); this.text("84", 300.5, 14, 9.5, "#fff", "center"); }
    else { c.fillStyle = "#3fae49"; c.fillRect(288, 5, 21, 11); c.strokeStyle = "#555"; c.lineWidth = 1; c.strokeRect(287.5, 4.5, 26, 12); }
    c.fillStyle = "#1f86d6";
    if (this.playing) { c.beginPath(); c.moveTo(272, 5); c.lineTo(281, 10.5); c.lineTo(272, 16); c.fill(); } else { c.fillRect(272, 5, 3, 11); c.fillRect(277, 5, 3, 11); }
    this.changed?.(this.canvas);
  }

  now() {
    const c = this.c, t = this.track, [album, artist, year, colour] = ALBUMS[t.album], total = 187 + t.song * 11;
    c.fillStyle = colour; c.fillRect(12, 38, 136, 136);
    c.fillStyle = "rgb(255 255 255 / .16)";
    for (let i = 0; i < 5; i++) { c.beginPath(); c.arc(80, 106, 14 + i * 13, 0, 7); c.fill(); }
    this.text(SONGS[t.song], 160, 84, 17, "#000", "left", 150);
    this.text(artist, 160, 104, 12.5, "#444", "left", 150);
    this.text(this.has("albumyear") ? `${album} (${year})` : album, 160, 121, 12.5, "#444", "left", 150);
    this.text(`${t.song + 1} of ${SONGS.length}`, 160, 150, 12, "#444");
    if (this.has("badge")) { c.fillStyle = "#7a4bc2"; c.fillRect(160, 160, 34, 15); this.text("FLAC", 177, 171.5, 9.5, "#fff", "center"); this.text("16-bit 44.1 kHz", 199, 171.5, 9.5, "#444"); }
    const volume = Date.now() - (this.shown ?? 0) < 1500, part = volume ? this.volume / 100 : t.at / total;
    c.fillStyle = this.shade(207, 14, "#f7f7f7", "#dfdfdf"); c.fillRect(58, 207, 212, 14);
    c.fillStyle = "#dbdbdb"; c.fillRect(58, 207, 212, 1); c.fillStyle = "#bababa"; c.fillRect(58, 220, 212, 1);
    c.fillStyle = this.shade(207, 14, "#6483f0", "#2e90fd", "#56aeff");
    if (!volume && this.has("waveform")) for (let x = 0; x < 212 * part; x += 2) { const h = 5 + 9 * Math.abs(Math.sin(x * .7 + t.song) * Math.cos(x * .13 + t.album)); c.fillRect(58 + x, 214 - h, 2, 2 * h); }
    else c.fillRect(58, 207, 212 * part, 14);
    const time = (s) => `${Math.floor(s / 60)}:${String(Math.floor(s % 60)).padStart(2, "0")}`;
    this.text(volume ? "–" : time(t.at), 48, 219, 13, "#000", "right");
    this.text(volume ? "+" : "-" + time(total - t.at), 278, 219, 13, "#000");
    if (t.at >= total) this.skip(1);
  }

  watch(changed) {
    this.changed = changed;
    this.draw();
    const timer = setInterval(() => { if (this.playing) this.track.at += .5; if (!this.page.items) this.draw(); }, 500);
    return () => { clearInterval(timer); this.changed = null; };
  }
}
let ipod;

export const demo = {
  async info() {
    feature = await (await fetch(new URL("demo.json", import.meta.url))).json();
    ipod = new IPod();
    return { about: { version: "(demo)", recipes_summary: [] }, features: feature };
  },
  connect(onEvent) { tell = onEvent; setTimeout(() => tell(state()), 700); },
  async post(path, body) {
    if (path === "input") body.lines.forEach((l) => ipod.input(l));
    if (path === "stop") stop = true;
    if (path === "answer") { answer?.(body); answer = null; }
    if (path === "flow" && !busy) flow(body.flow, body);
  },
  openScreen(onEvent) { return ipod.watch((canvas) => onEvent({ event: "frame", canvas })); },
};
