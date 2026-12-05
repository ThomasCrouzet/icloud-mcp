import Foundation
import XCTest
@testable import HelperCore
@testable import RemindersDomain

/// Rules added after the live EventKit run of 2026-12-04: serialized
/// writes, merged-save detection, caller-owned start, all-day start, and
/// null notes and url.
final class MutationTests: XCTestCase {
    private final class Outcomes: @unchecked Sendable {
        private let lock = NSLock()
        private var values: [String: Result<JSONValue, HelperError>] = [:]

        func set(_ key: String, _ value: Result<JSONValue, HelperError>) {
            lock.lock()
            values[key] = value
            lock.unlock()
        }

        func all() -> [String: Result<JSONValue, HelperError>] {
            lock.lock()
            defer { lock.unlock() }
            return values
        }
    }

    /// The write queue skips a request that the server abandoned.
    func testAbandonedWriteIsSkippedAtTheQueue() {
        let store = FakeStore()
        store.seed(reminder("R1", title: "old", lastModified: seededDate))
        let router = makeRouter(store)
        let requests: [(RequestOp, JSONObject)] = [
            (.create, object([("list_id", .string("L1")), ("title", .string("x"))])),
            (.update, object([("id", .string("R1")), ("if_last_modified", .string(seededToken)), ("title", .string("y"))])),
            (.delete, object([("id", .string("R1")), ("if_last_modified", .string(seededToken))])),
        ]
        for (op, args) in requests {
            do {
                _ = try router.handle(Request(token: testToken, op: op, args: args), abandoned: { true })
                XCTFail("\(op) ran after the server abandoned it")
            } catch let error as HelperError {
                XCTAssertEqual(error.code, .timeout, "\(op)")
                XCTAssertEqual(error.reason, ErrorReason.workTimeout, "\(op)")
            } catch {
                XCTFail("unexpected error \(error)")
            }
        }
        XCTAssertEqual(store.writes, 0)
        XCTAssertEqual(store.item("R1")?.title, "old")
        XCTAssertNotNil(try? router.handle(Request(token: testToken, op: .create, args: requests[0].1), abandoned: { false }))
        XCTAssertEqual(store.writes, 1)
    }

    func testSameHelperUpdatesAreSerialized() {
        let store = FakeStore()
        store.seed(reminder("R1", title: "old"))
        store.saveDelay = 0.2
        let router = makeRouter(store)
        let outcomes = Outcomes()
        DispatchQueue.concurrentPerform(iterations: 2) { index in
            let title = index == 0 ? "a" : "b"
            let request = Request(token: testToken, op: .update, args: object([
                ("id", .string("R1")), ("if_last_modified", .string(seededToken)), ("title", .string(title)),
            ]))
            do {
                outcomes.set(title, .success(try router.handle(request)))
            } catch let error as HelperError {
                outcomes.set(title, .failure(error))
            } catch {
                XCTFail("unexpected error \(error)")
            }
        }
        let results = outcomes.all()
        let winners = results.filter { if case .success = $0.value { return true } else { return false } }
        XCTAssertEqual(winners.count, 1)
        for (_, result) in results {
            if case .failure(let error) = result {
                XCTAssertEqual(error.code, .conflict)
                XCTAssertEqual(error.reason, ErrorReason.stale)
            }
        }
        XCTAssertEqual(store.writes, 1)
        XCTAssertEqual(store.item("R1")?.title, winners.first?.key)
    }

    func testMergedSaveFromAnotherProcessGivesConflict() {
        for fieldName in ["title", "notes"] {
            let store = FakeStore()
            store.seed(reminder("R1", title: "old", notes: "old notes"))
            store.externalWrite = { record in
                if fieldName == "title" { record.title = "other" } else { record.notes = "other" }
            }
            let router = makeRouter(store)
            let error = routerError(router, .update, object([
                ("id", .string("R1")), ("if_last_modified", .string(seededToken)), (fieldName, .string("mine")),
            ]))
            XCTAssertEqual(error?.code, .conflict, fieldName)
            XCTAssertEqual(error?.reason, ErrorReason.stale, fieldName)
            XCTAssertNotNil(error?.currentLastModified, fieldName)
            XCTAssertEqual(error?.currentLastModified, store.item("R1")?.lastModifiedToken, fieldName)
            XCTAssertTrue(error?.message.contains("stays as EventKit stored it") ?? false, fieldName)
            let stored = store.item("R1")
            XCTAssertEqual(fieldName == "title" ? stored?.title : stored?.notes, "mineother", fieldName)
        }
    }

    func testUnchangedSaveIsNotAConflict() throws {
        let store = FakeStore()
        store.seed(reminder("R1", title: "old", notes: "n"))
        let router = makeRouter(store)
        let result = try router.handle(Request(token: testToken, op: .update, args: object([
            ("id", .string("R1")), ("if_last_modified", .string(seededToken)),
            ("title", .string("new")), ("notes", .null), ("url", .string("https://example.com/a")),
        ])))
        XCTAssertEqual(field(result, "reminder", "title"), .string("new"))
        XCTAssertEqual(field(result, "reminder", "notes"), .null)
    }

    func testDueChangeKeepsTheCurrentStart() throws {
        let instant = Date(timeIntervalSince1970: 1_796_000_000)
        let start = ReminderDate.timed(Date(timeIntervalSince1970: 1_795_000_000), timeZoneName: "Europe/Paris")
        let cases: [(ReminderDate?, [(String, JSONValue)])] = [
            (nil, [("due_time_zone", .string("America/New_York"))]),
            (nil, [("due", .string("2026-12-11T10:00:00+01:00"))]),
            (nil, [("due", .string("2026-12-11"))]),
            (start, [("due", .string("2026-12-11T10:00:00+01:00"))]),
        ]
        for (current, args) in cases {
            let store = FakeStore()
            store.derivation = .dueSetter
            var seeded = reminder("R1", title: "a", due: .timed(instant, timeZoneName: "Europe/Paris"))
            seeded.start = current
            store.seed(seeded)
            let router = makeRouter(store)
            let result = try router.handle(Request(token: testToken, op: .update, args: object(
                [("id", .string("R1")), ("if_last_modified", .string(seededToken))] + args
            )))
            XCTAssertEqual(field(result, "reminder", "start"), current.map { .string($0.outputValue) } ?? .null, "\(args)")
            XCTAssertEqual(store.item("R1")?.start, current, "\(args)")
            // The start goes with the first save; no second save is needed.
            XCTAssertEqual(store.writes, 1, "\(args)")
        }
    }

    func testStartFilledOnSaveIsCleared() throws {
        let store = FakeStore()
        store.derivation = .save
        let router = makeRouter(store)
        let created = try router.handle(Request(token: testToken, op: .create, args: object([
            ("list_id", .string("L1")), ("title", .string("a")), ("due", .string("2026-12-10T09:30:00+01:00")),
        ])))
        XCTAssertEqual(field(created, "reminder", "start"), .null)
        XCTAssertNil(store.item("R1")?.start)

        let token = field(created, "reminder", "last_modified")?.stringValue ?? ""
        let updated = try router.handle(Request(token: testToken, op: .update, args: object([
            ("id", .string("R1")), ("if_last_modified", .string(token)), ("due", .string("2026-12-11")),
        ])))
        XCTAssertEqual(field(updated, "reminder", "start"), .null)
        XCTAssertEqual(field(updated, "reminder", "due"), .string("2026-12-11"))
        XCTAssertNil(store.item("R1")?.start)

        // A start the caller sets stays.
        let next = field(updated, "reminder", "last_modified")?.stringValue ?? ""
        let withStart = try router.handle(Request(token: testToken, op: .update, args: object([
            ("id", .string("R1")), ("if_last_modified", .string(next)), ("start", .string("2026-12-09")),
        ])))
        XCTAssertEqual(field(withStart, "reminder", "start"), .string("2026-12-09"))
    }

    func testAllDayDueGivesAllDayStart() {
        let paris = TimeZone(identifier: "Europe/Paris")!
        // EventKit adds an hour and a zone to an all-day start on save.
        var start = DateComponents(year: 2026, month: 12, day: 9, hour: 0, minute: 0, second: 0)
        start.timeZone = paris
        let due = DateComponents(year: 2026, month: 12, day: 11)
        let decoded = DateComponentsCodec.decode(due: due, start: start, floatingZone: paris)
        XCTAssertEqual(decoded.due, .allDay(year: 2026, month: 12, day: 11))
        XCTAssertEqual(decoded.start, .allDay(year: 2026, month: 12, day: 9))
        XCTAssertEqual(decoded.start?.outputValue, "2026-12-09")

        // A timed due keeps a timed start.
        var timedDue = DateComponents(year: 2026, month: 12, day: 11, hour: 9, minute: 0)
        timedDue.timeZone = paris
        let timed = DateComponentsCodec.decode(due: timedDue, start: start, floatingZone: paris)
        XCTAssertEqual(timed.start?.outputValue, "2026-12-08T23:00:00.000Z")

        // A start without an hour is all-day without a due.
        let dateOnly = DateComponentsCodec.decode(
            due: nil, start: DateComponents(year: 2026, month: 12, day: 9), floatingZone: paris
        )
        XCTAssertEqual(dateOnly.start, .allDay(year: 2026, month: 12, day: 9))
    }

    func testAllDayComponentsHaveNoHourAndNoZone() {
        let components = DateComponentsCodec.components(.allDay(year: 2026, month: 12, day: 9))
        XCTAssertNil(components.hour)
        XCTAssertNil(components.timeZone)
        XCTAssertEqual(DateComponentsCodec.value(components, allDay: false), .allDay(year: 2026, month: 12, day: 9))
    }

    func testAbsentNotesAndURLAreNull() throws {
        let store = FakeStore()
        let router = makeRouter(store)
        let created = try router.handle(Request(token: testToken, op: .create, args: object([
            ("list_id", .string("L1")), ("title", .string("a")),
            ("notes", .string("n")), ("url", .string("https://example.com")),
        ])))
        XCTAssertEqual(field(created, "reminder", "notes"), .string("n"))
        XCTAssertEqual(field(created, "reminder", "url"), .string("https://example.com"))
        let token = field(created, "reminder", "last_modified")?.stringValue ?? ""
        let cleared = try router.handle(Request(token: testToken, op: .update, args: object([
            ("id", .string("R1")), ("if_last_modified", .string(token)), ("notes", .null), ("url", .null),
        ])))
        XCTAssertEqual(field(cleared, "reminder", "notes"), .null)
        XCTAssertEqual(field(cleared, "reminder", "url"), .null)
        let encoded = JSONWriter.encode(cleared)
        XCTAssertTrue(encoded.contains("\"notes\":null,\"url\":null"), encoded)

        let plain = try router.handle(Request(token: testToken, op: .create, args: object([
            ("list_id", .string("L1")), ("title", .string("b")),
        ])))
        XCTAssertEqual(field(plain, "reminder", "notes"), .null)
        XCTAssertEqual(field(plain, "reminder", "url"), .null)
    }
}
