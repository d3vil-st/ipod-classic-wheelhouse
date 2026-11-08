// swift-tools-version:5.9
// SPDX-License-Identifier: GPL-3.0-only
//
// wheelhouse's native macOS front end (SwiftUI). It drives the Go core,
// Contents/Helpers/wheelhouse in the app (scripts/macos-build.sh), through
// its JSON events, as the WinUI app does on Windows.
import PackageDescription

let package = Package(
    name: "Wheelhouse",
    platforms: [.macOS(.v13)],
    targets: [
        .executableTarget(name: "Wheelhouse", path: "Sources/Wheelhouse")
    ]
)
