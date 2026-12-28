// SPDX-License-Identifier: GPL-3.0-or-later

import AppKit
import SwiftUI

@main
struct WheelhouseApp: App {
    @NSApplicationDelegateAdaptor private var delegate: AppDelegate
    @StateObject private var model = AppModel()

    var body: some Scene {
        // One window (macOS runs one copy of the app; the core's lock keeps
        // other copies of wheelhouse away from the iPod meanwhile).
        Window("WheelHouse", id: "main") {
            ContentView()
                .environmentObject(model)
                .onAppear {
                    model.start()
                    delegate.model = model
                    if Demo.mode == "shots" { Demo.autoplayShots(model) }
                }
        }
        .commands {
            CommandGroup(replacing: .appInfo) {
                Button("About WheelHouse") { showAbout() }
            }
            CommandGroup(after: .appInfo) {
                Button("Uninstall WheelHouse…") { model.page = .uninstall }
                    .disabled(model.running)
            }
            ScreenCommands(model: model)
        }
        // The iPod's screen over USB, in Screen Sharing (Screen.swift).
        Window("iPod Screen", id: "screen") {
            ScreenView()
        }
        .defaultSize(width: 440, height: 760)
    }
}

/// Window › iPod Screen.
struct ScreenCommands: Commands {
    @ObservedObject var model: AppModel
    @Environment(\.openWindow) private var openWindow

    var body: some Commands {
        CommandGroup(before: .windowList) {
            Button("iPod Screen") { openWindow(id: "screen") }
                .keyboardShortcut("s", modifiers: [.command, .shift])
                .disabled(!(model.status?.screenNote ?? "").isEmpty)
                .help(model.status?.screenNote ?? "")
            Divider()
        }
    }
}

/// The standard About panel, with the core's version (the app's is the
/// same, from scripts/version.sh) and the bluewheel version of its recipes.
@MainActor
private func showAbout() {
    Task {
        let v = await Core.json(VersionInfo.self, "version", "--json")
        let credits = v.map { $0.recipes > 0
            ? (($0.recipesSummary ?? ["\($0.recipes) recipes"]).map { $0 + "." } +
               ["Built with bluewheel \($0.recipesVersion)."]).joined(separator: "\n")
            : "This build embeds no recipes." } ?? "The core (Contents/Helpers/wheelhouse) did not answer."
        NSApp.orderFrontStandardAboutPanel(options: [
            .applicationVersion: v?.version ?? "?",
            .version: "",
            .credits: NSAttributedString(string: credits),
        ])
        NSApp.activate(ignoringOtherApps: true)
    }
}

/// Keeps the app open while the iPod is being written.
@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate {
    weak var model: AppModel?

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { true }

    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        if model?.running ?? false {
            let alert = NSAlert()
            alert.messageText = "WheelHouse is writing to the iPod"
            alert.informativeText = "Wait until it is done."
            alert.runModal()
            return .terminateCancel
        }
        return .terminateNow
    }
}
