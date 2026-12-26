// SPDX-License-Identifier: GPL-3.0-or-later

import AppKit
import ImageIO
import SwiftUI

// The iPod Screen window: the iPod's screen and buttons over USB (the
// Screen sharing plugin), drawn as an iPod classic, as the GTK and Windows
// apps draw it. The core's `remote serve --json` owns the USB interface
// (internal/remote's session): it sends the iPod's pictures and states,
// and takes the buttons and the wheel on its stdin. It opens the iPod only
// in Screen Sharing (05ac:1362), which needs no administrator password.

/// The iPod classic's front, in millimetres from its top left corner
/// (internal/remote/shell.go's).
enum Front {
    static let bodyWidth = 61.8, bodyHeight = 103.5, bodyRadius = 8.5
    static let screenX = 5.5, screenY = 8.0, screenWidth = 50.8, screenHeight = 38.1
    static let bezelMargin = 1.6
    static let wheelX = bodyWidth / 2, wheelY = 75.5, wheelRadius = 19.3, centerRadius = 7.6
    static let stepsPerTurn = 96.0
    static let rowSteps = 4 // the wheel's steps that move a list by a row
    static let screenRow = screenHeight * 24.5 / 240 // a row's height in the iPod's menus
    static let ringClickTurn = 0.12 // radians: less is a click, not a turn
    static let touchpadPointsPerStep = 4.0

    enum Part { case none, screen, center, ring }

    static func hit(_ x: Double, _ y: Double) -> (Part, Double) {
        let dx = x - wheelX, dy = y - wheelY, r = (dx * dx + dy * dy).squareRoot()
        if r <= centerRadius { return (.center, 0) }
        if r <= wheelRadius { return (.ring, atan2(dy, dx)) }
        if x >= screenX && x < screenX + screenWidth && y >= screenY && y < screenY + screenHeight {
            return (.screen, 0)
        }
        return (.none, 0)
    }

    /// The button under an angle of the ring: Menu at the top, Next on the
    /// right, Play/Pause at the bottom, Previous on the left.
    static func ringButton(_ angle: Double) -> String {
        let a = (angle + 2 * .pi).truncatingRemainder(dividingBy: 2 * .pi)
        switch a {
        case .pi / 4 ..< 3 * .pi / 4: return "play"
        case 3 * .pi / 4 ..< 5 * .pi / 4: return "previous"
        case 5 * .pi / 4 ..< 7 * .pi / 4: return "menu"
        default: return "next"
        }
    }

    /// The angle from `from` to `to` the short way round (positive clockwise).
    static func turned(_ from: Double, _ to: Double) -> Double {
        var d = (to - from).truncatingRemainder(dividingBy: 2 * .pi)
        if d > .pi { d -= 2 * .pi } else if d < -.pi { d += 2 * .pi }
        return d
    }

    /// Where the front goes in a size: points per millimetre, its corner.
    struct Layout {
        var scale = 1.0, x = 0.0, y = 0.0
        init() {}
        init(fitting size: CGSize, margin: Double = 1) {
            scale = min(size.width / (bodyWidth + 2 * margin), size.height / (bodyHeight + 2 * margin))
            x = (size.width - bodyWidth * scale) / 2
            y = (size.height - bodyHeight * scale) / 2
        }
        func point(_ mx: Double, _ my: Double) -> CGPoint { CGPoint(x: x + mx * scale, y: y + my * scale) }
        func mm(_ p: CGPoint) -> (Double, Double) { ((p.x - x) / scale, (p.y - y) / scale) }
        func rect(_ mx: Double, _ my: Double, _ w: Double, _ h: Double) -> CGRect {
            CGRect(x: x + mx * scale, y: y + my * scale, width: w * scale, height: h * scale)
        }
    }
}

/// The link to the core's `remote serve`, for one window. Used on the main
/// thread only (the view, AppKit's event monitors and timers); the core's
/// output is read off it and handed over with DispatchQueue.main.
final class ScreenSession: ObservableObject {
    @Published var frame: CGImage?
    @Published var message = "Looking for the iPod…"
    @Published var caption = ""
    @Published var pressed = "" // drawn pressed: "select", a ring button, or ""

    weak var window: NSWindow?
    private var process: Process?
    private var input: FileHandle?
    private var lastFrame = Date.distantPast
    private var watchdog: Timer?
    private var monitors: [Any] = []
    private var stopped = false
    private var held = Set<String>()
    private var scrolled = 0.0

    private struct Line: Decodable {
        let event: String
        let screen: String?
        let caption: String?
        let png: String?
    }

    func start() {
        stopped = false
        run()
        watchdog = Timer.scheduledTimer(withTimeInterval: 1, repeats: true) { [weak self] _ in
            guard let self, self.frame != nil, Date().timeIntervalSince(self.lastFrame) > 3 else { return }
            self.frame = nil
            self.message = "The iPod is not answering\nIs it still connected?"
        }
        if let m = NSEvent.addLocalMonitorForEvents(matching: [.keyDown, .keyUp], handler: { [weak self] e in
            guard let self, e.window != nil, e.window === self.window else { return e }
            return self.key(e) ? nil : e
        }) { monitors.append(m) }
        if let m = NSEvent.addLocalMonitorForEvents(matching: .scrollWheel, handler: { [weak self] e in
            guard let self, e.window != nil, e.window === self.window else { return e }
            self.scroll(e)
            return nil
        }) { monitors.append(m) }
    }

    func stop() {
        stopped = true
        watchdog?.invalidate()
        monitors.forEach { NSEvent.removeMonitor($0) }
        monitors = []
        try? input?.close() // the core stops at the end of its stdin
        input = nil
        process = nil
    }

    /// Runs the core's session; again a second after it ends, while open.
    private func run() {
        let p = Process()
        p.executableURL = Core.url
        p.arguments = ["remote", "serve", "--json"] +
            (ProcessInfo.processInfo.environment["WHEELHOUSE_GUI_DEMO"] != nil ? ["--demo"] : [])
        let out = Pipe(), inp = Pipe()
        p.standardOutput = out
        p.standardInput = inp
        p.standardError = FileHandle.nullDevice
        do { try p.run() } catch {
            message = "The core didn't start\n\(error.localizedDescription)"
            return
        }
        process = p
        input = inp.fileHandleForWriting
        let reader = out.fileHandleForReading
        Thread.detachNewThread { [weak self] in
            let decoder = JSONDecoder()
            var pending = Data()
            while true {
                let chunk = reader.availableData // blocks; empty at the end
                if chunk.isEmpty { break }
                pending.append(chunk)
                while let nl = pending.firstIndex(of: 0x0A) {
                    let line = pending[pending.startIndex ..< nl]
                    pending.removeSubrange(pending.startIndex ... nl)
                    guard let l = try? decoder.decode(Line.self, from: line) else { continue }
                    var image: CGImage?
                    if l.event == "frame", let b64 = l.png, let png = Data(base64Encoded: b64),
                       let src = CGImageSourceCreateWithData(png as CFData, nil) {
                        image = CGImageSourceCreateImageAtIndex(src, 0, nil)
                    }
                    DispatchQueue.main.async { self?.handle(l, image) }
                }
            }
            p.waitUntilExit()
            DispatchQueue.main.async { self?.ended(p) }
        }
    }

    private func handle(_ l: Line, _ image: CGImage?) {
        switch l.event {
        case "frame":
            if let image {
                frame = image
                message = ""
                lastFrame = Date()
            }
        case "state":
            caption = l.caption ?? ""
            if let s = l.screen, !s.isEmpty {
                frame = nil
                message = s
            }
        default:
            break
        }
    }

    private func ended(_ p: Process) {
        guard !stopped, p === process else { return }
        frame = nil
        message = "The iPod stopped answering\nLooking for it again…"
        DispatchQueue.main.asyncAfter(deadline: .now() + 1) { [weak self] in
            guard let self, !self.stopped else { return }
            self.run()
        }
    }

    func send(_ line: String) {
        try? input?.write(contentsOf: Data((line + "\n").utf8))
    }

    func button(_ name: String, down: Bool) { send((down ? "down " : "up ") + name) }

    func wheel(_ steps: Int) { if steps != 0 { send("wheel \(steps)") } }

    // The keyboard (internal/remote/keys.go): the arrows move through the
    // iPod's menus, Up and Down a row (or the volume), again for each repeat.
    private static let rows: [UInt16: Int] = [126: -1, 125: 1, 116: -8, 121: 8] // up, down, page up, page down
    private static let keys: [UInt16: String] = [
        123: "menu", 53: "menu", 51: "menu", // left, escape, delete
        124: "select", 36: "select", 76: "select", // right, return, keypad enter
        49: "play", // space
    ]
    private static let commandKeys: [UInt16: String] = [123: "previous", 124: "next"]

    private func key(_ e: NSEvent) -> Bool {
        let down = e.type == .keyDown
        if e.modifierFlags.contains(.command) {
            // macOS sends no key up for a key let go with Command held.
            guard let name = Self.commandKeys[e.keyCode] else { return false }
            if down && !e.isARepeat { button(name, down: true); button(name, down: false) }
            return true
        }
        if let n = Self.rows[e.keyCode] {
            if down { send("rows \(n)") }
            return true
        }
        guard let name = Self.keys[e.keyCode] else { return false }
        if down == held.contains(name) { return true } // a repeat, or a key not pressed here
        if down { held.insert(name) } else { held.remove(name) }
        button(name, down: down)
        pressed = down ? name : ""
        return true
    }

    // A mouse wheel's notch moves a row; a trackpad's points the wheel's
    // steps, so a swipe moves as far as it goes.
    private func scroll(_ e: NSEvent) {
        let dy = -Double(e.scrollingDeltaY) // down the list: the wheel clockwise
        scrolled += e.hasPreciseScrollingDeltas ? dy / Front.touchpadPointsPerStep : dy * Double(Front.rowSteps)
        let steps = Int(scrolled)
        scrolled -= Double(steps)
        wheel(steps)
    }

    // The mouse on the drawn iPod: the centre button; the ring, a click of
    // the button under it or, dragged round, the wheel turned; the screen,
    // dragged up or down, the wheel too: the highlight follows the pointer.
    private var grabbed = Front.Part.none
    private var angle = 0.0, turned = 0.0, at = 0.0, lastY = 0.0

    func begin(_ x: Double, _ y: Double) {
        (grabbed, angle) = Front.hit(x, y)
        turned = 0
        at = 0
        lastY = y
        switch grabbed {
        case .center: pressed = "select"; button("select", down: true)
        case .ring: pressed = Front.ringButton(angle)
        default: pressed = ""
        }
    }

    func move(_ x: Double, _ y: Double) {
        if grabbed == .screen {
            at += (y - lastY) / Front.screenRow * Double(Front.rowSteps)
            lastY = y
            let steps = Int(at)
            at -= Double(steps)
            wheel(steps)
            return
        }
        guard grabbed == .ring else { return }
        let now = atan2(y - Front.wheelY, x - Front.wheelX)
        let d = Front.turned(angle, now)
        angle = now
        turned += abs(d)
        if turned >= Front.ringClickTurn { pressed = "" }
        at += d / (2 * .pi) * Front.stepsPerTurn
        let steps = Int(at)
        at -= Double(steps)
        wheel(steps)
    }

    func end() {
        if grabbed == .center {
            button("select", down: false)
        } else if grabbed == .ring && turned < Front.ringClickTurn && !pressed.isEmpty {
            button(pressed, down: true)
            button(pressed, down: false)
        }
        grabbed = .none
        pressed = ""
    }
}

/// Finds the window a view is in.
private struct WindowReader: NSViewRepresentable {
    let found: (NSWindow?) -> Void
    func makeNSView(context: Context) -> NSView {
        let v = NSView()
        DispatchQueue.main.async { found(v.window) }
        return v
    }
    func updateNSView(_ v: NSView, context: Context) {
        DispatchQueue.main.async { found(v.window) }
    }
}

struct ScreenView: View {
    @StateObject private var session = ScreenSession()
    @Environment(\.colorScheme) private var scheme
    @Environment(\.displayScale) private var displayScale
    @State private var dragging = false

    var body: some View {
        VStack(spacing: 6) {
            GeometryReader { geo in
                let l = Front.Layout(fitting: geo.size)
                ZStack {
                    Canvas { ctx, _ in draw(&ctx, l) }
                    if session.frame == nil && !session.message.isEmpty {
                        let s = l.rect(Front.screenX, Front.screenY, Front.screenWidth, Front.screenHeight)
                        message(s)
                            .frame(width: s.width * 0.84)
                            .position(x: s.midX, y: s.midY)
                    }
                }
                .contentShape(Rectangle())
                .gesture(DragGesture(minimumDistance: 0).onChanged { g in
                    let (x, y) = l.mm(g.location)
                    if !dragging {
                        dragging = true
                        let (sx, sy) = l.mm(g.startLocation)
                        session.begin(sx, sy)
                    }
                    session.move(x, y)
                }.onEnded { _ in
                    dragging = false
                    session.end()
                })
            }
            .frame(minWidth: 200, minHeight: 330)
            if !session.caption.isEmpty {
                Text(session.caption).font(.caption).foregroundStyle(.secondary).multilineTextAlignment(.center)
            }
            Text("Drag round the wheel's ring, or scroll\n↑ ↓ move   → open   ← back   Space play")
                .font(.caption).foregroundStyle(.secondary).multilineTextAlignment(.center)
        }
        .padding([.horizontal, .bottom], 12)
        .background(WindowReader { session.window = $0 })
        .onAppear { session.start() }
        .onDisappear { session.stop() }
    }

    private func message(_ screen: CGRect) -> some View {
        let lines = session.message.split(separator: "\n", maxSplits: 1).map(String.init)
        return VStack(spacing: screen.height / 30) {
            Text(lines.first ?? "").font(.system(size: max(9, screen.height / 11), weight: .semibold))
            if lines.count > 1 {
                Text(lines[1]).font(.system(size: max(8, screen.height / 15)))
            }
        }
        .multilineTextAlignment(.center)
        .foregroundColor(Color(red: 0.85, green: 0.86, blue: 0.88))
    }

    // An iPod classic's front: silver, or black in dark mode (the two the
    // 2009 iPod came in).
    private struct Shell {
        let top, bottom, edge, ring, ringEdge, label, centreTop, centreBottom: Color
    }

    private static let silver = Shell(
        top: Color(red: 0.93, green: 0.935, blue: 0.945), bottom: Color(red: 0.78, green: 0.79, blue: 0.80),
        edge: Color(red: 0.62, green: 0.63, blue: 0.65), ring: Color(red: 0.975, green: 0.975, blue: 0.975),
        ringEdge: Color(red: 0.74, green: 0.75, blue: 0.76), label: Color(red: 0.60, green: 0.62, blue: 0.64),
        centreTop: Color(red: 0.91, green: 0.915, blue: 0.925), centreBottom: Color(red: 0.80, green: 0.81, blue: 0.82))
    private static let black = Shell(
        top: Color(red: 0.25, green: 0.255, blue: 0.27), bottom: Color(red: 0.11, green: 0.115, blue: 0.125),
        edge: Color(red: 0.36, green: 0.37, blue: 0.39), ring: Color(red: 0.12, green: 0.125, blue: 0.13),
        ringEdge: Color(red: 0.30, green: 0.31, blue: 0.33), label: Color(red: 0.62, green: 0.63, blue: 0.66),
        centreTop: Color(red: 0.22, green: 0.225, blue: 0.235), centreBottom: Color(red: 0.14, green: 0.145, blue: 0.155))

    private func draw(_ ctx: inout GraphicsContext, _ l: Front.Layout) {
        let c = scheme == .dark ? Self.black : Self.silver
        let mm = { (v: Double) in v * l.scale }
        let line = max(1, mm(0.3))

        // The body.
        let body = Path(roundedRect: l.rect(0, 0, Front.bodyWidth, Front.bodyHeight), cornerRadius: mm(Front.bodyRadius))
        ctx.fill(body, with: .linearGradient(Gradient(colors: [c.top, c.bottom]),
                                             startPoint: l.point(0, 0), endPoint: l.point(0, Front.bodyHeight)))
        let rim = max(1, mm(0.35)) // inside the edge, as GTK's border
        ctx.stroke(Path(roundedRect: l.rect(0, 0, Front.bodyWidth, Front.bodyHeight).insetBy(dx: rim / 2, dy: rim / 2),
                        cornerRadius: mm(Front.bodyRadius) - rim / 2), with: .color(c.edge), lineWidth: rim)

        // The screen, in its black window.
        let m = Front.bezelMargin
        ctx.fill(Path(roundedRect: l.rect(Front.screenX - m, Front.screenY - m, Front.screenWidth + 2 * m,
                                          Front.screenHeight + 2 * m), cornerRadius: mm(1.4)),
                 with: .color(Color(red: 0.03, green: 0.03, blue: 0.035)))
        let s = l.rect(Front.screenX, Front.screenY, Front.screenWidth, Front.screenHeight)
        if let f = session.frame {
            // Sharp: blown up by whole blocks of pixels, then filtered to the
            // screen's size in device pixels.
            let k = max(1, Int((s.width * displayScale / Double(f.width) - 0.01).rounded(.up)))
            let big = blocks(f, k) ?? f
            ctx.draw(Image(decorative: big, scale: 1).interpolation(k > 1 ? .medium : .none), in: s)
        } else {
            ctx.fill(Path(s), with: .color(Color(red: 0.10, green: 0.10, blue: 0.11)))
        }

        // The click wheel: its ring, the pressed quarter darker, the labels.
        let w = l.point(Front.wheelX, Front.wheelY), r = mm(Front.wheelRadius)
        let ring = Path(ellipseIn: CGRect(x: w.x - r, y: w.y - r, width: 2 * r, height: 2 * r))
        ctx.fill(ring, with: .color(c.ring))
        ctx.stroke(Path(ellipseIn: CGRect(x: w.x - r, y: w.y - r, width: 2 * r, height: 2 * r).insetBy(dx: line / 2, dy: line / 2)),
                   with: .color(c.ringEdge), lineWidth: line)
        let quarters: [String: Double] = ["next": 0, "play": .pi / 2, "previous": .pi, "menu": 3 * .pi / 2]
        if let q = quarters[session.pressed] {
            var wedge = Path()
            wedge.move(to: w)
            wedge.addArc(center: w, radius: r - line, startAngle: .radians(q - .pi / 4),
                         endAngle: .radians(q + .pi / 4), clockwise: false)
            wedge.closeSubpath()
            ctx.fill(wedge, with: .color(.black.opacity(0.10)))
        }
        let labelAt = mm((Front.wheelRadius + Front.centerRadius) / 2)
        ctx.draw(Text("MENU").font(.system(size: mm(2.6), weight: .semibold)).foregroundColor(c.label),
                 at: CGPoint(x: w.x, y: w.y - labelAt))
        let icon = mm(1.5) // half an icon's height
        func triangle(_ x: Double, _ y: Double, _ dir: Double) {
            var p = Path()
            p.move(to: CGPoint(x: x - dir * icon * 0.8, y: y - icon))
            p.addLine(to: CGPoint(x: x + dir * icon * 0.8, y: y))
            p.addLine(to: CGPoint(x: x - dir * icon * 0.8, y: y + icon))
            p.closeSubpath()
            ctx.fill(p, with: .color(c.label))
        }
        func bar(_ x: Double, _ y: Double) {
            ctx.fill(Path(CGRect(x: x - icon * 0.2, y: y - icon, width: icon * 0.4, height: 2 * icon)),
                     with: .color(c.label))
        }
        let nx = w.x + labelAt, ny = w.y // next: ▶▶|
        triangle(nx - icon * 1.3, ny, 1)
        triangle(nx + icon * 0.2, ny, 1)
        bar(nx + icon * 1.25, ny)
        let rx = w.x - labelAt // previous: |◀◀
        triangle(rx + icon * 1.3, ny, -1)
        triangle(rx - icon * 0.2, ny, -1)
        bar(rx - icon * 1.25, ny)
        let bx = w.x, by = w.y + labelAt // play/pause: ▶||
        triangle(bx - icon * 0.9, by, 1)
        bar(bx + icon * 0.75, by)
        bar(bx + icon * 1.55, by)

        // The centre button.
        let cr = mm(Front.centerRadius)
        let centre = Path(ellipseIn: CGRect(x: w.x - cr, y: w.y - cr, width: 2 * cr, height: 2 * cr))
        ctx.fill(centre, with: .linearGradient(Gradient(colors: [c.centreTop, c.centreBottom]),
                                               startPoint: CGPoint(x: w.x, y: w.y - cr),
                                               endPoint: CGPoint(x: w.x, y: w.y + cr)))
        let edge = max(1, mm(0.25))
        ctx.stroke(Path(ellipseIn: CGRect(x: w.x - cr, y: w.y - cr, width: 2 * cr, height: 2 * cr).insetBy(dx: edge / 2, dy: edge / 2)),
                   with: .color(c.ringEdge), lineWidth: edge)
        if session.pressed == "select" {
            ctx.fill(centre, with: .color(.black.opacity(0.12)))
        }
    }

    /// img with each pixel a k x k block.
    private func blocks(_ img: CGImage, _ k: Int) -> CGImage? {
        guard k > 1, let space = CGColorSpace(name: CGColorSpace.sRGB),
              let cg = CGContext(data: nil, width: img.width * k, height: img.height * k, bitsPerComponent: 8,
                                 bytesPerRow: 0, space: space,
                                 bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue) else { return nil }
        cg.interpolationQuality = .none
        cg.draw(img, in: CGRect(x: 0, y: 0, width: img.width * k, height: img.height * k))
        return cg.makeImage()
    }
}
