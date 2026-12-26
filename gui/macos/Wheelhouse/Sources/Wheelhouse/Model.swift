// SPDX-License-Identifier: GPL-3.0-or-later

import Foundation
import SwiftUI

/// One step of a running flow, as the core reports it.
struct StepRow: Identifiable {
    let id: Int
    var title: String
    var note = ""
    var state: Phase = .pending
    enum Phase { case pending, running, done, failed }
}

enum Page: Equatable {
    case welcome
    case choose
    case confirm(Plan)
    case restoreConfirm
    case running(String)
    case uninstall
}

/// A flow to run next from the outcome of the one that ran (the iPod with
/// video's check, then its write).
struct NextFlow {
    let label: String // the button
    let title: String // the running page's
    let args: [String]
}

/// The iPod with video's firmware (device.VideoFirmware).
let videoFirmware = "1.3"

/// What the user chose to install.
struct Plan: Equatable {
    var firmware: String
    var profile: String // bundle.Name: features joined by "+", or "core"
    var summary: String
    var update: Bool // keep the bootloader patch (wheelhouse update)
    var freebooted: Bool // the user says it has the patch (not recorded)
}

@MainActor
final class AppModel: ObservableObject {
    @Published var page: Page = .welcome
    @Published var status: Status?
    @Published var ipod: IPod?
    @Published var features: FeaturesInfo?
    @Published var running = false
    /// A newer release on GitHub, if there is one (checked once, quietly).
    @Published var newer: UpdateInfo?
    /// Opens Window › iPod Screen (the main window's view sets it: SwiftUI
    /// opens windows from views).
    var openScreen: () -> Void = {}

    // The running flow.
    @Published var steps: [StepRow] = []
    @Published var instruction: String?
    /// The core's question, while it waits: may the music partition be erased,
    /// or (eraseIsFormat) a disk with no filesystem formatted.
    @Published var eraseQuestion: String?
    @Published var eraseIsFormat = false
    @Published var progressLabel = ""
    @Published var progress: Double?
    @Published var log = ""
    @Published var canStop = false // nothing is being written: Stop works
    @Published var stoppedFlow = false
    /// The flow ended: its outcome shows under the steps (no page of its own).
    @Published var finished = false
    @Published var failure: String?
    /// The failed or stopped flow had begun writing to the iPod: offer Restore,
    /// not Try again.
    @Published var written = true
    @Published var note = ""
    /// What the finished flow's outcome offers to run next (the iPod with
    /// video: the write, after its check).
    @Published var next: NextFlow?

    private var last: (String, [String], NextFlow?)? // the flow Try again runs again

    private var timer: Timer?
    private var reading = false

    func start() {
        Task { features = await Core.json(FeaturesInfo.self, "features") }
        Task {
            if let u = await Core.json(UpdateInfo.self, "check-update", "--json"), u.version != nil {
                newer = u
            }
        }
        refresh()
        timer = Timer.scheduledTimer(withTimeInterval: 1, repeats: true) { [weak self] _ in
            Task { @MainActor in self?.refresh() }
        }
    }

    /// Connection state, and the iPod's details once per connection (from
    /// its mounted volume: no password needed).
    func refresh() {
        guard !running else { return } // the flow owns the iPod meanwhile
        Task {
            let s = await Core.json(Status.self, "status")
            status = s
            if !(s?.ipodsError ?? "").isEmpty {
                ipod = nil // several iPods: none of them is "this iPod"
            } else if (s?.diskMode == true && s?.dfu != true) || s?.ipodVideo == true {
                if ipod == nil && !reading {
                    reading = true
                    ipod = await Core.json(IPod.self, "identify", "--json")
                    reading = false
                }
            } else {
                ipod = nil
            }
        }
    }

    // MARK: flows

    func install(_ plan: Plan) {
        if plan.firmware == videoFirmware {
            // A check first (the dry run: Apple's firmware, the build, the
            // plan; nothing written), then the write from its outcome.
            let args = ["install", "--json", "--yes", "--fw", videoFirmware, "--profile", plan.profile]
            run("Checking", args + ["--dry-run"], then: NextFlow(label: "Install", title: "Installing", args: args))
            return
        }
        var args = [plan.update ? "update" : "install", "--json", "--yes",
                    "--fw", plan.firmware, "--profile", plan.profile]
        if plan.update && plan.freebooted { args.append("--freebooted") }
        run(plan.update ? "Updating" : "Installing", args)
    }

    func restore() { run("Restoring", ["restore", "--json", "--yes"]) }

    /// The iPod with video: Apple's 1.3 back, after a check.
    func restoreVideo() {
        let args = ["restore", "--json", "--yes", "--fw", videoFirmware]
        run("Checking", args + ["--dry-run"], then: NextFlow(label: "Restore", title: "Restoring", args: args))
    }

    /// Runs the flow the finished one's outcome offers.
    func runNext() {
        if let n = next { run(n.title, n.args) }
    }

    func stop() { canStop = false; Core.stop() }

    func answerErase(_ erase: Bool) {
        eraseQuestion = nil
        log += erase ? "> yes\n" : "> no\n"
        Core.answerErase(erase)
    }

    func again() {
        if let l = last { run(l.0, l.1, then: l.2) }
    }

    private func run(_ title: String, _ args: [String], then: NextFlow? = nil) {
        last = (title, args, then)
        next = then
        written = true
        note = ""
        canStop = false
        stoppedFlow = false
        finished = false
        failure = nil
        steps = []
        instruction = nil
        eraseQuestion = nil
        progress = nil
        log = ""
        running = true
        page = .running(title)
        Task {
            let error = await Core.flow(args) { [weak self] e in self?.handle(e) }
            running = false
            canStop = false
            eraseQuestion = nil
            if let i = steps.lastIndex(where: { $0.state == .running }) {
                steps[i].state = error == nil ? .done : (stoppedFlow ? .pending : .failed)
            }
            if let error { log += "error: \(error)\n" }
            ipod = nil // read again: the iPod restarted
            failure = error
            finished = true
            page = .running(error == nil ? (next != nil ? "Ready" : "Done") : (stoppedFlow ? "Stopped" : "Failed"))
        }
    }

    private func handle(_ e: FlowEvent) {
        switch e.event {
        case "step":
            for i in steps.indices where steps[i].state == .running { steps[i].state = .done }
            let n = e.n ?? (steps.count + 1)
            let title = e.title ?? ""
            if let i = steps.firstIndex(where: { $0.id == n }) {
                steps[i].title = title
                steps[i].state = .running
            } else {
                steps.append(StepRow(id: n, title: title, state: .running))
            }
            instruction = nil
            progress = nil
            log += "== \(title)\n"
        case "info":
            let text = e.text ?? ""
            log += text + "\n"
            if let i = steps.lastIndex(where: { $0.state == .running }) {
                steps[i].note = text.components(separatedBy: "\n").first ?? text
            }
        case "log":
            log += (e.text ?? "") + "\n"
        case "instruct":
            instruction = e.text
            log += "> " + (e.text ?? "") + "\n"
        case "abortable":
            canStop = e.value ?? false
        case "confirm":
            log += "? " + (e.text ?? "") + "\n"
            if e.kind == "erase-data" || e.kind == "format" {
                eraseIsFormat = e.kind == "format"
                eraseQuestion = e.text ?? ""
            } else {
                Core.answerErase(false) // a question this app doesn't know: no
            }
        case "error":
            stoppedFlow = e.aborted ?? false
            written = e.written ?? true
            note = e.note ?? ""
        case "progress":
            instruction = nil
            progressLabel = e.label ?? ""
            progress = e.fraction
        default:
            break
        }
    }
}

/// The feature rules (bluewheel's manifest), as bundle.Manifest applies them.
struct Selection: Equatable {
    var chosen: Set<String>
    var demo = false
    var alwaysOn: [String] = [] // carried by every install, not offered
    /// The features offered on a firmware installed as plugins, in order
    /// (the manifest's that are plugins, then the Plugins menu); nil: the
    /// manifest's.
    var offered: [Feature]? = nil
    /// Whether this build has the demo variant for the firmware.
    var demoBuilt = true

    /// Where a first install starts (bundle.Manifest.DefaultFor): the
    /// default preset, or everything on a firmware without one.
    static func preset(_ m: Manifest, _ fw: String, alwaysOn: [String]) -> Selection {
        Selection(chosen: Set(m.presets["default"]?[fw] ?? m.presets["full"]?[fw] ?? []), alwaysOn: alwaysOn)
    }

    /// What the iPod runs now, from the name it reports ("bt+formats+sysinfo+demo").
    static func running(_ profile: String, alwaysOn: [String]) -> Selection {
        let parts = profile.split(separator: "+").map(String.init)
        return Selection(chosen: Set(parts.filter { $0 != "demo" && $0 != "core" }),
                         demo: parts.contains("demo"), alwaysOn: alwaysOn)
    }

    func excluded(_ f: String, _ m: Manifest) -> String? {
        m.excludes[f]?.first(where: { chosen.contains($0) })
    }

    /// The chosen features (not the always-on ones).
    func names(_ m: Manifest, _ fw: String) -> [String] {
        let pool = offered ?? m.features.filter { $0.firmwares.contains(fw) }
        return pool.filter { chosen.contains($0.name) && excluded($0.name, m) == nil && !alwaysOn.contains($0.name) }
            .map(\.name)
    }

    func demoAllowed(_ m: Manifest) -> Bool {
        demoBuilt && (m.variants["demo"]?.needsAny ?? []).contains(where: chosen.contains)
    }

    /// The recipe name (bundle.Name).
    func profile(_ m: Manifest, _ fw: String) -> String {
        let extra = m.features.filter { $0.firmwares.contains(fw) && alwaysOn.contains($0.name) }.map(\.name)
        var name = (names(m, fw) + extra).sorted().joined(separator: "+")
        if name.isEmpty { name = "core" }
        if demo && demoAllowed(m) { name += "+demo" }
        return name
    }

    func summary(_ m: Manifest, _ fw: String) -> String {
        let n = names(m, fw)
        var parts = (offered ?? m.features).filter { n.contains($0.name) }.map(\.title)
        if parts.isEmpty { parts = ["the custom-firmware framework alone"] }
        if demo && demoAllowed(m) { parts.append("demo Bluetooth module") }
        return parts.joined(separator: ", ")
    }
}
