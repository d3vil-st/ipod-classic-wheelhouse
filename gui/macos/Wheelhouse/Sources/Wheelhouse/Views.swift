// SPDX-License-Identifier: GPL-3.0-or-later

import AppKit
import SwiftUI

struct ContentView: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.openWindow) private var openWindow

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
        .onAppear { model.openScreen = { openWindow(id: "screen") } }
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
        if s.ipodVideo == true { return "an iPod with video, connected" }
        if s.usbMode == "screen" {
            return "connected in Screen Sharing: Window › iPod Screen shows it; to install, " +
                "set Settings › USB Mode › Disk on the iPod and connect it again"
        }
        if s.usbMode == "audio" {
            return "connected as a USB DAC: to install, set Settings › USB Mode › Disk on the iPod and connect it again"
        }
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
                        Text("WheelHouse").font(.title.bold())
                        Text("Custom firmware for the iPod Classic and iPod with video").foregroundStyle(.secondary)
                    }
                    Spacer()
                }
                if let u = model.newer, let version = u.version,
                   let link = u.url.flatMap(URL.init(string:)) {
                    HStack {
                        Label("WheelHouse \(version) is available", systemImage: "arrow.down.circle")
                        Spacer()
                        Link("Download", destination: link)
                    }
                    .padding(10)
                    .background(Color.accentColor.opacity(0.12), in: RoundedRectangle(cornerRadius: 8))
                }
                IPodDetails(ipod: model.ipod, connection: connection, access: model.status?.usbAccessNote ?? "")
                if model.status?.usbMode == "screen" {
                    Button("Show the iPod Screen") { model.openScreen() }
                }
                HStack(spacing: 12) {
                    Button("Install custom firmware") { model.page = .choose }
                        .buttonStyle(.borderedProminent)
                        .disabled(several || (model.status?.diskMode != true && model.status?.dfu != true &&
                                              model.status?.ipodVideo != true))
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
    let connection: String
    let access: String

    // As the GTK and Windows apps show it (flow.Summarize): the model and
    // its firmware, what wheelhouse can do with it, then More details.
    var body: some View {
        Form {
            Section {
                if let ipod, let s = ipod.summary {
                    TwoLines(title: s.title, subtitle: s.subtitle)
                    TwoLines(title: s.status, subtitle: s.statusNote, warning: s.warning ?? false)
                    DisclosureGroup("More details") {
                        ForEach(s.details, id: \.label) { d in
                            LabeledContent(d.label) {
                                if d.copy ?? false {
                                    Text(d.value).textSelection(.enabled)
                                } else {
                                    Text(d.value)
                                }
                            }
                        }
                    }
                } else if let ipod {
                    TwoLines(title: ipod.model.isEmpty ? "Unknown iPod" : ipod.model,
                             subtitle: ipod.runningFirmware)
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
}

/// A row's title, and its subtitle under it.
struct TwoLines: View {
    let title: String
    let subtitle: String
    var warning: Bool = false

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(title).foregroundStyle(warning ? Color.red : Color.primary)
            if !subtitle.isEmpty {
                Text(subtitle).font(.caption).foregroundStyle(.secondary).textSelection(.enabled)
            }
        }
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
                } else if model.status?.ipodVideo == true {
                    Text("An iPod with video, firmware \(videoFirmware) (its details can't be read here: " +
                         "its music volume has no SysInfoExtended yet).")
                } else {
                    Text("The iPod is in DFU mode, or not read yet: choose the firmware it runs " +
                         "(WheelHouse checks the model again before flashing anything firmware-specific).")
                    Picker("Firmware", selection: $firmware) {
                        // device.SupportedFirmwares, in its order.
                        Text("2.0.4 — iPod classic, late 2009 (the thin 160 GB model)").tag("2.0.4")
                        Text("2.0.3 — iPod classic, late 2009, not updated to 2.0.4").tag("2.0.3")
                        Text("2.0.2 — iPod classic, late 2009, not updated since 2.0.2").tag("2.0.2")
                        Text("2.0.5 — iPod classic, late 2009 (later units, which came with 2.0.5)").tag("2.0.5")
                        Text("2.0.1 — iPod classic, 2008 (120 GB)").tag("2.0.1")
                        Text("1.1.2 — iPod classic, 2007 (80 or 160 GB)").tag("1.1.2")
                    }
                    .pickerStyle(.radioGroup)
                }
                if !firmware.isEmpty && (info.embedded[firmware] ?? []).isEmpty {
                    Text("This build of WheelHouse has nothing to install on firmware \(firmware).")
                } else if !firmware.isEmpty {
                    if model.ipod != nil && firmware != videoFirmware { howSection } // the 5.5G has no bootloader patch
                    FeaturesForm(manifest: m, firmware: firmware, selection: $selection)
                    continueRow(m, embedded: info.embedded[firmware] ?? [],
                                asPlugins: info.plugins?[firmware] != nil)
                }
            } else {
                ProgressView()
            }
        }
        .onAppear(perform: setUp)
        .onChange(of: firmware) { _ in reset() }
    }

    /// The iPod's own word on its bootloader patch: it runs custom
    /// firmware, which only the patched bootloader starts. Only then does
    /// "Just update" start on: wheelhouse's record alone may be stale (a
    /// restore by another tool, or another installation, leaves it).
    var runsCustom: Bool {
        model.ipod?.bootloaderHow == "running" || !(model.ipod?.runningProfile ?? "").isEmpty
    }

    var howSection: some View {
        let recorded = (model.ipod?.bootloaderPatched ?? false) && !runsCustom
        var note = "Only if this iPod already has the patched bootloader (from bluewheel, or " +
            "WheelHouse on another computer). On one that doesn't, custom firmware won't " +
            "start until a full install or a restore."
        if runsCustom {
            note = "This iPod has the patched bootloader (it runs custom firmware, which only starts " +
                "on the patched bootloader). Skips the bootloader install and, with Apple's firmware " +
                "already decrypted on this Mac, DFU mode."
        } else if recorded {
            var when = ""
            if let since = model.ipod?.bootloaderSince,
               let date = ISO8601DateFormatter().date(from: since) {
                let f = DateFormatter()
                let thisYear = Calendar.current.component(.year, from: date) ==
                    Calendar.current.component(.year, from: Date())
                f.dateFormat = thisYear ? "d MMMM" : "d MMMM yyyy"
                when = " on " + f.string(from: date)
            }
            let said = model.ipod?.bootloaderHow == "user"
                ? "You told WheelHouse\(when) that this iPod has the bootloader patch"
                : "WheelHouse installed the bootloader patch here\(when)"
            note = said + "; if the iPod was restored since, with any tool, it's gone. " +
                "Turn this on only if you know it's still there."
        }
        return GroupBox("How") {
            SwitchRow(title: "Just update the firmware", note: note, isOn: $update)
                .padding(6)
        }
    }

    /// asPlugins: the firmware installs as plugins of one base, where every
    /// combination of the features offered installs.
    func continueRow(_ m: Manifest, embedded: [String], asPlugins: Bool) -> some View {
        let profile = selection.profile(m, firmware)
        let ok = asPlugins || embedded.contains(profile)
        return VStack(alignment: .leading, spacing: 8) {
            if !ok {
                Text("This build of WheelHouse has no recipe for this combination.")
                    .foregroundStyle(.secondary)
            } else if selection.names(m, firmware).isEmpty {
                Text("Nothing chosen: the custom-firmware framework alone, to check the iPod " +
                     "starts custom firmware.")
                    .foregroundStyle(.secondary)
            }
            Button("Continue") {
                model.page = .confirm(Plan(firmware: firmware, profile: profile,
                                           summary: selection.summary(m, firmware), update: update,
                                           freebooted: update && !runsCustom))
            }
            .buttonStyle(.borderedProminent).controlSize(.large)
            .disabled(!ok)
        }
    }

    func setUp() {
        guard !ready else { return }
        ready = true
        firmware = model.ipod?.firmware ?? (model.status?.ipodVideo == true ? videoFirmware : "")
        update = runsCustom
        reset()
    }

    /// Start from what the iPod runs (it names its build), else the default.
    func reset() {
        guard let info = model.features, !firmware.isEmpty else { return }
        let always = info.alwaysOn ?? []
        if let running = model.ipod?.runningProfile, !running.isEmpty, model.ipod?.firmware == firmware {
            selection = .running(running, alwaysOn: always)
        } else {
            selection = .preset(info.manifest, firmware, alwaysOn: always)
        }
        // A firmware installed as plugins: its features, and the demo module
        // where this build has its base ("base+demo").
        if let offered = info.plugins?[firmware] {
            selection.offered = offered
            selection.demoBuilt = (info.embedded[firmware] ?? []).contains("base+demo")
        }
    }
}

/// A switch with a title and a note. The text takes the row's whole width,
/// so the switches of a list stand under each other at its end: a Toggle
/// alone puts its switch right after its own text.
struct SwitchRow: View {
    let title: String
    let note: String
    @Binding var isOn: Bool

    var body: some View {
        Toggle(isOn: $isOn) {
            VStack(alignment: .leading) {
                Text(title)
                Text(note).font(.caption).foregroundStyle(.secondary)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .toggleStyle(.switch)
    }
}

struct FeaturesForm: View {
    let manifest: Manifest
    let firmware: String
    @Binding var selection: Selection

    var available: [Feature] {
        (selection.offered ?? manifest.features.filter { $0.firmwares.contains(firmware) })
            .filter { !selection.alwaysOn.contains($0.name) }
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
                            SwitchRow(title: "Demo Bluetooth module", note: v.description, isOn: $selection.demo)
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
                    SwitchRow(title: f.title,
                              note: by.map { b in
                                  "Included with \(manifest.features.first { $0.name == b }?.title ?? b). " + f.description
                              } ?? f.description,
                              isOn: featureBinding(f.name))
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
        if plan.firmware == videoFirmware {
            PageView(title: "Install custom firmware?") {
                Text("With \(plan.summary).")
                Text("WheelHouse first checks everything and shows what it would write, writing nothing: " +
                     "it gets Apple's firmware \(videoFirmware), builds the custom firmware from it and plans " +
                     "the write on the iPod. Then you choose to install.")
                Text(videoNote).foregroundStyle(.secondary)
                Button("Check") { model.install(plan) }
                    .buttonStyle(.borderedProminent).controlSize(.large)
            }
        } else {
            classic
        }
    }

    var classic: some View {
        PageView(title: plan.update ? "Update the custom firmware?" : "Install custom firmware?") {
            Text("With \(plan.summary).")
            Text(plan.update
                 ? "WheelHouse flashes custom firmware \(plan.firmware) over the one on the iPod, keeping " +
                   "its bootloader patch: no bootloader install, and DFU mode only if Apple's firmware isn't " +
                   "decrypted on this Mac yet. Keep the iPod connected until it is done."
                 : "WheelHouse patches the iPod's bootloader and flashes custom firmware \(plan.firmware). " +
                   "Keep the iPod connected until it is done; it will ask you to put it into DFU mode. " +
                   "You can go back to Apple's firmware with Restore at any time.")
            Text("macOS asks for your password: only an administrator may take over the iPod's USB connection.")
                .foregroundStyle(.secondary)
            Button(plan.update ? "Update" : "Install", role: .destructive) { model.install(plan) }
                .buttonStyle(.borderedProminent).controlSize(.large)
        }
    }
}

/// What the confirm pages say about the iPod with video's write.
let videoNote = "Your music stays: WheelHouse backs up the iPod's firmware partition, writes only " +
    "the firmware and reads every sector back, then ejects the iPod so it restarts. macOS asks for " +
    "your password: only an administrator may write the iPod's disk."

struct RestoreConfirmView: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        if model.status?.ipodVideo == true && model.status?.diskMode != true {
            PageView(title: "Restore Apple's firmware?") {
                Text("WheelHouse puts Apple's firmware \(videoFirmware) back into the iPod's firmware " +
                     "partition. It first checks everything and shows what it would write, writing " +
                     "nothing; then you choose to restore.")
                Text(videoNote).foregroundStyle(.secondary)
                Button("Check") { model.restoreVideo() }
                    .buttonStyle(.borderedProminent).controlSize(.large)
            }
        } else {
            classic
        }
    }

    var classic: some View {
        PageView(title: "Restore Apple's firmware?") {
            Text("WheelHouse downloads Apple's firmware for this iPod, checks it, and flashes it. " +
                 "Only the firmware is written: the music and other files on the iPod stay, " +
                 "unless its firmware partition is too small for Apple's firmware (a new or wiped " +
                 "disk). Then the partition has to be re-created, which erases the music partition: " +
                 "WheelHouse asks first if there are files to lose, and formats it afterwards. " +
                 "Connect the iPod normally; one that only shows a blank screen (DFU mode) can be " +
                 "connected as it is, and is restored from DFU through Apple's recovery mode, as " +
                 "iTunes does. Keep it connected until it is done.")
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
            Text(error + "\n\n" + (model.note.isEmpty
                 ? "Nothing more will be written to the iPod. If it doesn't start, Restore puts Apple's firmware back."
                 : model.note))
                .font(.title3).foregroundStyle(.red).textSelection(.enabled)
        } else if let n = model.next {
            Text("Ready to \(n.label.lowercased()). Details shows what will be written.")
                .font(.title3).foregroundStyle(.green)
        } else {
            Text("Done. You can disconnect the iPod once it shows its menu.")
                .font(.title3).foregroundStyle(.green)
        }
        HStack(spacing: 12) {
            if model.failure == nil, let n = model.next {
                Button(n.label, role: .destructive) { model.runNext() }
                    .buttonStyle(.borderedProminent)
            }
            if model.failure != nil && !model.written {
                Button("Try again") { model.again() }
                    .buttonStyle(.borderedProminent)
            } else if model.failure != nil && !model.stoppedFlow {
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
        // The core's one question: its default (and Escape) is not to erase.
        // Only the buttons answer it (they clear eraseQuestion, which closes it).
        .alert(model.eraseIsFormat ? "Format the iPod's disk?" : "Erase the iPod's music?",
               isPresented: Binding(get: { model.eraseQuestion != nil }, set: { _ in })) {
            if model.eraseIsFormat { // a disk with no filesystem: nothing is lost
                Button("Format") { model.answerErase(true) }
                Button("Don't format", role: .cancel) { model.answerErase(false) }
            } else {
                Button("Erase and continue", role: .destructive) { model.answerErase(true) }
                Button("Don't erase", role: .cancel) { model.answerErase(false) }
            }
        } message: {
            Text(model.eraseQuestion ?? "")
        }
    }
}

// MARK: uninstall

struct UninstallView: View {
    @EnvironmentObject var model: AppModel
    @State private var output = ""
    @State private var removed = false

    var body: some View {
        PageView(title: "Uninstall WheelHouse") {
            Text("This removes WheelHouse's cache (Apple's firmware as downloaded, the firmware your iPod " +
                 "decrypted, which iPods WheelHouse patched) and moves the app to the Trash. Your iPod is " +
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
