// SPDX-License-Identifier: GPL-3.0-only

import AppKit
import SwiftUI

struct ContentView: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        Group {
            switch model.page {
            case .welcome: WelcomeView()
            case .choose: ChooseView()
            case .confirm(let plan): ConfirmView(plan: plan)
            case .restoreConfirm: RestoreConfirmView()
            case .running(let title): FlowView(title: title)
            case .uninstall: UninstallView()
            }
        }
        .frame(minWidth: 520, idealWidth: 560, minHeight: 480, idealHeight: 620)
    }
}

/// A page with a back button (none while the iPod is being written).
struct PageView<Content: View>: View {
    @EnvironmentObject var model: AppModel
    let title: String
    var back: Bool = true
    @ViewBuilder var content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack {
                if back && !model.running {
                    Button { model.page = .welcome } label: { Label("Back", systemImage: "chevron.left") }
                        .buttonStyle(.borderless)
                }
                Spacer()
            }
            .padding([.horizontal, .top])
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    Text(title).font(.title2.bold())
                    content
                }
                .padding(24)
                .frame(maxWidth: 560, alignment: .leading)
                .frame(maxWidth: .infinity)
            }
        }
    }
}

// MARK: welcome

struct WelcomeView: View {
    @EnvironmentObject var model: AppModel

    // More than one iPod connected: nothing can be done until one is left.
    var several: Bool { !(model.status?.ipodsError ?? "").isEmpty }

    var connection: String {
        guard let s = model.status else { return "…" }
        if let e = s.ipodsError, !e.isEmpty { return e }
        if s.dfu { return "connected, in DFU mode" }
        if s.diskMode { return "connected" }
        return "not connected — plug the iPod into this Mac"
    }

    // Compact, to fit a laptop screen: a small header, the connection as
    // the iPod section's subtitle, the details that matter on top and the
    // rest under More details, the two actions side by side.
    var body: some View {
        ScrollView {
            VStack(spacing: 16) {
                HStack(spacing: 14) {
                    Image(nsImage: NSApp.applicationIconImage).resizable().frame(width: 56, height: 56)
                    VStack(alignment: .leading, spacing: 2) {
                        Text("wheelhouse").font(.title.bold())
                        Text("Custom firmware for the iPod Classic").foregroundStyle(.secondary)
                    }
                    Spacer()
                }
                if let u = model.newer, let version = u.version,
                   let link = u.url.flatMap(URL.init(string:)) {
                    HStack {
                        Label("wheelhouse \(version) is available", systemImage: "arrow.down.circle")
                        Spacer()
                        Link("Download", destination: link)
                    }
                    .padding(10)
                    .background(Color.accentColor.opacity(0.12), in: RoundedRectangle(cornerRadius: 8))
                }
                IPodDetails(ipod: model.ipod, features: model.features, connection: connection,
                            access: model.status?.usbAccessNote ?? "")
                HStack(spacing: 12) {
                    Button("Install custom firmware") { model.page = .choose }
                        .buttonStyle(.borderedProminent)
                        .disabled(several || (model.status?.diskMode != true && model.status?.dfu != true))
                    Button("Restore stock firmware") { model.page = .restoreConfirm }
                        .disabled(several)
                }
                .controlSize(.large)
            }
            .padding(24)
            .frame(maxWidth: 560)
            .frame(maxWidth: .infinity)
        }
    }
}

struct IPodDetails: View {
    let ipod: IPod?
    let features: FeaturesInfo?
    let connection: String
    let access: String

    var body: some View {
        Form {
            Section {
                if let ipod {
                    LabeledContent {
                        Text(ipod.model.isEmpty ? "—" : ipod.model)
                    } label: {
                        Text("Model")
                        Text("firmware " + (ipod.runningFirmware.isEmpty ? "—" : ipod.runningFirmware))
                    }
                    if ipod.corruptData {
                        Text("The iPod reports its data partition as corrupt — restore it before installing.")
                            .foregroundStyle(.red)
                    }
                    if let running = ipod.runningProfile, !running.isEmpty {
                        LabeledContent {
                            Text(update(ipod))
                        } label: {
                            Text("Custom firmware")
                            Text(titles(running) + " (bluewheel \(ipod.runningVersion ?? "?"))")
                        }
                    } else {
                        LabeledContent("wheelhouse", value: ipod.supported
                            ? "can install custom firmware \(ipod.firmware) on it" + choosable(ipod.firmware)
                            : (ipod.supportNote ?? "not supported"))
                    }
                    DisclosureGroup("More details") {
                        LabeledContent("Serial number") { Text(ipod.serial).textSelection(.enabled) }
                        LabeledContent("Capacity", value: capacity(ipod.diskBytes))
                        LabeledContent("Disk format", value: ipod.diskFormat.isEmpty ? "—" : ipod.diskFormat)
                        LabeledContent("FireWire GUID") { Text(ipod.firewireGuid).textSelection(.enabled) }
                        LabeledContent("Language", value: ipod.language.isEmpty ? "—" : ipod.language)
                        LabeledContent("Memory", value: ipod.ramMb > 0 ? "\(ipod.ramMb) MB" : "—")
                        LabeledContent("Internal build") {
                            Text(ipod.internalBuild.isEmpty ? "—" : ipod.internalBuild).textSelection(.enabled)
                        }
                        if ipod.bootloaderPatched && (ipod.runningProfile ?? "").isEmpty {
                            LabeledContent("Bootloader", value: "patched by wheelhouse: updates skip DFU")
                        }
                    }
                }
                if !access.isEmpty {
                    LabeledContent("USB access") { Text(access).foregroundStyle(.secondary) }
                }
            } header: {
                Text("This iPod")
            } footer: {
                Text(connection)
            }
        }
        .formStyle(.grouped)
    }

    func update(_ ipod: IPod) -> String {
        let available = ipod.availableVersion ?? ""
        switch ipod.update {
        case "current": return "up to date"
        case "available": return "update available: bluewheel \(available)"
        case "ipod-newer": return "newer than this wheelhouse's (\(available))"
        case "different": return "this wheelhouse has another build (\(available))"
        default: return ""
        }
    }

    /// A capacity the way iPods are sold (decimal GB; TB for a large card).
    func capacity(_ n: Int64) -> String {
        if n <= 0 { return "—" }
        if n >= 1_000_000_000_000 { return String(format: "%.1f TB", Double(n) / 1e12) }
        return String(format: "%.0f GB", Double(n) / 1e9)
    }

    /// The features the iPod runs, by title (not the always-on ones).
    func titles(_ profile: String) -> String {
        guard let info = features else { return profile.replacingOccurrences(of: "+", with: " + ") }
        let names = Set(profile.split(separator: "+").map(String.init))
        let always = info.alwaysOn ?? []
        let t = info.manifest.features.filter { names.contains($0.name) && !always.contains($0.name) }.map(\.title)
        return t.isEmpty ? "the framework alone" : t.joined(separator: ", ")
    }

    /// ", with N features to choose from", once the features are read.
    func choosable(_ fw: String) -> String {
        guard let info = features else { return "" }
        let always = info.alwaysOn ?? []
        let n = info.manifest.features.filter { $0.firmwares.contains(fw) && !always.contains($0.name) }.count
        return ", with \(n) features to choose from"
    }
}

// MARK: choose

struct ChooseView: View {
    @EnvironmentObject var model: AppModel
    @State private var firmware = ""
    @State private var selection = Selection(chosen: [])
    @State private var update = false
    @State private var ready = false

    var body: some View {
        PageView(title: "Install") {
            if let info = model.features {
                let m = info.manifest
                if let ipod = model.ipod {
                    Text("\(ipod.model), firmware \(ipod.firmware).")
                } else {
                    Text("The iPod is in DFU mode, or not read yet: choose the firmware it runs " +
                         "(wheelhouse checks the model again before flashing anything firmware-specific).")
                    Picker("Firmware", selection: $firmware) {
                        Text("2.0.4 — iPod classic, late 2009 (the thin 160 GB model)").tag("2.0.4")
                        Text("1.1.2 — iPod classic, 2007 (80/160 GB) or 2008 (120 GB)").tag("1.1.2")
                    }
                    .pickerStyle(.radioGroup)
                }
                if !firmware.isEmpty && (info.embedded[firmware] ?? []).isEmpty {
                    Text("This build of wheelhouse has nothing to install on firmware \(firmware).")
                } else if !firmware.isEmpty {
                    if model.ipod != nil { howSection }
                    FeaturesForm(manifest: m, firmware: firmware, selection: $selection)
                    continueRow(m, embedded: info.embedded[firmware] ?? [])
                }
            } else {
                ProgressView()
            }
        }
        .onAppear(perform: setUp)
        .onChange(of: firmware) { _ in reset() }
    }

    var howSection: some View {
        let known = model.ipod?.bootloaderPatched ?? false
        let running = !(model.ipod?.runningProfile ?? "").isEmpty
        var why = "installed by wheelhouse"
        if running {
            why = "it runs custom firmware, which only starts on the patched bootloader"
        } else if let since = model.ipod?.bootloaderSince,
                  let date = ISO8601DateFormatter().date(from: since) {
            let f = DateFormatter()
            f.dateFormat = "d MMMM yyyy"
            why = "wheelhouse installed it on " + f.string(from: date)
        }
        return GroupBox("How") {
            Toggle(isOn: $update) {
                VStack(alignment: .leading) {
                    Text("Just update the firmware")
                    Text(known
                         ? "This iPod has the patched bootloader (\(why)). " +
                           "Skips the bootloader install and, with Apple's firmware already decrypted on this Mac, DFU mode."
                         : "Only if this iPod already has the patched bootloader (from bluewheel, or " +
                           "wheelhouse on another computer). On one that doesn't, custom firmware won't " +
                           "start until a full install or a restore.")
                        .font(.caption).foregroundStyle(.secondary)
                }
            }
            .toggleStyle(.switch)
            .padding(6)
        }
    }

    func continueRow(_ m: Manifest, embedded: [String]) -> some View {
        let profile = selection.profile(m, firmware)
        let ok = embedded.contains(profile)
        return VStack(alignment: .leading, spacing: 8) {
            if !ok {
                Text("This build of wheelhouse has no recipe for this combination.")
                    .foregroundStyle(.secondary)
            } else if selection.names(m, firmware).isEmpty {
                Text("Nothing chosen: the custom-firmware framework alone, to check the iPod " +
                     "starts custom firmware.")
                    .foregroundStyle(.secondary)
            }
            Button("Continue") {
                model.page = .confirm(Plan(firmware: firmware, profile: profile,
                                           summary: selection.summary(m, firmware), update: update,
                                           freebooted: update && !(model.ipod?.bootloaderPatched ?? false)))
            }
            .buttonStyle(.borderedProminent).controlSize(.large)
            .disabled(!ok)
        }
    }

    func setUp() {
        guard !ready else { return }
        ready = true
        firmware = model.ipod?.firmware ?? ""
        update = model.ipod?.bootloaderPatched ?? false
        reset()
    }

    /// Start from what the iPod runs (it names its build), else everything.
    func reset() {
        guard let info = model.features, !firmware.isEmpty else { return }
        let always = info.alwaysOn ?? []
        if let running = model.ipod?.runningProfile, !running.isEmpty, model.ipod?.firmware == firmware {
            selection = .running(running, alwaysOn: always)
        } else {
            selection = .preset(info.manifest, firmware, alwaysOn: always)
        }
    }
}

struct FeaturesForm: View {
    let manifest: Manifest
    let firmware: String
    @Binding var selection: Selection

    var available: [Feature] {
        manifest.features.filter { $0.firmwares.contains(firmware) && !selection.alwaysOn.contains($0.name) }
    }

    func group(of f: String) -> String? { manifest.groups.first(where: { $0.value.contains(f) })?.key }

    var body: some View {
        ForEach(manifest.groups.keys.sorted(), id: \.self) { g in
            let members = available.filter { group(of: $0.name) == g }
            if !members.isEmpty {
                GroupBox(g.prefix(1).uppercased() + g.dropFirst()) {
                    VStack(alignment: .leading, spacing: 10) {
                        Picker(g, selection: groupBinding(g)) {
                            Text("Off").tag("")
                            ForEach(members) { f in
                                VStack(alignment: .leading) {
                                    Text(f.title)
                                    Text(f.description).font(.caption).foregroundStyle(.secondary)
                                }
                                .tag(f.name)
                            }
                        }
                        .pickerStyle(.radioGroup)
                        .labelsHidden()
                        if selection.demoAllowed(manifest), let v = manifest.variants["demo"] {
                            Toggle(isOn: $selection.demo) {
                                VStack(alignment: .leading) {
                                    Text("Demo Bluetooth module")
                                    Text(v.description).font(.caption).foregroundStyle(.secondary)
                                }
                            }
                            .toggleStyle(.switch)
                        }
                    }
                    .padding(6)
                }
            }
        }
        GroupBox("Features") {
            VStack(alignment: .leading, spacing: 10) {
                ForEach(available.filter { group(of: $0.name) == nil }) { f in
                    let by = selection.excluded(f.name, manifest)
                    Toggle(isOn: featureBinding(f.name)) {
                        VStack(alignment: .leading) {
                            Text(f.title)
                            Text(by.map { b in
                                "Included with \(manifest.features.first { $0.name == b }?.title ?? b). " + f.description
                            } ?? f.description)
                            .font(.caption).foregroundStyle(.secondary)
                        }
                    }
                    .toggleStyle(.switch)
                    .disabled(by != nil)
                }
            }
            .padding(6)
        }
    }

    func groupBinding(_ g: String) -> Binding<String> {
        Binding(
            get: { manifest.groups[g]?.first(where: selection.chosen.contains) ?? "" },
            set: { new in
                for f in manifest.groups[g] ?? [] { selection.chosen.remove(f) }
                if !new.isEmpty { selection.chosen.insert(new) }
                if !selection.demoAllowed(manifest) { selection.demo = false }
            })
    }

    func featureBinding(_ f: String) -> Binding<Bool> {
        Binding(
            // On while another chosen feature includes it (Bluetooth carries
            // the resampler lock); the switch is disabled then.
            get: { selection.excluded(f, manifest) != nil || selection.chosen.contains(f) },
            set: { on in
                if on { selection.chosen.insert(f) } else { selection.chosen.remove(f) }
            })
    }
}

// MARK: confirm

struct ConfirmView: View {
    @EnvironmentObject var model: AppModel
    let plan: Plan

    var body: some View {
        PageView(title: plan.update ? "Update the custom firmware?" : "Install custom firmware?") {
            Text("With \(plan.summary).")
            Text(plan.update
                 ? "wheelhouse flashes custom firmware \(plan.firmware) over the one on the iPod, keeping " +
                   "its bootloader patch: no bootloader install, and DFU mode only if Apple's firmware isn't " +
                   "decrypted on this Mac yet. Keep the iPod connected until it is done."
                 : "wheelhouse patches the iPod's bootloader and flashes custom firmware \(plan.firmware). " +
                   "Keep the iPod connected until it is done; it will ask you to put it into DFU mode. " +
                   "You can go back to Apple's firmware with Restore at any time.")
            Text("macOS asks for your password: only an administrator may take over the iPod's USB connection.")
                .foregroundStyle(.secondary)
            Button(plan.update ? "Update" : "Install", role: .destructive) { model.install(plan) }
                .buttonStyle(.borderedProminent).controlSize(.large)
        }
    }
}

struct RestoreConfirmView: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        PageView(title: "Restore Apple's firmware?") {
            Text("wheelhouse downloads Apple's firmware for this iPod, checks it, and flashes it. " +
                 "Connect the iPod normally (not in DFU mode) and keep it connected until it is done.")
            Button("Restore", role: .destructive) { model.restore() }
                .buttonStyle(.borderedProminent).controlSize(.large)
        }
    }
}

// MARK: progress

struct FlowView: View {
    @EnvironmentObject var model: AppModel
    let title: String

    /// The outcome, revealed under the steps when the flow ends.
    @ViewBuilder var outcome: some View {
        if let error = model.failure, model.stoppedFlow {
            let state = error.hasPrefix("stopped: ") ? String(error.dropFirst(9)) : error
            Text("Stopped: " + state + ".").font(.title3).foregroundStyle(.orange)
        } else if let error = model.failure {
            Text(error + "\n\nNothing more will be written to the iPod. If it doesn't start, " +
                 "Restore puts Apple's firmware back.")
                .font(.title3).foregroundStyle(.red).textSelection(.enabled)
        } else {
            Text("Done. You can disconnect the iPod once it shows its menu.")
                .font(.title3).foregroundStyle(.green)
        }
        HStack(spacing: 12) {
            if model.failure != nil && !model.stoppedFlow {
                Button("Restore stock firmware") { model.page = .restoreConfirm }
                    .buttonStyle(.borderedProminent)
            }
            Button("Back to start") { model.page = .welcome }
        }
        .controlSize(.large)
    }

    var body: some View {
        PageView(title: title, back: model.finished) {
            if let text = model.instruction {
                HStack(alignment: .top, spacing: 12) {
                    Image(systemName: "hand.point.up.left.fill").font(.title)
                    Text(text).font(.title3)
                }
                .padding()
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Color.accentColor.opacity(0.15), in: RoundedRectangle(cornerRadius: 10))
            }
            VStack(alignment: .leading, spacing: 10) {
                ForEach(model.steps) { step in
                    HStack(alignment: .top) {
                        Group {
                            switch step.state {
                            case .pending: Image(systemName: "circle").foregroundStyle(.secondary)
                            case .running: ProgressView().controlSize(.small)
                            case .done: Image(systemName: "checkmark.circle.fill").foregroundStyle(.green)
                            case .failed: Image(systemName: "xmark.circle.fill").foregroundStyle(.red)
                            }
                        }
                        .frame(width: 20)
                        VStack(alignment: .leading) {
                            Text(step.title)
                            if !step.note.isEmpty {
                                Text(step.note).font(.caption).foregroundStyle(.secondary)
                            }
                        }
                    }
                }
            }
            if let p = model.progress {
                ProgressView(value: p) { Text(String(format: "%@ %.1f%%", model.progressLabel, p * 100)) }
            }
            if model.finished {
                outcome
            } else {
                Button("Stop") { model.stop() }
                    .disabled(!model.canStop)
                    .help(model.canStop ? "Stop here: possible while nothing is being written to the iPod"
                                        : "Writing to the iPod: it can't stop now")
            }
            DisclosureGroup("Details") {
                ScrollView {
                    Text(model.log).font(.system(.caption, design: .monospaced))
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .frame(minHeight: 160)
            }
        }
    }
}

// MARK: uninstall

struct UninstallView: View {
    @EnvironmentObject var model: AppModel
    @State private var output = ""
    @State private var removed = false

    var body: some View {
        PageView(title: "Uninstall wheelhouse") {
            Text("This removes wheelhouse's cache (Apple's firmware as downloaded, the firmware your iPod " +
                 "decrypted, which iPods wheelhouse patched) and moves the app to the Trash. Your iPod is " +
                 "not touched: to put Apple's firmware back, use Restore first.")
            if !output.isEmpty {
                Text(output).font(.system(.caption, design: .monospaced)).textSelection(.enabled)
            }
            Button(removed ? "Quit" : "Uninstall", role: removed ? nil : .destructive) {
                if removed { NSApp.terminate(nil); return }
                Task {
                    let r = await Core.text("uninstall", "--yes", "--keep-program")
                    output = r.output
                    if r.ok {
                        try? FileManager.default.trashItem(at: Bundle.main.bundleURL, resultingItemURL: nil)
                        removed = true
                    }
                }
            }
            .buttonStyle(.borderedProminent).controlSize(.large)
        }
    }
}
