// SPDX-License-Identifier: GPL-3.0-or-later

import AppKit
import Foundation

/// WHEELHOUSE_GUI_DEMO=1 runs the app against a simulated iPod classic
/// 160 GB (2.0.4), as the GTK and Win32 apps' demo does: the core is asked
/// only for what doesn't touch an iPod (features, version), and the flows
/// are scripted. =shots also clicks through the install, saving the
/// homepage's screenshots as <WHEELHOUSE_GUI_SHOTS>/<page>-<scheme>.png
/// (WHEELHOUSE_GUI_SCHEME=light or dark).
enum Demo {
    static let mode = ProcessInfo.processInfo.environment["WHEELHOUSE_GUI_DEMO"] ?? ""
    static var on: Bool { !mode.isEmpty }
    @MainActor static var stopRequested = false

    /// The core's JSON answer to args, simulated; nil to ask the real core.
    static func json(_ args: [String]) -> Data? {
        guard on, let command = args.first else { return nil }
        let value: Any
        switch command {
        case "status":
            value = ["disk_mode": true, "dfu": false, "usb_access": true, "usb_access_note": "",
                     "sandbox": "", "ipods_error": "", "ipod_video": false] as [String: Any]
        case "identify":
            value = ipod
        case "check-update":
            value = [String: Any]()
        default:
            return nil
        }
        return try? JSONSerialization.data(withJSONObject: value)
    }

    static let ipod: [String: Any] = [
        "model": "iPod classic (late 2009)", "firmware": "2.0.4", "running_firmware": "2.0.4",
        "internal_build": "9.0.4", "serial": "DEMO0000000", "firewire_guid": "000A27000DEM0000",
        "language": "en-US", "disk_format": "HFS+", "disk_bytes": 160_041_885_696, "ram_mb": 64,
        "corrupt_data": false, "supported": true, "bootloader_patched": false,
        "summary": [
            "title": "iPod classic (late 2009)", "subtitle": "Apple's firmware 2.0.4",
            "status": "Ready for custom firmware",
            "status_note": "Add Bluetooth audio, Additional formats, Album Year and more",
            "details": [
                ["label": "Serial number", "value": "DEMO0000000", "copy": true],
                ["label": "Capacity", "value": "160.0 GB"],
                ["label": "Disk format", "value": "Mac (HFS+)"],
            ] as [[String: Any]],
        ] as [String: Any],
    ]

    private static let decoder: JSONDecoder = {
        let d = JSONDecoder()
        d.keyDecodingStrategy = .convertFromSnakeCase
        return d
    }()

    /// A scripted flow: the install's steps, as the Go demo backends run them.
    static func flow(_ args: [String], onEvent: @escaping @MainActor (FlowEvent) -> Void) async -> String? {
        await MainActor.run { stopRequested = false }
        func send(_ e: [String: Any]) async {
            guard let data = try? JSONSerialization.data(withJSONObject: e),
                  let ev = try? decoder.decode(FlowEvent.self, from: data) else { return }
            await onEvent(ev)
        }
        func pause(_ seconds: Double) async -> Bool {
            try? await Task.sleep(nanoseconds: UInt64(seconds * 1e9))
            return await MainActor.run { stopRequested }
        }
        let steps = ["Read the iPod", "Put the iPod into DFU mode", "Get and decrypt Apple's firmware",
                     "Install the bootloader patch", "Restart into Apple's firmware", "Flash the custom firmware",
                     "Restart", "Check that it started"]
        for (i, title) in steps.enumerated() {
            await send(["event": "abortable", "value": i != 3 && i != 5 && i != 6])
            await send(["event": "step", "n": i + 1, "total": steps.count, "title": title])
            var stopped = false
            switch i {
            case 0:
                await send(["event": "info", "text": "the model was read before the install began (firmware 2.0.4)"])
            case 1:
                await send(["event": "instruct", "text": "Now hold Menu+Select about 8 seconds, until the screen goes blank."])
                await send(["event": "info", "text": "waiting for the iPod in DFU mode…"])
                stopped = await pause(3)
                await send(["event": "info", "text": "iPod in DFU mode"])
            case 2:
                await send(["event": "info", "text": "Preparing Apple's firmware on the iPod: about 5 minutes, only this once."])
                for f in stride(from: 0.0, through: 1, by: 0.04) where !stopped {
                    await send(["event": "progress", "label": "Decrypting", "fraction": f])
                    stopped = await pause(0.12)
                }
                await send(["event": "info", "text": "Custom firmware built and checked."])
                if !stopped { stopped = await pause(1) }
            case 4:
                await send(["event": "instruct", "text": "The iPod restarts into its own firmware; reconnect the cable if it asks."])
                stopped = await pause(2)
            case 5:
                for f in stride(from: 0.0, through: 1, by: 0.05) {
                    await send(["event": "progress", "label": "Flashing", "fraction": f])
                    _ = await pause(0.15)
                }
            default:
                stopped = await pause(0.8)
            }
            if stopped {
                await send(["event": "error", "message": "stopped: nothing was written to the iPod (demo)",
                            "aborted": true, "written": false, "note": ""])
                return "stopped: nothing was written to the iPod (demo)"
            }
        }
        await send(["event": "done"])
        return nil
    }

    // MARK: screenshots

    /// The screenshot demo: the same pages, at the same times, as the GTK
    /// app's autoplayShots.
    @MainActor static func autoplayShots(_ model: AppModel) {
        let env = ProcessInfo.processInfo.environment
        let dir = URL(fileURLWithPath: env["WHEELHOUSE_GUI_SHOTS"] ?? ".")
        let scheme = env["WHEELHOUSE_GUI_SCHEME"] == "dark" ? "dark" : "light"
        NSApp.appearance = NSAppearance(named: scheme == "dark" ? .darkAqua : .aqua)
        let plan = Plan(firmware: "2.0.4", profile: "full", summary: "everything", update: false, freebooted: false)
        let script: [(Double, () -> Void)] = [
            (2, { shot("welcome", dir, scheme) }),
            (3, { model.page = .choose }),
            (9, { shot("choose", dir, scheme) }),
            (12, { model.page = .confirm(plan) }),
            (14, { shot("confirm", dir, scheme) }),
            (16, { model.install(plan) }),
            (28, { shot("progress", dir, scheme) }), // flashing
            (36, { shot("done", dir, scheme) }),
            (38, { NSApp.terminate(nil) }),
        ]
        for (at, f) in script {
            Task { @MainActor in
                try? await Task.sleep(nanoseconds: UInt64(at * 1e9))
                f()
            }
        }
    }

    /// Saves the app's window, title bar included, as a PNG.
    @MainActor static func shot(_ name: String, _ dir: URL, _ scheme: String) {
        let url = dir.appendingPathComponent("\(name)-\(scheme).png")
        guard let window = NSApp.windows.first(where: { $0.isVisible && $0.contentView != nil }),
              let frame = window.contentView?.superview ?? window.contentView,
              let rep = frame.bitmapImageRepForCachingDisplay(in: frame.bounds) else {
            say("shot \(name): no window")
            return
        }
        frame.cacheDisplay(in: frame.bounds, to: rep)
        do {
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            guard let png = rep.representation(using: .png, properties: [:]) else { throw CocoaError(.fileWriteUnknown) }
            try png.write(to: url)
            say("shot \(name) \(url.path)")
        } catch {
            say("shot \(name): \(error)")
        }
    }

    /// A line on stdout, now (print's is buffered when stdout is a pipe).
    static func say(_ line: String) {
        FileHandle.standardOutput.write(Data((line + "\n").utf8))
    }
}
