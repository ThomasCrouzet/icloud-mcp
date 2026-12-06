import Foundation
import XCTest
@testable import HelperCore
@testable import RemindersDomain

/// Recurrence rules on create and update, and the values that a read returns.
final class RecurrenceTests: XCTestCase {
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

    func testDailyRuleWithCountRoundTrips() throws {
        let store = FakeStore()
        let result = try created(store, object([
            ("list_id", .string("L1")),
            ("title", .string("Water the plants")),
            ("recurrence", .object(object([
                ("frequency", .string("daily")),
                ("interval", .number(2)),
                ("end", .object(object([("count", .number(5))]))),
            ]))),
        ]))
        let recurrence = try XCTUnwrap(field(result, "reminder", "recurrence"))
        XCTAssertEqual(field(recurrence, "frequency"), .string("daily"))
        XCTAssertEqual(field(recurrence, "interval"), .number(2))
        XCTAssertEqual(field(recurrence, "end", "count"), .number(5))
    }

    func testWeeklyRuleKeepsItsWeekdays() throws {
        let store = FakeStore()
        let result = try created(store, object([
            ("list_id", .string("L1")),
            ("title", .string("Bin day")),
            ("recurrence", .object(object([
                ("frequency", .string("weekly")),
                ("days_of_week", .array([.string("MO"), .string("TH")])),
            ]))),
        ]))
        XCTAssertEqual(store.item("R1")?.recurrence?.daysOfWeek, ["MO", "TH"])
        XCTAssertEqual(field(result, "reminder", "recurrence", "interval"), .number(1))
        XCTAssertEqual(field(result, "reminder", "recurrence", "end"), .null)
    }

    func testMonthlyRuleWithDaysOfMonth() throws {
        let store = FakeStore()
        _ = try created(store, object([
            ("list_id", .string("L1")),
            ("title", .string("Pay the rent")),
            ("recurrence", .object(object([
                ("frequency", .string("monthly")),
                ("days_of_month", .array([.number(1), .number(15)])),
            ]))),
        ]))
        let rule = store.item("R1")?.recurrence
        XCTAssertEqual(rule?.daysOfMonth, [1, 15])
        XCTAssertEqual(rule?.frequency, .monthly)
    }

    func testYearlyRuleWithMonths() throws {
        let store = FakeStore()
        _ = try created(store, object([
            ("list_id", .string("L1")),
            ("title", .string("Change the filter")),
            ("recurrence", .object(object([
                ("frequency", .string("yearly")),
                ("months_of_year", .array([.number(3), .number(9)])),
            ]))),
        ]))
        XCTAssertEqual(store.item("R1")?.recurrence?.monthsOfYear, [3, 9])
    }

    func testSetPositionsGiveTheLastFriday() throws {
        let store = FakeStore()
        let result = try created(store, object([
            ("list_id", .string("L1")),
            ("title", .string("Team lunch")),
            ("recurrence", .object(object([
                ("frequency", .string("monthly")),
                ("days_of_week", .array([.string("FR")])),
                ("set_positions", .array([.number(-1)])),
            ]))),
        ]))
        let recurrence = try XCTUnwrap(field(result, "reminder", "recurrence"))
        XCTAssertEqual(field(recurrence, "days_of_week")?.arrayValue ?? [], [.string("FR")])
        XCTAssertEqual(field(recurrence, "set_positions")?.arrayValue ?? [], [.number(-1)])
    }

    func testUntilEndRoundTrips() throws {
        let store = FakeStore()
        let result = try created(store, object([
            ("list_id", .string("L1")),
            ("title", .string("Weekly report")),
            ("recurrence", .object(object([
                ("frequency", .string("weekly")),
                ("end", .object(object([("until", .string("2027-01-31T09:00:00Z"))]))),
            ]))),
        ]))
        XCTAssertEqual(
            field(result, "reminder", "recurrence", "end", "until"),
            .string("2027-01-31T09:00:00.000Z")
        )
    }

    func testRecurrenceIsReplacedOnUpdate() throws {
        let store = FakeStore()
        var seeded = reminder("R1", title: "Water the plants")
        seeded.recurrence = RecurrenceRecord(frequency: .daily, interval: 3)
        store.seed(seeded)
        let result = try updated(store, [
            "recurrence": .object(object([
                ("frequency", .string("yearly")),
                ("interval", .number(1)),
            ])),
        ])
        XCTAssertEqual(field(result, "reminder", "recurrence", "frequency"), .string("yearly"))
        XCTAssertEqual(store.item("R1")?.recurrence?.interval, 1)
    }

    func testRecurrenceIsClearedWithNull() throws {
        let store = FakeStore()
        var seeded = reminder("R1", title: "Water the plants")
        seeded.recurrence = RecurrenceRecord(frequency: .daily)
        store.seed(seeded)
        let result = try updated(store, ["recurrence": .null])
        XCTAssertEqual(field(result, "reminder", "recurrence"), .null)
        XCTAssertNil(store.item("R1")?.recurrence)
    }

    func testInvalidRecurrenceFields() {
        let cases: [(String, String, JSONObject)] = [
            ("frequency missing", ErrorReason.invalidField, object([])),
            ("hourly", ErrorReason.invalidField, object([("frequency", .string("hourly"))])),
            ("interval zero", ErrorReason.invalidField, object([
                ("frequency", .string("daily")), ("interval", .number(0)),
            ])),
            ("interval too large", ErrorReason.invalidField, object([
                ("frequency", .string("daily")), ("interval", .number(1_000)),
            ])),
            ("unknown weekday", ErrorReason.invalidField, object([
                ("frequency", .string("weekly")), ("days_of_week", .array([.string("XX")])),
            ])),
            ("weekday repeated", ErrorReason.invalidField, object([
                ("frequency", .string("weekly")),
                ("days_of_week", .array([.string("MO"), .string("MO")])),
            ])),
            ("set positions without weekdays", ErrorReason.invalidField, object([
                ("frequency", .string("monthly")), ("set_positions", .array([.number(-1)])),
            ])),
            ("set positions length", ErrorReason.invalidField, object([
                ("frequency", .string("monthly")),
                ("days_of_week", .array([.string("MO"), .string("TU")])),
                ("set_positions", .array([.number(-1)])),
            ])),
            ("set position zero", ErrorReason.invalidField, object([
                ("frequency", .string("monthly")),
                ("days_of_week", .array([.string("MO")])),
                ("set_positions", .array([.number(0)])),
            ])),
            ("day of month", ErrorReason.invalidField, object([
                ("frequency", .string("monthly")), ("days_of_month", .array([.number(32)])),
            ])),
            ("month of year", ErrorReason.invalidField, object([
                ("frequency", .string("yearly")), ("months_of_year", .array([.number(13)])),
            ])),
            ("week of year", ErrorReason.invalidField, object([
                ("frequency", .string("yearly")), ("weeks_of_year", .array([.number(54)])),
            ])),
            ("day of year", ErrorReason.invalidField, object([
                ("frequency", .string("yearly")), ("days_of_year", .array([.number(367)])),
            ])),
            ("end with both", ErrorReason.invalidField, object([
                ("frequency", .string("daily")),
                ("end", .object(object([
                    ("count", .number(2)), ("until", .string("2027-01-31T09:00:00Z")),
                ]))),
            ])),
            ("end empty", ErrorReason.invalidField, object([
                ("frequency", .string("daily")), ("end", .object(object([]))),
            ])),
            ("end count zero", ErrorReason.invalidField, object([
                ("frequency", .string("daily")),
                ("end", .object(object([("count", .number(0))]))),
            ])),
            ("end until without offset", ErrorReason.invalidField, object([
                ("frequency", .string("daily")),
                ("end", .object(object([("until", .string("2027-01-31"))]))),
            ])),
            ("unknown key", ErrorReason.unknownField, object([
                ("frequency", .string("daily")), ("by_weekday", .array([.string("MO")])),
            ])),
        ]
        for (name, reason, recurrence) in cases {
            let store = FakeStore()
            let error = routerError(makeRouter(store), .create, object([
                ("list_id", .string("L1")),
                ("title", .string("x")),
                ("recurrence", .object(recurrence)),
            ]))
            XCTAssertEqual(error?.code, .validation, name)
            XCTAssertEqual(error?.reason, reason, name)
            XCTAssertEqual(store.writes, 0, name)
        }
    }

    func testRecurrenceMustBeAnObject() {
        let store = FakeStore()
        let error = routerError(makeRouter(store), .create, object([
            ("list_id", .string("L1")),
            ("title", .string("x")),
            ("recurrence", .string("daily")),
        ]))
        XCTAssertEqual(error?.reason, ErrorReason.invalidField)
    }
}
