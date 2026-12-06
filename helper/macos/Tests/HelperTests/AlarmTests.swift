import Foundation
import XCTest
@testable import HelperCore
@testable import RemindersDomain

/// Alarms, location, and completion dates on the create and update
/// operations, and the values that a read returns.
final class AlarmTests: XCTestCase {
    private func created(_ store: FakeStore, _ args: JSONObject) throws -> JSONValue {
        try makeRouter(store, zone: "UTC").handle(
            Request(token: testToken, op: .create, args: args)
        )
    }

    private func updated(_ store: FakeStore, _ args: [String: JSONValue]) throws -> JSONValue {
        var merged = args
        merged["id"] = .string("R1")
        merged["if_last_modified"] = .string(seededToken)
        return try makeRouter(store, zone: "UTC").handle(
            Request(token: testToken, op: .update, args: JSONObject(merged.map { ($0.key, $0.value) }))
        )
    }

    func testTimedDueNotifiesAtDueByDefault() throws {
        let store = FakeStore()
        let result = try created(store, object([
            ("list_id", .string("L1")),
            ("title", .string("Call the dentist")),
            ("due", .string("2026-12-24T09:00:00Z")),
        ]))
        let alarms = field(result, "reminder", "alarms")?.arrayValue ?? []
        XCTAssertEqual(alarms.count, 1)
        XCTAssertEqual(field(alarms[0], "absolute"), .string("2026-12-24T09:00:00.000Z"))
        XCTAssertEqual(store.item("R1")?.alarms, [.absolute(Date(timeIntervalSince1970: 1_798_102_800))])
    }

    func testAllDayDueAddsNoAlarm() throws {
        let store = FakeStore()
        let result = try created(store, object([
            ("list_id", .string("L1")),
            ("title", .string("Pay rent")),
            ("due", .string("2026-12-24")),
        ]))
        XCTAssertEqual(field(result, "reminder", "alarms"), .array([]))
    }

    func testNotifyAtDueFalseAddsNoAlarm() throws {
        let store = FakeStore()
        let result = try created(store, object([
            ("list_id", .string("L1")),
            ("title", .string("Call the dentist")),
            ("due", .string("2026-12-24T09:00:00Z")),
            ("notify_at_due", .bool(false)),
        ]))
        XCTAssertEqual(field(result, "reminder", "alarms"), .array([]))
    }

    func testNotifyAtDueNeedsATimedDue() {
        let store = FakeStore()
        let error = routerError(makeRouter(store), .create, object([
            ("list_id", .string("L1")),
            ("title", .string("Pay rent")),
            ("due", .string("2026-12-24")),
            ("notify_at_due", .bool(true)),
        ]))
        XCTAssertEqual(error?.code, .validation)
        XCTAssertEqual(error?.reason, ErrorReason.invalidField)
        XCTAssertEqual(store.writes, 0)
    }

    func testEveryAlarmFormRoundTrips() throws {
        let store = FakeStore()
        let result = try created(store, object([
            ("list_id", .string("L1")),
            ("title", .string("Go shopping")),
            ("due", .string("2026-12-24T09:00:00Z")),
            ("notify_at_due", .bool(false)),
            ("alarms", .array([
                .object(object([("absolute", .string("2026-12-23T18:00:00Z"))])),
                .object(object([("relative_seconds", .number(-600))])),
                .object(object([
                    ("proximity", .string("enter")),
                    ("location", .object(object([
                        ("title", .string("Shop")),
                        ("latitude", .number(45.764043)),
                        ("longitude", .number(4.835659)),
                        ("radius_m", .number(150)),
                    ]))),
                ])),
            ])),
        ]))
        let alarms = field(result, "reminder", "alarms")?.arrayValue ?? []
        XCTAssertEqual(alarms.count, 3)
        XCTAssertEqual(field(alarms[0], "absolute"), .string("2026-12-23T18:00:00.000Z"))
        XCTAssertEqual(field(alarms[1], "relative_seconds"), .number(-600))
        XCTAssertEqual(field(alarms[2], "proximity"), .string("enter"))
        XCTAssertEqual(field(alarms[2], "location", "title"), .string("Shop"))
        XCTAssertEqual(field(alarms[2], "location", "latitude"), .number(45.764043))
        XCTAssertEqual(field(alarms[2], "location", "longitude"), .number(4.835659))
        XCTAssertEqual(field(alarms[2], "location", "radius_m"), .number(150))
    }

    func testAlarmListIsBounded() {
        let store = FakeStore()
        let alarms = (0..<6).map { index in
            JSONValue.object(object([("relative_seconds", .number(Double(-60 * (index + 1))))]))
        }
        let error = routerError(makeRouter(store), .create, object([
            ("list_id", .string("L1")),
            ("title", .string("Too many")),
            ("alarms", .array(alarms)),
        ]))
        XCTAssertEqual(error?.code, .validation)
        XCTAssertEqual(error?.reason, ErrorReason.fieldTooLarge)
        XCTAssertEqual(store.writes, 0)
    }

    func testInvalidAlarmFields() {
        let cases: [(String, String, JSONValue)] = [
            ("two forms", ErrorReason.invalidField, .object(object([
                ("absolute", .string("2026-12-23T18:00:00Z")),
                ("relative_seconds", .number(-60)),
            ]))),
            ("no form", ErrorReason.invalidField, .object(object([("location", .null)]))),
            ("absolute without offset", ErrorReason.invalidField, .object(object([
                ("absolute", .string("2026-12-23")),
            ]))),
            ("relative out of range", ErrorReason.invalidField, .object(object([
                ("relative_seconds", .number(31_536_001)),
            ]))),
            ("relative fractional", ErrorReason.invalidField, .object(object([
                ("relative_seconds", .number(-0.5)),
            ]))),
            ("unknown proximity", ErrorReason.invalidField, .object(object([
                ("proximity", .string("sideways")),
            ]))),
            ("proximity without location", ErrorReason.missingField, .object(object([
                ("proximity", .string("enter")),
            ]))),
            ("unknown key", ErrorReason.unknownField, .object(object([
                ("relative_seconds", .number(-60)),
                ("sound", .string("ping")),
            ]))),
            ("latitude out of range", ErrorReason.invalidField, .object(object([
                ("proximity", .string("enter")),
                ("location", .object(object([
                    ("title", .string("Shop")),
                    ("latitude", .number(91)),
                    ("longitude", .number(4.8)),
                ]))),
            ]))),
            ("longitude out of range", ErrorReason.invalidField, .object(object([
                ("proximity", .string("enter")),
                ("location", .object(object([
                    ("title", .string("Shop")),
                    ("latitude", .number(45)),
                    ("longitude", .number(-181)),
                ]))),
            ]))),
            ("radius out of range", ErrorReason.invalidField, .object(object([
                ("proximity", .string("enter")),
                ("location", .object(object([
                    ("title", .string("Shop")),
                    ("latitude", .number(45)),
                    ("longitude", .number(4.8)),
                    ("radius_m", .number(10_001)),
                ]))),
            ]))),
            ("blank location title", ErrorReason.invalidField, .object(object([
                ("proximity", .string("enter")),
                ("location", .object(object([
                    ("title", .string("  ")),
                    ("latitude", .number(45)),
                    ("longitude", .number(4.8)),
                ]))),
            ]))),
            ("location on an absolute alarm", ErrorReason.invalidField, .object(object([
                ("absolute", .string("2026-12-23T18:00:00Z")),
                ("location", .object(object([
                    ("title", .string("Shop")),
                    ("latitude", .number(45)),
                    ("longitude", .number(4.8)),
                ]))),
            ]))),
        ]
        for (name, reason, alarm) in cases {
            let store = FakeStore()
            let error = routerError(makeRouter(store), .create, object([
                ("list_id", .string("L1")),
                ("title", .string("x")),
                ("alarms", .array([alarm])),
            ]))
            XCTAssertEqual(error?.code, .validation, name)
            XCTAssertEqual(error?.reason, reason, name)
            XCTAssertEqual(store.writes, 0, name)
        }
    }

    func testNotifyAtDueCannotBeCombinedWithAlarms() {
        let store = FakeStore()
        let error = routerError(makeRouter(store), .create, object([
            ("list_id", .string("L1")),
            ("title", .string("x")),
            ("due", .string("2026-12-24T09:00:00Z")),
            ("notify_at_due", .bool(true)),
            ("alarms", .array([])),
        ]))
        XCTAssertEqual(error?.reason, ErrorReason.invalidField)
    }

    func testUpdateAddsTheDueAlarmOnce() throws {
        let store = FakeStore()
        store.seed(reminder("R1", title: "Call", due: .timed(
            Date(timeIntervalSince1970: 1_798_102_800),
            timeZoneName: "UTC"
        )))
        let first = try updated(store, ["notify_at_due": .bool(true)])
        XCTAssertEqual(field(first, "reminder", "alarms")?.arrayValue?.count, 1)

        let current = try XCTUnwrap(store.item("R1")?.lastModifiedToken)
        let second = try makeRouter(store, zone: "UTC").handle(
            Request(token: testToken, op: .update, args: object([
                ("id", .string("R1")),
                ("if_last_modified", .string(current)),
                ("notify_at_due", .bool(true)),
            ]))
        )
        XCTAssertEqual(field(second, "reminder", "alarms")?.arrayValue?.count, 1)
    }

    func testUpdateKeepsOtherAlarmsWhenNotifyingAtDue() throws {
        let store = FakeStore()
        var seeded = reminder("R1", title: "Call", due: .timed(
            Date(timeIntervalSince1970: 1_798_102_800),
            timeZoneName: "UTC"
        ))
        seeded.alarms = [.relative(seconds: -600)]
        store.seed(seeded)
        let result = try updated(store, ["notify_at_due": .bool(true)])
        let alarms = field(result, "reminder", "alarms")?.arrayValue ?? []
        XCTAssertEqual(alarms.count, 2)
        XCTAssertEqual(field(alarms[0], "relative_seconds"), .number(-600))
        XCTAssertEqual(field(alarms[1], "absolute"), .string("2026-12-24T09:00:00.000Z"))
    }

    func testUpdateNotifiesAtTheNewDue() throws {
        let store = FakeStore()
        store.seed(reminder("R1", title: "Call"))
        let result = try updated(store, [
            "due": .string("2026-12-24T09:00:00Z"),
            "notify_at_due": .bool(true),
        ])
        let alarms = field(result, "reminder", "alarms")?.arrayValue ?? []
        XCTAssertEqual(alarms.count, 1)
        XCTAssertEqual(field(alarms[0], "absolute"), .string("2026-12-24T09:00:00.000Z"))
    }

    func testUpdateClearsAlarmsWithNull() throws {
        let store = FakeStore()
        var seeded = reminder("R1", title: "Call")
        seeded.alarms = [.relative(seconds: -600)]
        store.seed(seeded)
        let result = try updated(store, ["alarms": .null])
        XCTAssertEqual(field(result, "reminder", "alarms"), .array([]))
    }

    func testUpdateWithoutAlarmFieldsKeepsThem() throws {
        let store = FakeStore()
        var seeded = reminder("R1", title: "Call", due: .timed(
            Date(timeIntervalSince1970: 1_798_102_800),
            timeZoneName: "UTC"
        ))
        seeded.alarms = [.relative(seconds: -600)]
        store.seed(seeded)
        let result = try updated(store, ["title": .string("Call back")])
        XCTAssertEqual(field(result, "reminder", "alarms")?.arrayValue?.count, 1)
    }

    func testLocationAndCompletionDateRoundTrip() throws {
        let store = FakeStore()
        let result = try created(store, object([
            ("list_id", .string("L1")),
            ("title", .string("File the report")),
            ("location", .string("Office")),
            ("completion_date", .string("2026-12-04T20:54:06Z")),
        ]))
        XCTAssertEqual(field(result, "reminder", "location"), .string("Office"))
        XCTAssertEqual(field(result, "reminder", "completion_date"), .string("2026-12-04T20:54:06.000Z"))
        XCTAssertEqual(field(result, "reminder", "completed"), .bool(true))
    }

    func testCompletingClearsTheCompletionDate() throws {
        let store = FakeStore()
        store.seed(reminder("R1", title: "File the report", completed: true))
        let result = try updated(store, ["completed": .bool(false)])
        XCTAssertEqual(field(result, "reminder", "completion_date"), .null)
        XCTAssertEqual(field(result, "reminder", "completed"), .bool(false))
    }

    func testCompletionDateContradictsCompletedFalse() {
        let store = FakeStore()
        let error = routerError(makeRouter(store), .create, object([
            ("list_id", .string("L1")),
            ("title", .string("x")),
            ("completed", .bool(false)),
            ("completion_date", .string("2026-12-04T20:54:06Z")),
        ]))
        XCTAssertEqual(error?.reason, ErrorReason.invalidField)
        XCTAssertEqual(store.writes, 0)
    }

    func testCompletionDateNeedsAnOffset() {
        let store = FakeStore()
        let error = routerError(makeRouter(store), .create, object([
            ("list_id", .string("L1")),
            ("title", .string("x")),
            ("completion_date", .string("2026-12-04")),
        ]))
        XCTAssertEqual(error?.reason, ErrorReason.invalidField)
    }

    func testLocationIsBounded() {
        let store = FakeStore()
        let long = String(repeating: "x", count: Limits.maxLocationBytes + 1)
        let error = routerError(makeRouter(store), .create, object([
            ("list_id", .string("L1")),
            ("title", .string("x")),
            ("location", .string(long)),
        ]))
        XCTAssertEqual(error?.code, .validation)
        XCTAssertEqual(error?.reason, ErrorReason.fieldTooLarge)
    }

    func testUpdateClearsLocationWithNull() throws {
        let store = FakeStore()
        var seeded = reminder("R1", title: "Call")
        seeded.location = "Office"
        store.seed(seeded)
        let result = try updated(store, ["location": .null])
        XCTAssertEqual(field(result, "reminder", "location"), .null)
    }
}
