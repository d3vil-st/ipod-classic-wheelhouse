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
            "status_note": "Add Bluetooth audio, FLAC, Opus, Vorbis, Album Year and more",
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
    /// app's autoplayShots, one after another (independent timers let the
    /// quit overtake the last shot when the app was busy).
    @MainActor static func autoplayShots(_ model: AppModel) {
        let env = ProcessInfo.processInfo.environment
        let dir = URL(fileURLWithPath: env["WHEELHOUSE_GUI_SHOTS"] ?? ".")
        let scheme = env["WHEELHOUSE_GUI_SCHEME"] == "dark" ? "dark" : "light"
        NSApp.appearance = NSAppearance(named: scheme == "dark" ? .darkAqua : .aqua)
        let plan = Plan(firmware: "2.0.4", profile: "full", summary: "everything", update: false, freebooted: false)
        // The GTK app's window size, in front.
        func arrange() {
            guard let window = NSApp.windows.first(where: { $0.isVisible && $0.contentView != nil }) else { return }
            window.setContentSize(NSSize(width: 560, height: 640))
            window.center()
            NSApp.activate(ignoringOtherApps: true)
            window.makeKeyAndOrderFront(nil)
        }
        let script: [(Double, () -> Void)] = [
            (1, { arrange() }),
            (4, { shot("welcome", dir, scheme) }),
            (5, { model.page = .choose }),
            (11, { shot("choose", dir, scheme) }),
            (14, { model.page = .confirm(plan) }),
            (16, { shot("confirm", dir, scheme) }),
            (18, { model.install(plan) }),
            (30, { shot("progress", dir, scheme) }), // flashing
            (38, { shot("done", dir, scheme) }),
            (39, { model.openScreen() }), // the iPod Screen, on the core's demo iPod
            (40, {
                if let w = NSApp.windows.first(where: { $0.title == "iPod Screen" }) {
                    w.setContentSize(NSSize(width: 440, height: 760))
                    w.makeKeyAndOrderFront(nil)
                }
            }),
            (44, { shot("screen", dir, scheme, titled: "iPod Screen") }),
            (46, { NSApp.terminate(nil) }),
        ]
        Task { @MainActor in
            let start = Date()
            for (at, f) in script {
                let wait = at - Date().timeIntervalSince(start)
                if wait > 0 { try? await Task.sleep(nanoseconds: UInt64(wait * 1e9)) }
                f()
            }
        }
    }

    /// Saves the app's window, title bar included, as a PNG: as the window
    /// server composes it, at the screen's scale (AppKit's own drawing of
    /// the window leaves the start page blank: its grouped form), or else
    /// as AppKit draws it, at twice its size.
    @MainActor static func shot(_ name: String, _ dir: URL, _ scheme: String, titled: String? = nil) {
        let url = dir.appendingPathComponent("\(name)-\(scheme).png")
        guard let window = NSApp.windows.first(where: {
            $0.isVisible && $0.contentView != nil && (titled == nil || $0.title == titled)
        }),
              let frame = window.contentView?.superview ?? window.contentView else {
            say("shot \(name): no window")
            return
        }
        frame.layoutSubtreeIfNeeded()
        window.displayIfNeeded()
        // The window server's picture, unless it comes back empty (newer
        // macOS without screen recording permission): then AppKit's.
        let composed = windowServer(window).flatMap { blank($0) ? nil : $0 }
        save(composed ?? cached(frame), url, name)
    }

    /// blank: every pixel transparent, as CGWindowListCreateImage gives
    /// where it may not read the screen.
    @MainActor static func blank(_ rep: NSBitmapImageRep) -> Bool {
        let step = 4
        for y in stride(from: 0, to: rep.pixelsHigh, by: step) {
            for x in stride(from: 0, to: rep.pixelsWide, by: step) {
                if let c = rep.colorAt(x: x, y: y), c.alphaComponent > 0 { return false }
            }
        }
        return true
    }

    /// The view drawn by AppKit into a bitmap at twice its size.
    @MainActor static func cached(_ view: NSView) -> NSBitmapImageRep? {
        let bounds = view.bounds
        guard let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: Int(bounds.width * 2),
                                         pixelsHigh: Int(bounds.height * 2), bitsPerSample: 8, samplesPerPixel: 4,
                                         hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB,
                                         bytesPerRow: 0, bitsPerPixel: 0) else { return nil }
        rep.size = bounds.size
        view.cacheDisplay(in: bounds, to: rep)
        return rep
    }

    /// The window as the window server composes it (CGWindowListCreateImage,
    /// looked up at run time: newer SDKs hide it). An app's own window needs
    /// no screen recording permission.
    @MainActor static func windowServer(_ window: NSWindow) -> NSBitmapImageRep? {
        typealias Create = @convention(c) (CGRect, UInt32, UInt32, UInt32) -> Unmanaged<CGImage>?
        guard let sym = dlsym(UnsafeMutableRawPointer(bitPattern: -2), "CGWindowListCreateImage") else { return nil }
        let create = unsafeBitCast(sym, to: Create.self)
        // kCGWindowListOptionIncludingWindow; kCGWindowImageBoundsIgnoreFraming | kCGWindowImageBestResolution
        guard let image = create(.null, 1 << 3, UInt32(window.windowNumber), 1 << 0 | 1 << 3)?.takeRetainedValue()
        else { return nil }
        return NSBitmapImageRep(cgImage: image)
    }

    static func save(_ rep: NSBitmapImageRep?, _ url: URL, _ name: String) {
        do {
            guard let rep else { throw CocoaError(.fileWriteUnknown) }
            try FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
            guard let png = rep.representation(using: .png, properties: [:]) else { throw CocoaError(.fileWriteUnknown) }
            try png.write(to: url)
            say("shot \(name) \(url.path) \(rep.pixelsWide)x\(rep.pixelsHigh)")
        } catch {
            say("shot \(name): \(error)")
        }
    }

    /// A line on stdout, now (print's is buffered when stdout is a pipe).
    static func say(_ line: String) {
        FileHandle.standardOutput.write(Data((line + "\n").utf8))
    }
}
