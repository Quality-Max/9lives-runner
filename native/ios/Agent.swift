import zlib
import CryptoKit
import Darwin
import Foundation
import XCTest

// A single connection to the worker in the engine's private socket directory.
// No listening port, reconnect, request queue or retry of an interrupted action.
private let protocolVersion = "9l.device/1"
private let maxBytes = 32768
private enum Failure: String, Error {
    case invalid, expired, missing, ambiguous, unsupported, notHittable, changed
}

// Validate the non-interlaced screenshot, including the actual scanlines.
// Never allocate an unbounded output buffer based on the image header.
private func validDisplayPNG(_ png: Data) -> Bool {
    guard png.count <= 64 * 1024 * 1024, png.starts(with: [137, 80, 78, 71, 13, 10, 26, 10]) else { return false }
    return png.withUnsafeBytes { (bytes: UnsafeRawBufferPointer) -> Bool in
        func word(_ i: Int) -> UInt32 { bytes.loadUnaligned(fromByteOffset: i, as: UInt32.self).bigEndian }
        var offset = 8, stride = 0, height = 0
        var compressed = Data()
        var sawData = false, ended = false
        for _ in 0..<16384 {
            guard offset + 12 <= bytes.count else { return false }
            let length = Int(word(offset)), end = offset + 8 + length
            guard end + 4 <= bytes.count,
                  crc32(0, bytes.bindMemory(to: UInt8.self).baseAddress! + offset + 4, UInt32(length + 4)) == word(end)
            else { return false }
            let type = word(offset + 4)
            if offset == 8 {
                guard type == 0x49484452, length == 13 else { return false } // IHDR
                let width = Int(word(16)), depth = Int(bytes[24]), color = Int(bytes[25])
                height = Int(word(20))
                let channels = [1, 0, 3, 0, 2, 0, 4]
                guard width > 0, height > 0, color < channels.count, channels[color] > 0,
                      depth == 8 || depth == 16, bytes[26] == 0, bytes[27] == 0, bytes[28] == 0 else { return false }
                stride = 1 + width * channels[color] * (depth / 8)
                guard height <= (128 * 1024 * 1024) / stride else { return false }
            } else if type == 0x49444154 { // IDAT
                guard !ended else { return false }
                sawData = true
                compressed.append(contentsOf: bytes[(offset + 8)..<end])
            } else if type == 0x49454e44 { // IEND
                guard length == 0, end + 4 == bytes.count, !compressed.isEmpty else { return false }
                var size = UInt(stride * height), consumed = UInt(compressed.count)
                var output = [UInt8](repeating: 0, count: Int(size))
                let status = compressed.withUnsafeBytes { input in
                    uncompress2(&output, &size, input.bindMemory(to: UInt8.self).baseAddress, &consumed)
                }
                guard status == Z_OK, consumed == compressed.count, size == output.count else { return false }
                return Swift.stride(from: 0, to: output.count, by: stride).allSatisfy { output[$0] <= 4 }
            } else {
                // Skip only well-formed ancillary chunk names.
                guard (97...122).contains(bytes[offset + 4]), (65...90).contains(bytes[offset + 6]),
                      [bytes[offset + 5], bytes[offset + 7]].allSatisfy({ (65...90).contains($0) || (97...122).contains($0) })
                else { return false }
                if sawData { ended = true }
            }
            offset = end + 4
        }
        return false
    }
}

// Match the SDK and Android Cc check. Format characters such as the
// zero-width joiner in an emoji sequence are part of the exact string.
private func hasControl(_ text: String) -> Bool {
    text.unicodeScalars.contains { $0.properties.generalCategory == .control }
}

private func connectWorker(_ path: String) throws -> FileHandle {
    var address = sockaddr_un()
    address.sun_family = sa_family_t(AF_UNIX)
    address.sun_len = UInt8(MemoryLayout<sockaddr_un>.size)
    guard path.hasPrefix("/"), path.utf8.count <= 102 else { throw Failure.invalid }
    withUnsafeMutableBytes(of: &address.sun_path) { $0.copyBytes(from: path.utf8) }
    let fd = socket(AF_UNIX, SOCK_STREAM, 0)
    guard fd >= 0 else { throw Failure.invalid }
    let file = FileHandle(fileDescriptor: fd, closeOnDealloc: true)
    var one: Int32 = 1
    let size = socklen_t(address.sun_len)
    guard setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &one, 4) == 0,
          withUnsafePointer(to: &address, { ptr in
              ptr.withMemoryRebound(to: sockaddr.self, capacity: 1) { connect(fd, $0, size) }
          }) == 0 else { throw Failure.invalid }
    return file
}

final class Agent: XCTestCase {
    @MainActor func testSession() throws {
        continueAfterFailure = false
        let environment = ProcessInfo.processInfo.environment
        guard let path = environment["NINELIVES_SOCKET"], let bundle = environment["NINELIVES_BUNDLE"],
              let device = environment["SIMULATOR_UDID"] else { throw Failure.invalid }
        let worker = try connectWorker(path)
        defer { try? worker.close() }
        let app = XCUIApplication(bundleIdentifier: bundle)
        var sequence = 0
        var data = Data()
        var buffer = [UInt8](repeating: 0, count: 4096)
        while true {
            let count = read(worker.fileDescriptor, &buffer, buffer.count)
            if count == 0 { return }
            if count < 0 && errno == EINTR { continue }
            guard count > 0, data.count + count <= maxBytes else { throw Failure.invalid }
            data.append(contentsOf: buffer.prefix(count))
            guard data.last == 10 else { continue }
            guard data.dropLast().firstIndex(of: 10) == nil else { throw Failure.invalid }
            let frame = try JSONDecoder().decode([String].self, from: data)
            data.removeAll(keepingCapacity: true)
            sequence += 1
            guard (4...6).contains(frame.count), frame[0] == protocolVersion, frame[1] == String(sequence),
                  let deadline = Int64(frame[3]), (sequence == 1) == (frame[2] == "hello") else { throw Failure.invalid }
            var reply = Array(frame.prefix(3))
            do {
                // Check again immediately before each input event, including after a
                // potentially blocking XCTest query. An expired action is never replayed.
                func check() throws {
                    guard Int64(Date().timeIntervalSince1970 * 1000) < deadline else { throw Failure.expired }
                    var pollState = pollfd(fd: worker.fileDescriptor, events: Int16(POLLIN), revents: 0)
                    guard poll(&pollState, 1, 0) == 0 else { throw Failure.invalid }
                }
                try check()
                // Seconds left before the caller's deadline, less half a second
                // so an answer arrives before the worker gives up on the reply.
                func left() -> TimeInterval { Double(deadline - Int64(Date().timeIntervalSince1970 * 1000)) / 1000 - 0.5 }
                let result = try perform(frame[2], Array(frame.dropFirst(4)), app, device, bundle, check, left)
                if frame[2] == "elements", try JSONEncoder().encode(result).count + 128 >= maxBytes {
                    throw Failure.unsupported
                }
                reply += ["ok"] + result
            } catch let failure as Failure {
                reply += ["error", failure.rawValue]
            }
            var bytes = try JSONEncoder().encode(reply)
            bytes.append(10)
            guard bytes.count <= maxBytes else { throw Failure.invalid }
            try worker.write(contentsOf: bytes)
        }
    }

    // XCTest can expose exactly the same value for a hint and real input.
    // Use one snapshot so the type, hint and content refer to the same control.
    @MainActor private func text(_ element: XCUIElement, _ id: String) throws -> String {
        guard let item = try? element.snapshot(), item.identifier == id else { throw Failure.changed }
        let result: String?
        switch item.elementType {
        case .secureTextField: throw Failure.unsupported
        case .textField, .textView, .searchField:
            result = item.value as? String
            if let hint = item.placeholderValue, !hint.isEmpty, result == hint { throw Failure.unsupported }
        default: result = item.label
        }
        guard let value = result, value.utf8.count <= 4096 else { throw Failure.unsupported }
        return value
    }

    // Whether a field shows what was typed, from one snapshot. A secure field
    // shows its mask: only the length can be compared, and never to its hint.
    @MainActor private func shows(_ element: XCUIElement, _ id: String, _ value: String) throws -> Bool {
        guard let item = try? element.snapshot(), item.identifier == id else { throw Failure.changed }
        guard item.elementType == .secureTextField else { return try text(element, id) == value }
        let shown = item.value as? String ?? ""
        if value.isEmpty { return shown.isEmpty || shown == item.placeholderValue }
        return shown.count == value.count && shown != item.placeholderValue
    }

    // An app can report new text to accessibility after XCTest has finished
    // typing. Only read again, for up to two seconds: nothing is typed twice.
    @MainActor private func waitUntil(_ check: () throws -> Void, _ matches: () throws -> Bool) throws {
        let until = ProcessInfo.processInfo.systemUptime + 2
        while true {
            try check()
            let refused: Failure
            do {
                if try matches() { return }
                refused = .changed
            } catch let failure as Failure { refused = failure }
            guard ProcessInfo.processInfo.systemUptime < until else { throw refused }
            Thread.sleep(forTimeInterval: 0.1)
        }
    }

    // How much text a field shows. A hint can be reported as the value: it
    // counts as none, though a field may hold exactly that text.
    @MainActor private func length(_ item: XCUIElementSnapshot) -> Int {
        let shown = item.value as? String ?? ""
        return shown == item.placeholderValue ? 0 : shown.count
    }

    // An appearing control can already be hittable while the transition
    // still consumes touches. Sample its frame before sending a single tap.
    @MainActor private func ready(_ query: XCUIElementQuery, _ id: String, buttonLabel: Bool = false, textLabel: Bool = false,
                                  _ check: () throws -> Void) throws -> XCUIElement {
        let start = ProcessInfo.processInfo.systemUptime
        var since = start
        var last = CGRect.zero
        while ProcessInfo.processInfo.systemUptime - start < 1.5 {
            try check()
            guard query.count == 1 else { throw Failure.changed }
            let element = query.element
            guard let item = try? element.snapshot(),
                  buttonLabel ? (item.elementType == .button && item.label == id) :
                    textLabel ? item.label == id : item.identifier == id
                  else { throw Failure.changed }
            let now = ProcessInfo.processInfo.systemUptime
            if item.frame != last || item.frame.isEmpty || !item.isEnabled {
                last = item.frame
                since = now
            } else if now - since >= 0.3 && element.isHittable {
                try check()
                return element
            }
            Thread.sleep(forTimeInterval: 0.1)
        }
        throw Failure.notHittable
    }

    private func alertWait(_ raw: String) throws -> TimeInterval {
        guard let ms = Int(raw), (0...10000).contains(ms), String(ms) == raw else { throw Failure.invalid }
        return Double(ms) / 1000
    }

    // Only an explicit request can decline a save offer. A "Not Now"
    // elsewhere in the hierarchy never qualifies. Keep the query scoped
    // through the tap so a navigation cannot redirect it to another button.
    @MainActor private func declineSavePassword(_ app: XCUIApplication, wait: TimeInterval = 4, _ check: () throws -> Void) throws -> Bool {
        let until = ProcessInfo.processInfo.systemUptime + wait
        let sheets = app.sheets.matching(NSPredicate(format: "label == %@", "Save Password?"))
        while true {
            try check()
            let count = sheets.count
            guard app.state == .runningForeground else { throw Failure.missing }
            if count > 0 {
                guard count == 1, app.sheets.count == 1 else { throw Failure.ambiguous }
                break
            }
            let left = until - ProcessInfo.processInfo.systemUptime
            if left <= 0 { return false }
            Thread.sleep(forTimeInterval: min(left, 0.2))
        }

        let buttons = sheets.descendants(matching: .button)
        let decline = buttons.matching(NSPredicate(format: "label == %@", "Not Now"))
        let save = buttons.matching(NSPredicate(format: "label IN %@", ["Save Password", "Save"]))
        func validate() throws {
            guard app.sheets.count == 1, app.alerts.count == 0, buttons.count == 2,
                  save.count == 1, decline.count == 1 else { throw Failure.changed }
        }
        try validate()
        let button = try ready(decline, "Not Now", buttonLabel: true, check)
        try validate()
        guard app.state == .runningForeground else { throw Failure.missing }
        try check()
        button.tap()
        while true {
            try check()
            let remaining = app.sheets.count
            guard app.state == .runningForeground else { throw Failure.missing }
            if remaining == 0 { return true }
            Thread.sleep(forTimeInterval: 0.2)
        }
    }

    // The explicit answer-alert command may look for system dialogs.
    // Never use a named button elsewhere on the screen as a fallback.
    @MainActor private func answerAlert(_ app: XCUIApplication, _ label: String, wait: TimeInterval? = nil,
                                       _ check: () throws -> Void) throws -> Bool {
        guard !label.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, label.utf16.count <= 64,
              !hasControl(label) else { throw Failure.invalid }
        let until = wait.map { ProcessInfo.processInfo.systemUptime + $0 }
        let hosts = [app, XCUIApplication(bundleIdentifier: "com.apple.springboard")]
        while true {
            for host in hosts {
                try check()
                let alerts = host.alerts
                let sheets = host.sheets
                let a = alerts.count, s = sheets.count
                if a + s == 0 { continue }
                guard a + s == 1 else { throw Failure.ambiguous }
                let dialog = a == 1 ? alerts.element : sheets.element
                let buttons = dialog.buttons.matching(NSPredicate(format: "label == %@", label))
                let count = buttons.count
                guard count == 1 else { throw count == 0 ? Failure.missing : Failure.ambiguous }
                let button = try ready(buttons, label, buttonLabel: true, check)
                try check()
                button.tap()
                while dialog.exists {
                    try check()
                    Thread.sleep(forTimeInterval: 0.1)
                }
                return true
            }
            try check()
            if let until {
                guard app.state == .runningForeground else { throw Failure.missing }
                let left = until - ProcessInfo.processInfo.systemUptime
                if left <= 0 { return false }
                Thread.sleep(forTimeInterval: min(left, 0.2))
            } else {
                Thread.sleep(forTimeInterval: 0.2)
            }
        }
    }

    @MainActor private func elements(_ app: XCUIApplication, _ check: () throws -> Void) throws -> [String] {
        guard let root = try? app.snapshot(), !root.frame.isEmpty else { throw Failure.changed }
        var stack: [XCUIElementSnapshot] = [root]
        var result = [String]()
        var remaining = 4096
        while let node = stack.popLast() {
            try check()
            remaining -= 1
            guard stack.count + node.children.count <= remaining else { throw Failure.unsupported }
            let frame = node.frame.integral
            let kind: String
            switch node.elementType {
            case .textField, .secureTextField, .textView, .searchField: continue
            case .keyboard: kind = "Keyboard"
            case .button: kind = "Button"
            case .image: kind = "Image"
            case .scrollView: kind = "ScrollView"
            case .staticText: kind = "StaticText"
            case .switch: kind = "Switch"
            default: kind = "Other"
            }
            if node.elementType != .keyboard { stack.append(contentsOf: node.children.reversed()) }
            if frame.isEmpty || !root.frame.intersects(frame) { continue }
            let coords = [frame.minX, frame.minY, frame.width, frame.height]
            guard coords.allSatisfy({ abs($0) < 1000000 }), result.count < 2560,
                  node.label.utf8.count <= 4096, node.identifier.utf8.count <= 256 else { throw Failure.unsupported }
            result += [kind, kind == "Keyboard" ? "" : node.identifier, kind == "Keyboard" ? "" : node.label]
            result += coords.map { String(Int($0)) }
            result += [String(node.isEnabled), String(kind == "ScrollView"), String(kind == "Button")]
        }
        guard app.state == .runningForeground else { throw Failure.changed }
        return result
    }

    // Evaluate both flags on one snapshot. A star leaves that flag unconstrained.
    @MainActor private func matchesState(_ item: XCUIElementSnapshot, _ flags: String, _ app: XCUIApplication) throws -> Bool {
        let bits = Array(flags.utf8)
        guard bits.count == 2, flags != "**", bits.allSatisfy({ [42, 48, 49].contains($0) }) else { throw Failure.invalid }
        guard app.state == .runningForeground else { throw Failure.changed }
        if bits[1] != 42 {
            guard item.elementType == .switch, let value = item.value as? String,
                  value == "0" || value == "1" else { throw Failure.unsupported }
            if (value == "1") != (bits[1] == 49) { return false }
        }
        return (bits[0] == 42 || item.isEnabled == (bits[0] == 49)) &&
            !item.frame.isEmpty && app.frame.intersects(item.frame)
    }

    @MainActor private func guardedTap(_ query: XCUIElementQuery, _ target: XCUIElement, _ flags: String,
                                       _ app: XCUIApplication, _ matches: (XCUIElementSnapshot) -> Bool,
                                       _ check: () throws -> Void) throws {
        try check()
        guard query.count == 1, target.isHittable, let item = try? target.snapshot(),
              matches(item), item.isEnabled, try matchesState(item, flags, app) else { throw Failure.changed }
        try check()
        target.tap()
    }

    @MainActor private func perform(_ op: String, _ args: [String], _ app: XCUIApplication,
                                    _ device: String, _ bundle: String, _ check: () throws -> Void,
                                    _ left: () -> TimeInterval) throws -> [String] {
        // XCTest delivers app state changes through this thread's run loop,
        // which does not run while the session waits for a request. Without
        // this, an app relaunched outside XCTest stays "not in front" and one
        // that exited stays in front, for as long as the caller polls.
        RunLoop.current.run(until: Date(timeIntervalSinceNow: 0.005))
        switch (op, args.count) {
        case ("hello", 0): return [device, bundle]
        case ("supports", 1): return [String(args[0] == "screen-digest")]
        case ("screen-digest", 0):
            // Keep the image inside XCTest. No attachments or screenshot paths.
            return try autoreleasepool {
                try check()
                let png = XCUIScreen.main.screenshot().pngRepresentation
                try check()
                guard validDisplayPNG(png) else { throw Failure.unsupported }
                let digest = SHA256.hash(data: png).map { String(format: "%02x", $0) }.joined()
                try check()
                return [digest]
            }
        case ("viewport", 0):
            // Never wait past the caller's deadline: a reply that comes after it
            // closes the session and hides whether the app reached the front.
            guard app.state == .runningForeground ||
                  app.wait(for: .runningForeground, timeout: max(0, min(15, left()))) else { throw Failure.missing }
            // An app is in the foreground before it has drawn: a Flutter debug
            // build reports an empty frame until its first one. The caller's
            // deadline bounds the wait.
            var size = app.frame.size
            while size.width < 1 || size.height < 1 {
                try check()
                guard left() > 0 else { throw Failure.expired }
                Thread.sleep(forTimeInterval: 0.25)
                size = app.frame.size
            }
            return [String(Int(size.width)), String(Int(size.height))]
        case ("browser-state", 0):
            let safari = XCUIApplication(bundleIdentifier: "com.apple.mobilesafari")
            if safari.state == .runningForeground { return ["browser"] }
            return [app.state == .runningForeground ? "app" : "other"]
        case ("safari-address", 0), ("focus-address", 0):
            let safari = XCUIApplication(bundleIdentifier: "com.apple.mobilesafari")
            guard safari.state == .runningForeground else { throw Failure.missing }
            let fields = safari.descendants(matching: .textField)
                .matching(NSPredicate(format: "identifier IN %@", ["URL", "TabBarItemTitle"]))
            let count = fields.count
            if count == 0 && op == "safari-address" { return [] }
            guard count == 1, let item = try? fields.element.snapshot(), item.elementType == .textField,
                  ["URL", "TabBarItemTitle"].contains(item.identifier) else { throw Failure.changed }
            if op == "safari-address" {
                guard let value = item.value as? String, value.utf8.count <= 4096 else { return [] }
                return [item.identifier, value]
            }
            if fields.element.isHittable {
                guard safari.state == .runningForeground else { throw Failure.changed }
                try check()
                fields.element.tap()
                return []
            }
            // A first-run tip can cover Safari's address bar on a fresh Simulator.
            // Permit one explicit tap at the stable bar, never a dialog button.
            let frame = item.frame
            let window = safari.frame
            guard window.contains(frame), frame.width >= 44, frame.height >= 12, frame.height <= 88,
                  frame.midY - window.minY < 180 || window.maxY - frame.midY < 180,
                  safari.alerts.count == 0, safari.sheets.count == 0 else { throw Failure.notHittable }
            Thread.sleep(forTimeInterval: 0.3)
            try check()
            guard fields.count == 1, let latest = try? fields.element.snapshot(),
                  latest.identifier == item.identifier, latest.frame == frame,
                  safari.frame == window, safari.state == .runningForeground else { throw Failure.changed }
            let point = safari.coordinate(withNormalizedOffset: .zero)
                .withOffset(CGVector(dx: frame.midX - window.minX, dy: frame.midY - window.minY))
            // The address bar can stay fixed underneath a newly presented dialog.
            guard safari.alerts.count == 0, safari.sheets.count == 0 else { throw Failure.notHittable }
            try check()
            point.tap()
            return []
        case ("activate", 0):
            try check()
            app.activate()
            guard app.state == .runningForeground else { throw Failure.missing }
            return []
        case ("terminate", 0): try check(); app.terminate(); return []
        case ("ping", 0): return []
        default: break
        }
        // An unavailable app cannot prove absence, even for a negative assertion.
        guard app.state == .runningForeground else { throw Failure.missing }
        switch (op, args.count) {
        case ("elements", 0): return try elements(app, check)
        case ("touch", 1), ("drag", 2):
            let size = app.frame.size
            let origin = app.coordinate(withNormalizedOffset: .zero)
            func point(_ raw: String) throws -> XCUICoordinate {
                let parts = raw.split(separator: ",", omittingEmptySubsequences: false)
                guard parts.count == 2, let x = Int(parts[0]), let y = Int(parts[1]),
                      x >= 0, y >= 0, CGFloat(x) < size.width, CGFloat(y) < size.height else { throw Failure.invalid }
                return origin.withOffset(CGVector(dx: x, dy: y))
            }
            let from = try point(args[0])
            let to = args.count == 2 ? try point(args[1]) : nil
            guard app.state == .runningForeground else { throw Failure.changed }
            try check()
            if let end = to { from.press(forDuration: 0.3, thenDragTo: end) }
            else { from.tap() }
            return []
        case ("button-matches-state", 2), ("text-matches-state", 2), ("button-tap-when", 2), ("text-tap-when", 2),
             ("button-count", 1), ("button-visible", 1), ("button-enabled", 1), ("button-tap", 1),
             ("text-count", 1), ("text-visible", 1), ("text-enabled", 1), ("text-tap", 1),
             ("contains-count", 1), ("contains-visible", 1), ("prefix-count", 1), ("prefix-visible", 1):
            let label = args[0]
            guard !label.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty, label.utf8.count <= 256,
                  !hasControl(label.replacingOccurrences(of: "\n", with: "")) else { throw Failure.invalid }
            let button = op.hasPrefix("button-"), partial = op.hasPrefix("contains-"), prefix = op.hasPrefix("prefix-")
            let query: XCUIElementQuery
            if button {
                query = app.buttons.matching(NSPredicate(format: "label == %@", label))
            } else {
                let fields = [XCUIElement.ElementType.textField, .secureTextField, .textView, .searchField].map { $0.rawValue }
                let predicate = NSPredicate(format: partial ? "label CONTAINS %@" : prefix ? "label BEGINSWITH %@" : "label == %@", label)
                query = app.descendants(matching: .any).matching(NSPredicate(format: "NOT (elementType IN %@)", fields))
                    .matching(predicate)
            }
            let count = query.count
            if count == 0, app.state != .runningForeground { throw Failure.missing }
            if op.hasSuffix("-count") { return [String(min(2, count))] }
            if op.hasSuffix("-visible"), count == 0 { return ["false"] }
            guard count == 1 else { throw count == 0 ? Failure.missing : Failure.ambiguous }
            if op.hasSuffix("-tap") || op.hasSuffix("-tap-when") {
                let target = try ready(query, label, buttonLabel: button, textLabel: !button, check)
                if op.hasSuffix("-tap-when") {
                    try guardedTap(query, target, args[1], app, { $0.label == label && (!button || $0.elementType == .button) }, check)
                } else {
                    try check()
                    target.tap()
                }
                return []
            }
            guard let item = try? query.element.snapshot(), !button || item.elementType == .button,
                  partial ? item.label.contains(label) : prefix ? item.label.hasPrefix(label) : item.label == label,
                  app.state == .runningForeground else { throw Failure.changed }
            if op.hasSuffix("-matches-state") { return [String(try matchesState(item, args[1], app))] }
            if op.hasSuffix("-enabled") { return [String(item.isEnabled)] }
            return [String(!item.frame.isEmpty && app.frame.intersects(item.frame))]
        case ("decline-save-password", 0): return [String(try declineSavePassword(app, check))]
        case ("decline-save-password", 1):
            return [String(try declineSavePassword(app, wait: alertWait(args[0]), check))]
        case ("answer-alert-if-shown", 2):
            return [String(try answerAlert(app, args[0], wait: alertWait(args[1]), check))]
        case ("answer-alert", 1):
            _ = try answerAlert(app, args[0], check)
            return []
        case ("keyboard-done", 0):
            let keys = app.keyboards.descendants(matching: .button)
                .matching(NSPredicate(format: "label IN %@", ["Done", "done", "Fertig"]))
            let count = keys.count
            if count == 0 { return ["false"] }
            guard count == 1, let item = try? keys.element.snapshot(),
                  ["Done", "done", "Fertig"].contains(item.label) else { throw Failure.ambiguous }
            guard keys.element.isHittable, app.state == .runningForeground else { throw Failure.notHittable }
            try check()
            keys.element.tap()
            return ["true"]
        case ("keyboard", 0): return [String(app.keyboards.count > 0)]
        case ("snapshot", 0):
            // Only the success bit leaves XCTest. Never export the tree or error text.
            return [String((try? app.snapshot()) != nil)]
        case ("matches-state", 2), ("tap-when", 2), ("fill-only", 1), ("fill-only-submit", 1), ("checked", 1), ("label", 1), ("count", 1), ("tap", 1), ("visible", 1), ("text", 1), ("enabled", 1), ("fill", 2), ("fill-submit", 2): break
        default: throw Failure.invalid
        }
        let only = op == "fill-only" || op == "fill-only-submit"
        let id = only ? "" : args[0]
        guard only || id.range(of: #"\A[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}\z"#, options: .regularExpression) != nil else { throw Failure.invalid }
        if op == "label" {
            let matches = app.descendants(matching: .any).matching(NSPredicate(format: "label == %@", id))
            return [String(matches.count > 0)]
        }
        // A named query also matches labels. Only the raw identifier is authoritative.
        let query: XCUIElementQuery
        if only {
            let fields = [XCUIElement.ElementType.textField, .secureTextField, .textView, .searchField].map { $0.rawValue }
            query = app.descendants(matching: .any).matching(NSPredicate(format: "elementType IN %@", fields))
        } else {
            query = app.descendants(matching: .any).matching(NSPredicate(format: "identifier == %@", id))
        }
        let count = query.count
        // A zero count can satisfy a hidden assertion without a visibility call.
        if count == 0, app.state != .runningForeground { throw Failure.missing }
        if op == "count" { return [String(min(2, count))] }
        if op == "visible", count == 0 { return ["false"] }
        guard count == 1 else { throw count == 0 ? Failure.missing : Failure.ambiguous }
        let element = query.element
        if op == "visible" {
            // Live property reads resolve the query again and can abort XCTest
            // if navigation removed the control. A throwing snapshot keeps the
            // session alive. Only a successful observation can establish absence.
            guard let item = try? element.snapshot(), item.identifier == id,
                  app.state == .runningForeground else { throw Failure.changed }
            return [String(!item.frame.isEmpty && app.frame.intersects(item.frame))]
        }
        guard let initial = try? element.snapshot(), only || initial.identifier == id else { throw Failure.changed }
        let fieldID = initial.identifier
        switch op {
        case "matches-state": return [String(try matchesState(initial, args[1], app))]
        case "tap-when":
            let target = try ready(query, id, check)
            try guardedTap(query, target, args[1], app, { $0.identifier == id }, check)
        case "tap":
            let button = try ready(query, id, check)
            try check()
            button.tap()
        case "checked":
            guard let state = initial.value as? String, state == "0" || state == "1" else { throw Failure.unsupported }
            return [String(state == "1")]
        case "fill", "fill-submit", "fill-only", "fill-only-submit":
            let value = args[only ? 0 : 1]
            let kind = initial.elementType
            guard kind == .textField || kind == .secureTextField || kind == .textView || kind == .searchField,
                  value.utf8.count <= 4096,
                  !hasControl(value) else { throw Failure.unsupported }
            if kind != .secureTextField, let hint = element.placeholderValue, !hint.isEmpty, value.isEmpty || value == hint {
                throw Failure.unsupported
            }
            let field = try ready(query, fieldID, check)
            guard field.elementType == kind else { throw Failure.changed }
            try check()
            field.tap()
            // Flutter replaces a password field with a secure one when it takes
            // the focus. Every later step resolves the identifier again, and
            // only one field under it, plain or secure, is typed into.
            try check()
            var expectedKind = kind
            func focusedField() throws -> (XCUIElement, XCUIElementSnapshot) {
                guard query.count == 1, let item = try? query.element.snapshot(), item.identifier == fieldID,
                      item.isEnabled, item.elementType == expectedKind ||
                        (expectedKind == .textField && item.elementType == .secureTextField)
                      else { throw Failure.changed }
                // A field once observed as secure must not turn plain.
                expectedKind = item.elementType
                try check()
                return (query.element, item)
            }
            // Command-A alone does not clear a field: some apps ignore it, and
            // the Simulator can lose Command and type the letter. Delete what
            // is still shown. A tap can leave the caret inside a long text;
            // what remains after it is shorter, so the next tap lands behind.
            // The text typed next must then be all the field shows.
            var (element, item) = try focusedField()
            if !(item.value as? String ?? "").isEmpty {
                element.typeKey("a", modifierFlags: .command)
                (element, item) = try focusedField()
                var deletes = 1
                while length(item) > 0 {
                    let left = length(item)
                    element.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: deletes))
                    do {
                        try waitUntil(check) {
                            (element, item) = try focusedField()
                            return length(item) < left
                        }
                    } catch Failure.changed {
                        // Nothing more to delete. It must still be the field to
                        // type into, and a password field must still be secure.
                        (element, item) = try focusedField()
                        break
                    }
                    if deletes > 1, length(item) > left - deletes, element.isHittable {
                        element.tap()
                        (element, item) = try focusedField()
                    }
                    deletes = min(64, length(item))
                }
            }
            if !value.isEmpty { element.typeText(value) }
            try waitUntil(check) {
                guard query.count == 1 else { throw Failure.changed }
                return try shows(query.element, fieldID, value)
            }
            // Only submit on explicit request. Return can navigate or submit
            // the form, so it must never be used just to hide a keyboard.
            if op == "fill-submit" || op == "fill-only-submit" {
                try focusedField().0.typeText("\n")
            }
        case "enabled": return [String(element.isEnabled)]
        case "text": return [try text(element, id)]
        default: throw Failure.invalid
        }
        return []
    }
}
