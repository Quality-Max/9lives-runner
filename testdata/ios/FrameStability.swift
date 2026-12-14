import CoreGraphics
// Host-side test doubles for Agent.perform, compiled into the smoke's
// private directory. No wall clock, display cadence or Simulator needed.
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

final class XCUIElement {
    enum Kind: UInt { case any, textField, secureTextField, textView, searchField, button }
    typealias ElementType = Kind
    enum Modifier { case command }
    enum Key { case delete }
    var elementType = Kind.button
    let identifier = "moving"
    let label = "Button"
    let isHittable = true, isEnabled = true, exists = true
    let placeholderValue: String? = nil
    var value: Any?
    var settles = false
    var taps = [Double]()
    var frame: CGRect {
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
    let count = 1, element = XCUIElement()
    func matching(_ predicate: NSPredicate) -> XCUIElementQuery { self }
    func descendants(matching: XCUIElement.Kind) -> XCUIElementQuery { fatalError() }
}
final class XCUIApplication {
    enum State { case runningForeground }
    let state = State.runningForeground
    let query = XCUIElementQuery()
    init(bundleIdentifier: String) {}
    func descendants(matching: XCUIElement.Kind) -> XCUIElementQuery { query }
    func snapshot() throws -> XCUIElement { fatalError() }
    var keyboards: XCUIElementQuery { fatalError() }
    var buttons: XCUIElementQuery { fatalError() }
    var sheets: XCUIElementQuery { fatalError() }
    var alerts: XCUIElementQuery { fatalError() }
    var frame: CGRect { fatalError() }
    func terminate() { fatalError() }
    func wait(for state: State, timeout: Double) -> Bool { fatalError() }
}

extension Agent {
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
                    _ = try Agent().perform(op, args, app, "device", "fixture", {})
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
@main struct FrameStability { @MainActor static func main() throws { try Agent.exerciseMotion() } }
