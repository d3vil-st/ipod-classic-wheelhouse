// SPDX-License-Identifier: GPL-3.0-or-later

import Foundation

// The JSON the Go core writes (internal/flow/jsonui.go, `status`,
// `features --json`).

struct Status: Decodable {
    let diskMode: Bool
    let dfu: Bool
    let usbAccess: Bool
    let usbAccessNote: String
    let sandbox: String
    // The refusal while more than one iPod is connected ("" otherwise;
    // nil from an older core).
    let ipodsError: String?
    // An iPod with video (5G/5.5G) is connected (nil from an older core).
    let ipodVideo: Bool?
    // The iPod is a USB device of a plugin's, not a disk: "screen" (Screen
    // Sharing), "audio" (the USB DAC), or "" / nil.
    let usbMode: String?
}

struct IPod: Decodable, Equatable {
    let model: String
    let firmware: String
    let runningFirmware: String
    let internalBuild: String
    let serial: String
    let firewireGuid: String
    let language: String
    let diskFormat: String
    let diskBytes: Int64
    let ramMb: Int
    let corruptData: Bool
    let supported: Bool
    let supportNote: String?
    let bootloaderPatched: Bool
    let bootloaderSince: String?
    // How the patch is known: "running" (the iPod runs custom firmware:
    // certain), else only wheelhouse's record ("install", "user"), which a
    // restore by another tool leaves behind.
    let bootloaderHow: String?
    // The custom firmware it runs, when it names itself (bluewheel's
    // sysinfo), and how that compares with what this app installs:
    // update is "current", "available", "ipod-newer" or "different".
    let runningProfile: String?
    let runningVersion: String?
    let update: String?
    let availableVersion: String?
    // The welcome page's "This iPod" group in the words the other front
    // ends use (flow.Summarize); nil from an older core.
    let summary: IPodSummary?
}

struct IPodSummary: Decodable, Equatable {
    let title: String
    let subtitle: String
    let status: String
    let statusNote: String
    let warning: Bool?
    let details: [IPodDetail]
}

struct IPodDetail: Decodable, Equatable {
    let label: String
    let value: String
    let copy: Bool?
}

struct Feature: Decodable, Identifiable, Hashable {
    let name: String
    let title: String
    let description: String
    let firmwares: [String]
    var id: String { name }
}

struct Variant: Decodable {
    let description: String
    let needsAny: [String]
}

struct Manifest: Decodable {
    let features: [Feature]
    let groups: [String: [String]]
    let excludes: [String: [String]]
    let variants: [String: Variant]
    let presets: [String: [String: [String]]]
}

struct FeaturesInfo: Decodable {
    let manifest: Manifest
    let embedded: [String: [String]]
    /// Features every install carries (sysinfo): not offered, but named.
    let alwaysOn: [String]?
    /// Per firmware installed as plugins of one base firmware (the
    /// Classic's): the features offered. Any combination of them installs,
    /// named as a feature set is; a firmware not here installs the feature
    /// sets in `embedded`.
    let plugins: [String: [Feature]]?
}

/// `version --json`: the core's version and its recipes'.
struct VersionInfo: Decodable {
    let version: String
    let recipesVersion: String
    let recipes: Int
    /// What the recipes install, a line per iPod family.
    let recipesSummary: [String]?
}

/// `check-update --json`: a newer release, or {} (nothing newer, or
/// nothing could be learned).
struct UpdateInfo: Decodable {
    let version: String?
    let url: String?
}

struct FlowEvent: Decodable {
    let event: String
    let n: Int?
    let total: Int?
    let title: String?
    let text: String?
    let label: String?
    let fraction: Double?
    let message: String?
    let value: Bool?   // abortable: stopping is possible now
    let aborted: Bool? // error: the user stopped the flow
    let written: Bool? // error: something was written to the iPod (Restore is worth offering)
    let note: String?  // error: what to say after the message ("" for a stop)
    let kind: String?  // confirm: what is asked ("erase-data", or "format" for a blank disk)
    let choices: [String]? // confirm: the filesystems offered (here one: hfsplus)
}

/// Core runs the Go core.
enum Core {
    static var url: URL {
        if let dev = ProcessInfo.processInfo.environment["WHEELHOUSE_CORE"] {
            return URL(fileURLWithPath: dev)
        }
        return Bundle.main.bundleURL.appendingPathComponent("Contents/Helpers/wheelhouse")
    }

    private static let decoder: JSONDecoder = {
        let d = JSONDecoder()
        d.keyDecodingStrategy = .convertFromSnakeCase
        return d
    }()

    private static func process(_ args: [String]) -> (Process, Pipe, Pipe) {
        let p = Process()
        p.executableURL = url
        p.arguments = args
        let out = Pipe(), err = Pipe()
        p.standardOutput = out
        p.standardError = err
        p.standardInput = FileHandle.nullDevice
        return (p, out, err)
    }

    /// Runs a command whose stdout is one JSON value; nil on failure.
    static func json<T: Decodable>(_ type: T.Type, _ args: String...) async -> T? {
        if let canned = Demo.json(args) { return try? decoder.decode(T.self, from: canned) }
        return await Task.detached {
            let (p, out, _) = process(args)
            do { try p.run() } catch { return nil }
            let data = out.fileHandleForReading.readDataToEndOfFile()
            p.waitUntilExit()
            guard p.terminationStatus == 0 else { return nil }
            return try? decoder.decode(T.self, from: data)
        }.value
    }

    /// Runs a flow (install / update / restore ... --json --yes), handing
    /// each event to onEvent on the main actor. Returns the error message,
    /// or nil on success. The core asks for the administrator password
    /// itself (macOS lets only root take over the iPod's USB connection).
    /// The running flow's stdin: `stop()` asks it to stop ("abort"), which
    /// the core takes only where nothing is being written to the iPod;
    /// `answerErase()` answers its confirm event.
    @MainActor static var control: FileHandle?

    @MainActor static func stop() {
        if Demo.on { Demo.stopRequested = true }
        try? control?.write(contentsOf: Data("abort\n".utf8))
    }

    /// Answers the flow's confirm event (may the music partition be erased):
    /// the core waits for it with nothing written.
    @MainActor static func answerErase(_ erase: Bool) {
        try? control?.write(contentsOf: Data((erase ? "erase-data\n" : "keep-data\n").utf8))
    }

    static func flow(_ args: [String], onEvent: @escaping @MainActor (FlowEvent) -> Void) async -> String? {
        if Demo.on { return await Demo.flow(args, onEvent: onEvent) }
        let (p, out, err) = process(args)
        let input = Pipe()
        p.standardInput = input
        do { try p.run() } catch { return error.localizedDescription }
        await MainActor.run { control = input.fileHandleForWriting }
        defer { Task { @MainActor in control = nil } }
        var failure: String?
        var closed = false
        do {
            for try await line in out.fileHandleForReading.bytes.lines {
                guard let data = line.data(using: .utf8),
                      let e = try? decoder.decode(FlowEvent.self, from: data) else { continue }
                if e.event == "error" { failure = e.message ?? "failed" }
                if e.event == "done" || e.event == "error" { closed = true }
                await onEvent(e)
                if closed { break }
            }
        } catch {
            failure = error.localizedDescription
        }
        // The closing event ends the flow: waiting for the core (and sudo
        // around it) to exit would keep its result from the user if that hangs.
        if closed { return failure }
        p.waitUntilExit()
        if p.terminationStatus != 0 {
            let text = String(data: err.fileHandleForReading.readDataToEndOfFile(), encoding: .utf8) ?? ""
            failure = text.trimmingCharacters(in: .whitespacesAndNewlines)
            if failure?.isEmpty ?? true { failure = "the core exited with \(p.terminationStatus)" }
        }
        return failure
    }

    /// Runs a plain command and returns its output (uninstall).
    static func text(_ args: String...) async -> (ok: Bool, output: String) {
        await Task.detached {
            let (p, out, err) = process(args)
            do { try p.run() } catch { return (false, error.localizedDescription) }
            let o = out.fileHandleForReading.readDataToEndOfFile()
            let e = err.fileHandleForReading.readDataToEndOfFile()
            p.waitUntilExit()
            let text = (String(data: o, encoding: .utf8) ?? "") + (String(data: e, encoding: .utf8) ?? "")
            return (p.terminationStatus == 0, text)
        }.value
    }
}
