import CoreGraphics
// Host-side test doubles for Agent.perform, compiled into the smoke's
// private directory. No wall clock, display cadence or Simulator needed.
struct XCUIScreen {
    static let main = XCUIScreen()
    func screenshot() -> Self { self }
    static var frame = Data(base64Encoded: "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGOQiFL+DwACuAGVNOvCSgAAAABJRU5ErkJggg==")! // 1x1 RGBA
    var pngRepresentation: Data { Self.frame }
}
class XCTestCase { var continueAfterFailure = true }
struct ProcessInfo {
    static var processInfo = ProcessInfo()
    var systemUptime = 0.0
    let environment = [String: String]()
}
enum Thread {
    static func sleep(forTimeInterval interval: TimeInterval) {
        ProcessInfo.processInfo.systemUptime += interval
        precondition(ProcessInfo.processInfo.systemUptime < 3, "unbounded readiness loop")
    }
}

typealias XCUIElementSnapshot = XCUIElement
final class XCUICoordinate {
    var target = CGVector.zero
    var taps = [CGVector]()
    func withOffset(_ vector: CGVector) -> XCUICoordinate { target = vector; return self }
    func press(forDuration: TimeInterval, thenDragTo: XCUICoordinate) { fatalError() }
    func tap() { taps.append(target) }
}
final class XCUIElement {
    var children = [XCUIElement]()
    enum Kind: UInt { case any, textField, secureTextField, textView, searchField, button, image, keyboard, scrollView, staticText, `switch` }
    typealias ElementType = Kind
    enum Modifier { case command }
    enum Key { case delete }
    var elementType = Kind.button
    var identifier = "moving"
    let label = "Button"
    var isHittable = true, isEnabled = true, exists = true
    let placeholderValue: String? = nil
    var value: Any?
    var settles = false
    var taps = [Double]()
    var toolbar: CGRect?
    var frame: CGRect {
        if let toolbar { return toolbar }
        let now = ProcessInfo.processInfo.systemUptime
        return CGRect(x: 10 + (settles ? min(now, 0.6) : now) * 50, y: 0, width: 40, height: 40)
    }
    func snapshot() throws -> XCUIElement { self }
    func tap() { taps.append(ProcessInfo.processInfo.systemUptime) }
    func typeKey(_ key: String, modifierFlags: Modifier) { precondition(taps.count == 1) }
    func typeKey(_ key: Key, modifierFlags: [Modifier]) { fatalError() }
    func typeText(_ text: String) { precondition(taps.count == 1); value = text }
    var buttons: XCUIElementQuery { fatalError() }
}
final class XCUIElementQuery {
    var count = 1
    let element = XCUIElement()
    func matching(_ predicate: NSPredicate) -> XCUIElementQuery { self }
    func descendants(matching: XCUIElement.Kind) -> XCUIElementQuery { fatalError() }
}
final class XCUIApplication {
    enum State { case runningForeground, runningBackground }
    var state = State.runningForeground
    // The viewport double: when the first frame is drawn, and each wait asked for.
    var firstFrameAt = 0.0
    var waits = [Double]()
    let query = XCUIElementQuery()
    static var configureSafari: ((XCUIApplication) -> Void)?
    init(bundleIdentifier: String) {
        if bundleIdentifier == "com.apple.mobilesafari" { Self.configureSafari?(self) }
    }
    func descendants(matching: XCUIElement.Kind) -> XCUIElementQuery { query }
    func snapshot() throws -> XCUIElement { fatalError() }
    var keyboards: XCUIElementQuery { fatalError() }
    var buttons: XCUIElementQuery { fatalError() }
    let sheets = XCUIElementQuery(), alerts = XCUIElementQuery()
    var frame: CGRect {
        ProcessInfo.processInfo.systemUptime >= firstFrameAt ? CGRect(x: 0, y: 0, width: 400, height: 800) : .zero
    }
    let origin = XCUICoordinate()
    func coordinate(withNormalizedOffset: CGVector) -> XCUICoordinate { origin }
    func activate() { fatalError() }
    func terminate() { fatalError() }
    func wait(for state: State, timeout: Double) -> Bool { waits.append(timeout); return false }
}

extension Agent {
    @MainActor static func exerciseToolbar() throws {
        defer { XCUIApplication.configureSafari = nil }
        let app = XCUIApplication(bundleIdentifier: "fixture")
        for mode in ["stable", "moved", "alert", "sheet", "lateAlert", "lateSheet", "offscreen", "content", "cancelled"] {
            ProcessInfo.processInfo.systemUptime = 0
            var browser: XCUIApplication!
            XCUIApplication.configureSafari = { safari in
                browser = safari
                safari.sheets.count = mode == "sheet" ? 1 : 0
                safari.alerts.count = mode == "alert" ? 1 : 0
                let field = safari.query.element
                field.elementType = .textField
                field.identifier = "TabBarItemTitle"
                field.isHittable = false
                let y: CGFloat = mode == "offscreen" ? -20 : mode == "content" ? 400 : 710
                field.toolbar = CGRect(x: 50, y: y, width: 300, height: 40)
            }
            do {
                _ = try Agent().perform("focus-address", [], app, "device", "fixture", {
                    if mode == "cancelled" { throw Failure.expired }
                    if ProcessInfo.processInfo.systemUptime >= 0.3 {
                        if mode == "lateAlert" { browser.alerts.count = 1 }
                        if mode == "lateSheet" { browser.sheets.count = 1 }
                    }
                    if mode == "moved" { browser.query.element.toolbar?.origin.x += 1 }
                }, { .infinity })
                precondition(mode == "stable" && browser.origin.taps == [CGVector(dx: 200, dy: 730)])
            } catch let error as Failure {
                let expected: Failure = mode == "moved" ? .changed : mode == "cancelled" ? .expired : .notHittable
                precondition(mode != "stable" && error == expected && browser.origin.taps.isEmpty)
            }
            precondition(browser.query.element.taps.isEmpty)
        }
    }

    @MainActor static func exerciseSearchField() throws {
        for op in ["fill-only", "fill"] {
            ProcessInfo.processInfo.systemUptime = 0
            let agent = Agent()
            let app = XCUIApplication(bundleIdentifier: "fixture")
            let field = app.query.element
            field.elementType = .searchField
            field.settles = true
            let args = op == "fill" ? [field.identifier, "sample"] : ["sample"]
            _ = try agent.perform(op, args, app, "device", "fixture", {}, { .infinity })
            let value = try agent.perform("text", [field.identifier], app, "device", "fixture", {}, { .infinity })
            precondition(field.taps.count == 1 && field.label != "sample" && value == ["sample"])
        }
    }

    @MainActor static func exerciseDigest() throws {
        let digest = try Agent().perform("screen-digest", [], XCUIApplication(bundleIdentifier: "fixture"),
                                         "device", "fixture", {}, { 5 })
        precondition(digest == ["8a78350047c2bd75073b96459f4bfe03151787009a75ebe87cc09982719939c2"])
        precondition(validDisplayPNG(Data(base64Encoded: "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAAAklEQVR4nGKkkSsAAAALSURBVGOQiFL+DwACuAGVkxfShgAAAABJRU5ErkJggg==")!))
        let original = XCUIScreen.frame
        defer { XCUIScreen.frame = original }
        for encoded in [
            "iVBORw0KGgoAAAAASUVORK5CYII=", // missing image
            "iVBORw0KGgoAAAANSUhEUgAAAAAAAAABCAYAAADw16+3AAAADUlEQVR4nGOQiFL+DwACuAGVNOvCSgAAAABJRU5ErkJggg==", // zero width
            "iVBORw0KGgoAAAANSUhEUv////8AAAABCAYAAAAAXBbKAAAADUlEQVR4nGOQiFL+DwACuAGVNOvCSgAAAABJRU5ErkJggg==", // oversized output
            "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAAA0lEQVRhYmMzr9ZyAAAAAElFTkSuQmCC", // bad compression
            "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAACklEQVR4nGNgBAAAAwACS/Xd6gAAAABJRU5ErkJggg==", // short row
            "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nONkYGRiBgAAPAAQX3rShgAAAABJRU5ErkJggg==", // bad filter
            "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADklEQVR4nGOQiFL+DwACuAGVIQhWvJ8AAAAASUVORK5CYII=", // trailing data
            "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAAAElEQVQ1rwYeAAAAAElFTkSuQmCC", // empty data
            "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGOQiFL+DwACuAGVNOvCSgAAAABJRU5ErkJgAA==", // invalid CRC
            "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJ/////wAAAABJRU5ErkJggg==", // truncated chunk
        ] {
            XCUIScreen.frame = Data(base64Encoded: encoded)!
            do {
                _ = try Agent().perform("screen-digest", [], XCUIApplication(bundleIdentifier: "fixture"),
                                        "device", "fixture", {}, { 5 })
                preconditionFailure("invalid frame accepted")
            } catch Failure.unsupported {}
        }
    }

    // The foreground wait never outlasts the caller's deadline, and a frame
    // that never comes is answered as expired before it, not after.
    @MainActor static func exerciseViewport() throws {
        for (left, expected) in [(40.0, 15.0), (3.2, 3.2), (-1.0, 0.0)] {
            let app = XCUIApplication(bundleIdentifier: "fixture")
            app.state = .runningBackground
            do {
                _ = try Agent().perform("viewport", [], app, "device", "fixture", {}, { left })
                preconditionFailure("a background app has no viewport")
            } catch Failure.missing {
                precondition(app.waits == [expected])
            }
        }
        for (drawn, size) in [(0.5, ["400", "800"]), (5.0, [])] {
            ProcessInfo.processInfo.systemUptime = 0
            let app = XCUIApplication(bundleIdentifier: "fixture")
            app.firstFrameAt = drawn
            let left = { 1.0 - ProcessInfo.processInfo.systemUptime }
            do {
                let result = try Agent().perform("viewport", [], app, "device", "fixture", {}, left)
                precondition(result == size && ProcessInfo.processInfo.systemUptime >= drawn)
            } catch Failure.expired {
                precondition(size.isEmpty && ProcessInfo.processInfo.systemUptime <= 1.25 && app.waits.isEmpty)
            }
        }
    }

    // XCTest queues app state changes for the main run loop. A request must
    // see one that arrived since the last, in both directions.
    @MainActor static func exerciseStateDelivery() throws {
        defer { XCUIApplication.configureSafari = nil }
        XCUIApplication.configureSafari = { $0.state = .runningBackground }
        let app = XCUIApplication(bundleIdentifier: "fixture")
        app.state = .runningBackground
        for (state, expected) in [(XCUIApplication.State.runningForeground, "app"), (.runningBackground, "other")] {
            RunLoop.main.perform { app.state = state }
            let seen = try Agent().perform("browser-state", [], app, "device", "fixture", {}, { 5 })
            precondition(seen == [expected])
        }
        RunLoop.main.perform { app.state = .runningBackground }
        app.state = .runningForeground
        do {
            _ = try Agent().perform("count", ["moving"], app, "device", "fixture", {}, { 5 })
            preconditionFailure("an app that left the front cannot prove absence")
        } catch Failure.missing {}
    }

    @MainActor static func exerciseGuard() throws {
        ProcessInfo.processInfo.systemUptime = 0
        let app = XCUIApplication(bundleIdentifier: "fixture")
        let element = app.query.element
        element.settles = true
        element.elementType = .switch
        element.value = "0"
        let agent = Agent()
        let matched = try agent.perform("matches-state", ["moving", "10"], app, "device", "fixture", {}, { .infinity })
        precondition(matched == ["true"])
        do {
            _ = try agent.perform("tap-when", ["moving", "10"], app, "device", "fixture", {
                if ProcessInfo.processInfo.systemUptime > 0.3 { element.value = "1" }
            }, { .infinity })
            preconditionFailure("tapped after switch changed")
        } catch Failure.changed { precondition(element.taps.isEmpty) }
        element.value = "0"
        _ = try agent.perform("tap-when", ["moving", "10"], app, "device", "fixture", {}, { .infinity })
        precondition(element.taps.count == 1)
    }

    @MainActor static func exerciseMotion() throws {
        for op in ["tap", "fill"] {
            for settles in [true, false] {
                ProcessInfo.processInfo.systemUptime = 0
                let app = XCUIApplication(bundleIdentifier: "fixture")
                let element = app.query.element
                element.settles = settles
                element.elementType = op == "tap" ? .button : .textField
                let args = op == "tap" ? ["moving"] : ["moving", "sample"]
                do {
                    _ = try Agent().perform(op, args, app, "device", "fixture", {}, { .infinity })
                    precondition(settles && element.taps.count == 1)
                    // Motion ends at 600 ms. The frame must then stay fixed for 300 ms.
                    precondition(element.taps[0] >= 0.9 && element.taps[0] < 1.5)
                    if op == "fill" { precondition(element.value as? String == "sample") }
                } catch Failure.notHittable {
                    precondition(!settles && element.taps.isEmpty && element.value == nil)
                }
            }
        }
    }
}
@main struct FrameStability {
    @MainActor static func main() throws {
        try Agent.exerciseDigest()
        try Agent.exerciseGuard()
        try Agent.exerciseMotion()
        try Agent.exerciseToolbar()
        try Agent.exerciseSearchField()
        try Agent.exerciseViewport()
        try Agent.exerciseStateDelivery()
    }
}
