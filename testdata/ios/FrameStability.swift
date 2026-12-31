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
    static var limit = 3.0
    static func sleep(forTimeInterval interval: TimeInterval) {
        ProcessInfo.processInfo.systemUptime += interval
        precondition(ProcessInfo.processInfo.systemUptime < limit, "unbounded readiness loop")
    }
}

enum XCUIKeyboardKey: String { case delete = "\u{8}" }
typealias XCUIElementSnapshot = XCUIElement
final class XCUICoordinate {
    var target = CGVector.zero
    var taps = [CGVector]()
    func withOffset(_ vector: CGVector) -> XCUICoordinate { target = vector; return self }
    func press(forDuration: TimeInterval, thenDragTo: XCUICoordinate) { fatalError() }
    func tap() { taps.append(target) }
}
// NSObject lets the dialog cases evaluate the agent's own label predicates.
final class XCUIElement: NSObject {
    var children = [XCUIElement]()
    enum Kind: UInt { case any, textField, secureTextField, textView, searchField, button, image, keyboard, scrollView, staticText, `switch` }
    typealias ElementType = Kind
    enum Modifier { case command }
    var elementType = Kind.button
    var identifier = "moving"
    @objc var label = "Button"
    var isHittable = true, isEnabled = true
    var present: (() -> Bool)?
    var exists: Bool { present?() ?? true }
    var onTap: (() -> Void)?, onDelete: (() -> Void)?
    var placeholderValue: String?
    var value: Any? { didSet { valueAt = ProcessInfo.processInfo.systemUptime } }
    var valueAt = 0.0
    // What a snapshot shows of the typed text, by seconds since it was typed.
    var shown: ((Double) -> Any?)?
    var typed = 0
    var settles = false
    var taps = [Double]()
    var toolbar: CGRect?
    var frame: CGRect {
        if let toolbar { return toolbar }
        let now = ProcessInfo.processInfo.systemUptime
        return CGRect(x: 10 + (settles ? min(now, 0.6) : now) * 50, y: 0, width: 40, height: 40)
    }
    func snapshot() throws -> XCUIElement {
        guard [.textField, .secureTextField].contains(elementType) else { return self }
        // A field's snapshot keeps what it showed. An empty field shows its hint.
        let item = XCUIElement()
        (item.elementType, item.identifier, item.isEnabled) = (elementType, identifier, isEnabled)
        (item.settles, item.toolbar, item.placeholderValue) = (settles, toolbar, placeholderValue)
        let text = shown.map { value == nil ? nil : $0(ProcessInfo.processInfo.systemUptime - valueAt) } ?? value
        item.value = (text as? String)?.isEmpty == false ? text : placeholderValue ?? ""
        if elementType == .secureTextField, let text = text as? String, !text.isEmpty { item.value = String(repeating: "•", count: text.count) }
        return item
    }
    func tap() {
        taps.append(ProcessInfo.processInfo.systemUptime)
        caret = characters.count > 12 ? 8 : characters.count
        onTap?()
    }
    // Command-A can select, be ignored or, without Command, type its letter.
    // A tap puts the caret behind the text, or inside one that reaches the middle.
    enum Command { case selects, ignored, lost }
    var command = Command.selects, selected = false, caret = 0, deletes = 0
    private var characters: [Character] { get { Array(value as? String ?? "") } set { value = String(newValue) } }
    private func insert(_ text: String) {
        if selected { (characters, caret, selected) = ([], 0, false) }
        var all = characters
        all.insert(contentsOf: text, at: caret)
        (characters, caret) = (all, caret + text.count)
    }
    func typeKey(_ key: String, modifierFlags: Modifier) {
        precondition(taps.count == 1 && key == "a" && !characters.isEmpty || placeholderValue != nil)
        if command == .lost { insert(key) } else { selected = command == .selects && !characters.isEmpty }
    }
    func typeText(_ text: String) {
        precondition(!taps.isEmpty)
        if text == "\n" { returns += 1; return }
        guard text.allSatisfy({ $0 == "\u{8}" }) else { typed += 1; insert(text); return }
        onDelete?()
        for _ in text {
            deletes += 1
            if selected { insert("") } else if caret > 0 { var all = characters; all.remove(at: caret - 1); caret -= 1; characters = all }
        }
    }
    var returns = 0
    var buttons: XCUIElementQuery { XCUIElementQuery { self.children.filter { $0.elementType == .button } } }
}
// A query is either one fixed element, or live like XCTest's: every read
// evaluates the current dialogs again.
final class XCUIElementQuery {
    var live: (() -> [XCUIElement])?
    private var fixed = 1
    private let single = XCUIElement()
    init(_ live: (() -> [XCUIElement])? = nil) { self.live = live }
    var count: Int {
        get { live?().count ?? fixed }
        set { fixed = newValue }
    }
    var element: XCUIElement {
        guard let live else { return single }
        let found = live()
        precondition(found.count == 1, "XCTest fails on an ambiguous or absent element")
        return found[0]
    }
    func matching(_ predicate: NSPredicate) -> XCUIElementQuery {
        guard let live else { return self }
        return XCUIElementQuery { live().filter { predicate.evaluate(with: $0) } }
    }
    func descendants(matching kind: XCUIElement.Kind) -> XCUIElementQuery {
        guard let live else { fatalError() }
        return XCUIElementQuery { live().flatMap { $0.children }.filter { $0.elementType == kind } }
    }
}
final class XCUIApplication {
    enum State { case runningForeground, runningBackground }
    var state = State.runningForeground
    // The viewport double: when the first frame is drawn, and each wait asked for.
    var firstFrameAt = 0.0
    var waits = [Double]()
    let query = XCUIElementQuery()
    static var configureSafari: ((XCUIApplication) -> Void)?
    static var configureSpringBoard: ((XCUIApplication) -> Void)?
    init(bundleIdentifier: String) {
        if bundleIdentifier == "com.apple.mobilesafari" { Self.configureSafari?(self) }
        if bundleIdentifier == "com.apple.springboard" { Self.configureSpringBoard?(self) }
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

    // The app may report typed text late. Wait for all of it before Return,
    // never type again, and still refuse a field that never shows it.
    @MainActor static func exerciseLateText() throws {
        let cases: [(String, (Double) -> Any?, Failure?)] = [
            ("late", { $0 < 0.6 ? "" : $0 < 1.5 ? "sampl" : "sample" }, nil),
            ("never", { _ in "sampl" }, .changed),
            ("too late", { $0 < 3 ? "sampl" : "sample" }, .changed),
        ]
        for op in ["fill", "fill-submit", "fill-only"] {
            for (name, shown, expected) in cases {
                ProcessInfo.processInfo.systemUptime = 0
                Thread.limit = 5
                defer { Thread.limit = 3 }
                let app = XCUIApplication(bundleIdentifier: "fixture")
                let field = app.query.element
                (field.elementType, field.settles, field.shown) = (.textField, true, shown)
                var failure: Failure?
                do {
                    _ = try Agent().perform(op, op == "fill-only" ? ["sample"] : ["moving", "sample"], app, "device", "fixture", {}, { .infinity })
                } catch let refused as Failure { failure = refused }
                precondition(failure == expected && field.typed == 1 && field.taps.count == 1, "\(op) \(name)")
                precondition(field.returns == (expected == nil && op == "fill-submit" ? 1 : 0), "Return needs the whole text")
                precondition(ProcessInfo.processInfo.systemUptime - field.valueAt < 2.2)
            }
            // The caller's deadline ends the wait, as it ends every other one.
            ProcessInfo.processInfo.systemUptime = 0
            let app = XCUIApplication(bundleIdentifier: "fixture")
            let field = app.query.element
            (field.elementType, field.settles, field.shown) = (.textField, true, { _ in "sampl" })
            do {
                _ = try Agent().perform(op, op == "fill-only" ? ["sample"] : ["moving", "sample"], app, "device", "fixture",
                    { if field.typed > 0, ProcessInfo.processInfo.systemUptime - field.valueAt > 0.5 { throw Failure.expired } }, { .infinity })
                preconditionFailure("an expired fill cannot succeed")
            } catch Failure.expired { precondition(field.typed == 1 && field.returns == 0) }
        }
    }

    // Old text goes whatever Command-A does with it, and wherever a tap puts
    // the caret. Text that cannot be deleted must never pass as the new one.
    @MainActor static func exerciseOldText() throws {
        let long = String(repeating: "An old text. ", count: 20)
        for kind in [XCUIElement.Kind.textField, .secureTextField] {
            for (old, hint) in [(nil, nil), (nil, "Name"), ("a", nil), ("banana", "Name"), (long, nil), (long, "Name")] as [(String?, String?)] {
                for command in [XCUIElement.Command.selects, .ignored, .lost] {
                    for (op, value) in [("fill-submit", "sample"), ("fill", "")] where value != "" || hint == nil || kind == .secureTextField {
                        ProcessInfo.processInfo.systemUptime = 0
                        let app = XCUIApplication(bundleIdentifier: "fixture")
                        let field = app.query.element
                        (field.elementType, field.settles, field.placeholderValue) = (kind, true, hint)
                        (field.value, field.command) = (old, command)
                        _ = try Agent().perform(op, ["moving", value], app, "device", "fixture", {}, { .infinity })
                        precondition(field.value as? String ?? "" == value && field.typed == (value.isEmpty ? 0 : 1))
                        precondition(field.returns == (op == "fill-submit" ? 1 : 0) && (old != nil || hint != nil || field.deletes == 0))
                    }
                }
            }
        }
        // The field ignores every key: it still shows the old text.
        ProcessInfo.processInfo.systemUptime = 0
        Thread.limit = 6
        defer { Thread.limit = 3 }
        let app = XCUIApplication(bundleIdentifier: "fixture")
        let field = app.query.element
        (field.elementType, field.settles, field.value, field.shown) = (.textField, true, "old", { _ in "old" })
        do {
            _ = try Agent().perform("fill-submit", ["moving", "sample"], app, "device", "fixture", {}, { .infinity })
            preconditionFailure("a field that keeps its old text was not filled")
        } catch Failure.changed { precondition(field.returns == 0 && field.typed == 1 && field.taps.count == 1) }
        // A password field that turns plain while it is cleared gets no text,
        // and one that something covers is not tapped again.
        for covered in [false, true] {
            ProcessInfo.processInfo.systemUptime = 0
            let app = XCUIApplication(bundleIdentifier: "fixture")
            let field = app.query.element
            (field.elementType, field.settles, field.value, field.command) = (.secureTextField, true, long, .ignored)
            field.onDelete = { if covered { field.isHittable = false } else { field.elementType = .textField } }
            do {
                _ = try Agent().perform("fill-submit", ["moving", "sample"], app, "device", "fixture", {}, { .infinity })
                preconditionFailure("a field that was not cleared was not filled")
            } catch Failure.changed { precondition(field.returns == 0 && field.typed == (covered ? 1 : 0) && field.taps.count == 1) }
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

    // Dialogs as the agent queries them, with a record of every button tapped.
    private final class Dialogs {
        var sheets = [XCUIElement](), alerts = [XCUIElement](), tapped = [String]()
        var closes = true
        private var shown = [XCUIElement]() // a closed dialog outlives its queries
        func dialog(_ title: String, _ labels: [String]) -> XCUIElement {
            let dialog = XCUIElement()
            shown.append(dialog)
            dialog.label = title
            dialog.present = { [unowned self, unowned dialog] in (sheets + alerts).contains { $0 === dialog } }
            dialog.children = labels.map { label in
                let button = XCUIElement()
                button.label = label
                button.toolbar = CGRect(x: 20, y: 600, width: 300, height: 50)
                button.onTap = { [unowned self, unowned button, unowned dialog] in
                    tapped.append(button.label)
                    if closes {
                        sheets.removeAll { $0 === dialog }
                        alerts.removeAll { $0 === dialog }
                    }
                }
                return button
            }
            return dialog
        }
        func attach(_ app: XCUIApplication) {
            app.sheets.live = { [unowned self] in sheets }
            app.alerts.live = { [unowned self] in alerts }
        }
    }

    // The consent boundary of declineSavePassword(): whatever is on screen,
    // the save button is never pressed, and only a complete, unambiguous
    // offer in the target app is answered. The sheets are doubles: this
    // proves the agent's decisions, not how iOS presents its own sheet.
    @MainActor static func exerciseSavePassword() throws {
        let offer = "Save Password?", both = ["Save Password", "Not Now"]
        Thread.limit = 12
        defer { Thread.limit = 3; XCUIApplication.configureSpringBoard = nil }
        enum Expected: Equatable { case declined, absent, stops(String) }
        typealias Setup = (Dialogs, XCUIApplication) -> Void
        func shows(_ title: String, _ labels: [String]) -> Setup { { d, _ in d.sheets = [d.dialog(title, labels)] } }
        let cases: [(String, Setup, (Dialogs, XCUIApplication) -> Void, Expected)] = [
            ("offer", shows(offer, both), { _, _ in }, .declined),
            ("short save label", shows(offer, ["Save", "Not Now"]), { _, _ in }, .declined),
            ("late offer", { _, _ in }, { d, _ in
                if d.sheets.isEmpty, d.tapped.isEmpty, ProcessInfo.processInfo.systemUptime >= 2 { d.sheets = [d.dialog(offer, both)] }
            }, .declined),
            ("nothing", { _, _ in }, { _, _ in }, .absent),
            ("other title", shows("Save changes?", both), { _, _ in }, .absent),
            ("title in another case", shows("Save password?", both), { _, _ in }, .absent),
            ("title with more text", shows("Save Password? Really", both), { _, _ in }, .absent),
            ("same title in an alert", { d, _ in d.alerts = [d.dialog(offer, both)] }, { _, _ in }, .absent),
            ("third button", shows(offer, both + ["Never for This App"]), { _, _ in }, .stops("changed")),
            ("no decline button", shows(offer, ["Save Password", "Cancel"]), { _, _ in }, .stops("changed")),
            ("no save button", shows(offer, ["Update Password", "Not Now"]), { _, _ in }, .stops("changed")),
            ("two decline buttons", shows(offer, ["Not Now", "Not Now"]), { _, _ in }, .stops("changed")),
            ("two offers", { d, _ in d.sheets = [d.dialog(offer, both), d.dialog(offer, both)] }, { _, _ in }, .stops("ambiguous")),
            ("another sheet", { d, _ in d.sheets = [d.dialog(offer, both), d.dialog("Share", ["Not Now"])] }, { _, _ in }, .stops("ambiguous")),
            ("alert in front", { d, _ in
                d.sheets = [d.dialog(offer, both)]
                d.alerts = [d.dialog("Allow notifications?", ["Allow", "Not Now"])]
            }, { _, _ in }, .stops("changed")),
            ("title changes before the tap", shows(offer, both), { d, _ in
                if ProcessInfo.processInfo.systemUptime >= 0.2 { d.sheets.first?.label = "Delete account?" }
            }, .stops("changed")),
            ("button changes before the tap", shows(offer, both), { d, _ in
                if ProcessInfo.processInfo.systemUptime >= 0.2 { d.sheets.first?.children[1].label = "Save" }
            }, .stops("changed")),
            ("alert arrives before the tap", shows(offer, both), { d, _ in
                if d.alerts.isEmpty, ProcessInfo.processInfo.systemUptime >= 0.2 { d.alerts = [d.dialog("Allow?", ["Allow"])] }
            }, .stops("changed")),
            ("disabled button", { d, _ in
                d.sheets = [d.dialog(offer, both)]
                d.sheets[0].children[1].isEnabled = false
            }, { _, _ in }, .stops("notHittable")),
            ("app leaves", { _, _ in }, { _, app in
                if ProcessInfo.processInfo.systemUptime >= 1 { app.state = .runningBackground }
            }, .stops("missing")),
            ("deadline", shows(offer, both), { _, _ in
                if ProcessInfo.processInfo.systemUptime >= 0.2 { throwExpired = true }
            }, .stops("expired")),
        ]
        for (name, setup, change, expected) in cases {
            ProcessInfo.processInfo.systemUptime = 0
            throwExpired = false
            let dialogs = Dialogs(), app = XCUIApplication(bundleIdentifier: "fixture")
            dialogs.attach(app)
            setup(dialogs, app)
            var result = Expected.absent
            do {
                let answer = try Agent().perform("decline-save-password", ["4000"], app, "device", "fixture", {
                    change(dialogs, app)
                    if throwExpired { throw Failure.expired }
                }, { .infinity })
                result = answer == ["true"] ? .declined : .absent
                precondition(answer == ["true"] || answer == ["false"], name)
            } catch let error as Failure { result = .stops(error.rawValue) }
            precondition(result == expected, "\(name): \(result)")
            precondition(dialogs.tapped == (expected == .declined ? ["Not Now"] : []), "\(name): tapped \(dialogs.tapped)")
        }

        // One press, never repeated: an offer that stays is not a success.
        ProcessInfo.processInfo.systemUptime = 0
        let stuck = Dialogs(), app = XCUIApplication(bundleIdentifier: "fixture")
        stuck.attach(app)
        stuck.closes = false
        stuck.sheets = [stuck.dialog(offer, both)]
        do {
            _ = try Agent().perform("decline-save-password", [], app, "device", "fixture", {
                if ProcessInfo.processInfo.systemUptime >= 5 { throw Failure.expired }
            }, { .infinity })
            preconditionFailure("an offer still shown was reported as declined")
        } catch Failure.expired { precondition(stuck.tapped == ["Not Now"]) }

        // An offer outside the target app needs the explicit answer-alert
        // command, which presses exactly the button the test names.
        for (op, args, tapped, expected) in [
            ("decline-save-password", ["0"], [], "false"),
            ("answer-alert-if-shown", ["Not Now", "0"], ["Not Now"], "true"),
            ("answer-alert", ["Not now"], [], "missing"),
            ("answer-alert", ["Not"], [], "missing"),
        ] as [(String, [String], [String], String)] {
            ProcessInfo.processInfo.systemUptime = 0
            let system = Dialogs(), inside = Dialogs(), app = XCUIApplication(bundleIdentifier: "fixture")
            inside.attach(app)
            system.sheets = [system.dialog(offer, both)]
            XCUIApplication.configureSpringBoard = { system.attach($0) }
            do {
                let answer = try Agent().perform(op, args, app, "device", "fixture", {}, { .infinity })
                precondition(answer == [expected], op)
            } catch let error as Failure { precondition(error.rawValue == expected, "\(op): \(error)") }
            precondition(system.tapped == tapped, op)
        }
        for wait in ["-1", "10001", "0.5", "04", "", "x"] {
            do {
                _ = try Agent().perform("decline-save-password", [wait], app, "device", "fixture", {}, { .infinity })
                preconditionFailure("accepted an invalid wait")
            } catch Failure.invalid {}
        }
    }
    @MainActor private static var throwExpired = false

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
        try Agent.exerciseLateText()
        try Agent.exerciseOldText()
        try Agent.exerciseViewport()
        try Agent.exerciseSavePassword()
        try Agent.exerciseStateDelivery()
    }
}
