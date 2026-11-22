#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
#
# The homepage's Linux screenshots: runs the GTK app in its screenshot demo
# (WHEELHOUSE_GUI_DEMO=shots: a simulated iPod, clicked through, no demo
# banner) on GTK's broadway backend, and captures the window from a
# headless Chromium each time the app prints "shot <name>":
#
#   scripts/screenshots-linux.py --out site/img/linux --scheme dark -- ./wheelhouse
#   scripts/screenshots-linux.py --out ... --scheme ... --flatpak build-flatpak/build
#
# (--flatpak runs a local Flatpak build, scripts/flatpak-build.sh's, without
# installing it.)
#
# Writes <out>/<name>-<scheme>.png: the window with its shadow, on a
# transparent background. The app runs on a private session bus (so a
# WheelHouse already open on the desktop isn't the one activated). Needs
# gtk4-broadwayd and Python's playwright; CHROME=<path> uses that browser
# instead of Playwright's own Chromium.
import argparse
import os
import shutil
import signal
import subprocess
import sys
import tempfile
import time

from playwright.sync_api import sync_playwright

DISPLAY = 7  # broadway display :7: http://127.0.0.1:8087/, socket broadway8.socket

# The private session bus: no service activation. A portal started on it
# would be a second document portal, which unmounts the desktop's own
# (/run/user/<uid>/doc) when it exits.
BUS_CONFIG = """<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:tmpdir=/tmp</listen>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>
"""


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--out", required=True)
    ap.add_argument("--scheme", choices=["light", "dark"], required=True)
    ap.add_argument("--timeout", type=float, default=90, help="seconds for the whole run")
    ap.add_argument("--flatpak", metavar="DIR", help="run this Flatpak build directory's app")
    ap.add_argument("command", nargs="*", help="the app (after --)")
    a = ap.parse_args()
    if bool(a.command) == bool(a.flatpak):
        ap.error("give the app's command or --flatpak")
    # timeout(1) and CI cancel with SIGTERM: stop the app and broadwayd too.
    signal.signal(signal.SIGTERM, lambda *_: sys.exit("screenshots-linux: terminated"))
    os.makedirs(a.out, exist_ok=True)

    broadwayd = shutil.which("gtk4-broadwayd") or shutil.which("broadwayd")
    if not broadwayd:
        sys.exit("screenshots-linux: no gtk4-broadwayd")
    procs = []

    def stop():
        for p in reversed(procs):
            if p.poll() is None:
                os.killpg(p.pid, signal.SIGTERM)
        for p in procs:
            try:
                p.wait(5)
            except subprocess.TimeoutExpired:
                os.killpg(p.pid, signal.SIGKILL)

    try:
        procs.append(subprocess.Popen([broadwayd, f":{DISPLAY}"], start_new_session=True,
                                      stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL))
        time.sleep(1)
        appenv = {"GDK_BACKEND": "broadway", "BROADWAY_DISPLAY": f":{DISPLAY}",
                  "WHEELHOUSE_GUI_DEMO": "shots", "ADW_DEBUG_COLOR_SCHEME": f"prefer-{a.scheme}"}
        command = a.command
        if a.flatpak:  # the sandbox doesn't inherit the environment
            command = ["flatpak", "build", "--socket=session-bus",
                       f"--filesystem=xdg-run/broadway{DISPLAY + 1}.socket",
                       *[f"--env={k}={v}" for k, v in appenv.items()], a.flatpak, "wheelhouse"]
        bus = tempfile.NamedTemporaryFile("w", suffix=".conf")
        bus.write(BUS_CONFIG)
        bus.flush()
        app = subprocess.Popen(["dbus-run-session", f"--config-file={bus.name}", "--", *command], env=dict(os.environ, **appenv),
                               start_new_session=True,
                               stdout=subprocess.PIPE, text=True, bufsize=1)
        procs.append(app)

        with sync_playwright() as pw:
            chrome = os.environ.get("CHROME")
            browser = pw.chromium.launch(executable_path=chrome) if chrome else pw.chromium.launch()
            page = browser.new_page(viewport={"width": 1200, "height": 1000}, device_scale_factor=2)
            page.goto(f"http://127.0.0.1:{8080 + DISPLAY}/")
            end = time.time() + a.timeout
            shots = 0
            for line in app.stdout:
                if time.time() > end:
                    sys.exit("screenshots-linux: timed out")
                line = line.strip()
                if not line.startswith("shot "):
                    continue
                name = line.split(" ", 1)[1]
                # The window's surface: the first top-level div (its size
                # includes the shadow).
                window = page.locator("body > div").first
                path = os.path.join(a.out, f"{name}-{a.scheme}.png")
                window.screenshot(path=path, omit_background=True)
                print(path)
                shots += 1
            browser.close()
        if shots == 0:
            sys.exit("screenshots-linux: the app printed no shots (is it a GTK build with WHEELHOUSE_GUI_DEMO=shots?)")
    finally:
        stop()


if __name__ == "__main__":
    main()
