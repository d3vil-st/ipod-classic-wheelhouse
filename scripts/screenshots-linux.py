#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
#
# The homepage's Linux screenshots: runs the GTK app in its screenshot demo
# (WHEELHOUSE_GUI_DEMO=shots: a simulated iPod, clicked through, no demo
# banner) on GTK's broadway backend, where no screen is needed; the app
# saves its own window at each page:
#
#   scripts/screenshots-linux.py --out site/img/linux --scheme dark -- ./wheelhouse
#   scripts/screenshots-linux.py --out ... --scheme ... --flatpak build-flatpak/build
#
# (--flatpak runs a local Flatpak build, scripts/flatpak-build.sh's, without
# installing it.)
#
# Writes <out>/<name>-<scheme>.png: the window at twice its size, its
# corners rounded, without its shadow (the homepage draws one). The app
# runs on a private session bus (so a WheelHouse already open on the
# desktop isn't the one activated). Needs gtk4-broadwayd.
import argparse
import os
import shutil
import signal
import subprocess
import sys
import tempfile
import time

DISPLAY = 7  # broadway display :7, socket broadway8.socket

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
    ap.add_argument("--ipod", choices=["classic", "video"], default="classic",
                    help="the simulated iPod; video: its start page, features and iPod Screen only")
    ap.add_argument("command", nargs="*", help="the app (after --)")
    a = ap.parse_args()
    if bool(a.command) == bool(a.flatpak):
        ap.error("give the app's command or --flatpak")
    # timeout(1) and CI cancel with SIGTERM: stop the app and broadwayd too.
    signal.signal(signal.SIGTERM, lambda *_: sys.exit("screenshots-linux: terminated"))
    out = os.path.abspath(a.out)
    os.makedirs(out, exist_ok=True)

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
        # A configuration of its own: no animations (with no browser on
        # broadway's display they never advance, and a progress bar stays
        # empty), and nothing of the desktop's WheelHouse.
        config = tempfile.TemporaryDirectory()
        os.makedirs(os.path.join(config.name, "gtk-4.0"))
        with open(os.path.join(config.name, "gtk-4.0", "settings.ini"), "w") as f:
            f.write("[Settings]\ngtk-enable-animations=0\n")
        appenv = {"GDK_BACKEND": "broadway", "BROADWAY_DISPLAY": f":{DISPLAY}",
                  "XDG_CONFIG_HOME": config.name,
                  "WHEELHOUSE_GUI_DEMO": "shots", "WHEELHOUSE_GUI_DEMO_IPOD": a.ipod, "WHEELHOUSE_GUI_SHOTS": out,
                  "WHEELHOUSE_GUI_SCHEME": a.scheme, "ADW_DEBUG_COLOR_SCHEME": f"prefer-{a.scheme}"}
        # The iPod Screen's picture (the demo's own is rows without text): a
        # copy where the sandbox can read it.
        shutil.copy(os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "docs", "screenshots",
                                 "video-albums.png" if a.ipod == "video" else "album-year.png"),
                    os.path.join(config.name, "screen.png"))
        appenv["WHEELHOUSE_GUI_DEMO_SCREEN"] = os.path.join(config.name, "screen.png")
        command = a.command
        if a.flatpak:  # the sandbox doesn't inherit the environment
            command = ["flatpak", "build", "--socket=session-bus",
                       f"--filesystem=xdg-run/broadway{DISPLAY + 1}.socket", f"--filesystem={out}",
                       f"--filesystem={config.name}",
                       *[f"--env={k}={v}" for k, v in appenv.items()], a.flatpak, "wheelhouse"]
        bus = tempfile.NamedTemporaryFile("w", suffix=".conf")
        bus.write(BUS_CONFIG)
        bus.flush()
        app = subprocess.Popen(["dbus-run-session", f"--config-file={bus.name}", "--", *command],
                               env=dict(os.environ, **appenv), start_new_session=True)
        procs.append(app)
        try:
            app.wait(a.timeout)
        except subprocess.TimeoutExpired:
            sys.exit("screenshots-linux: timed out")
        shots = sorted(f for f in os.listdir(out) if f.endswith(f"-{a.scheme}.png"))
        if not shots:
            sys.exit("screenshots-linux: no shots (is it a GTK build with WHEELHOUSE_GUI_DEMO=shots?)")
        for f in shots:
            print(os.path.join(out, f))
        config.cleanup()
    finally:
        stop()


if __name__ == "__main__":
    main()
