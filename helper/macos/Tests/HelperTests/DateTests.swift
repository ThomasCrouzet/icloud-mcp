import Foundation
import XCTest
@testable import DomainSupport
@testable import DriveDomain
@testable import HelperCore
@testable import RemindersDomain

final class DateTests: XCTestCase {
    func testDriveTimestampAcceptsEveryMillisecond() {
        // A Date holds binary seconds: formatting a parsed 57.255 can give
        // 57.254. The check must accept every value the helper writes.
        for millisecond in 0..<1000 {
            let value = String(format: "2026-12-06T05:42:57.%03dZ", millisecond)
            XCTAssertTrue(TimestampText.isExact(value), value)
        }
        for bad in ["2026-12-06T05:42:57Z", "2026-12-06T05:42:57.255+00:00", "2026-12-06 05:42:57.255Z",
                    "2026-13-06T05:42:57.255Z", "2026-12-06T05:42:57.2550Z", "x026-12-06T05:42:57.255Z"] {
            XCTAssertFalse(TimestampText.isExact(bad), bad)
        }
    }

    func testDriveModifiedKeepsNanoseconds() {
        XCTAssertEqual(DriveModified(seconds: 1_900_000_000, nanoseconds: 100_100_123).text, "2030-03-17T17:46:40.100100123Z")
        XCTAssertEqual(DriveModified(seconds: 0, nanoseconds: 5).text, "1970-01-01T00:00:00.000000005Z")
        XCTAssertNotEqual(
            DriveModified(seconds: 1_900_000_000, nanoseconds: 100_100_000).text,
            DriveModified(seconds: 1_900_000_000, nanoseconds: 100_400_000).text
        )
        for value in ["2030-03-17T17:46:40.100100123Z", "2030-03-17T17:46:40.100Z"] {
            XCTAssertTrue(DriveModified.isExact(value), value)
        }
        for bad in ["2030-03-17T17:46:40.10010012Z", "2030-03-17T17:46:40.1001001234Z", "2030-13-17T17:46:40.100100123Z",
                    "2030-03-17T17:46:40.10010012xZ", "2030-03-17T17:46:40,100100123Z", "2030-03-17 17:46:40.100100123Z"] {
            XCTAssertFalse(DriveModified.isExact(bad), bad)
        }
    }

    func testDriveAccessRequestGetsTheInteractiveBudget() {
        let domain = DriveDomain(
            store: FakeDriveStore(),
            context: DomainContext(helperVersion: "test", macOSVersion: "14.0.0", allowRequestAccess: true)
        )
        XCTAssertTrue(domain.isInteractive(.requestAccess))
        XCTAssertFalse(domain.isInteractive(.listItems))
    }

    func testTimestampHasExactMilliseconds() {
        XCTAssertEqual(DateText.formatTimestamp(Date(timeIntervalSince1970: 0)), "1970-01-01T00:00:00.000Z")
        let date = DateText.parseTimestamp("2026-12-04T20:54:06.389Z")!
        XCTAssertEqual(DateText.formatTimestamp(date), "2026-12-04T20:54:06.389Z")
        // Truncate, never round up into the next second.
        XCTAssertEqual(DateText.formatTimestamp(Date(timeIntervalSince1970: 1.9999)), "1970-01-01T00:00:01.999Z")
    }

    func testTimestampRoundTripKeepsEveryMillisecond() {
        var seconds = 1_796_000_000.0
        for step in 0..<2000 {
            seconds += 0.001 * Double(step % 7 + 1)
            let text = DateText.formatTimestamp(Date(timeIntervalSince1970: seconds))
            guard let parsed = DateText.parseTimestamp(text) else {
                return XCTFail("cannot parse \(text)")
            }
            XCTAssertEqual(DateText.formatTimestamp(parsed), text)
        }
    }

    func testOffsetConvertsToUTC() {
        let date = DateText.parseTimestamp("2026-12-05T10:30:00+01:00")!
        XCTAssertEqual(DateText.formatTimestamp(date), "2026-12-05T09:30:00.000Z")
        let negative = DateText.parseTimestamp("2026-12-05T10:30:00.5-05:30")!
        XCTAssertEqual(DateText.formatTimestamp(negative), "2026-12-05T16:00:00.500Z")
    }

    func testRejectsMalformedValues() {
        for bad in [
            "2026-12-05T10:30:00", "2026-12-05 10:30:00Z", "2026-13-01T00:00:00Z",
            "2026-02-30T00:00:00Z", "2026-12-05T24:00:00Z", "2026-12-05T10:30:00.Z",
            "2026-12-05T10:30:00+0100", "2026-12-05T10:30:00Zjunk", "26-12-05T10:30:00Z", "",
        ] {
            XCTAssertNil(DateText.parseValue(bad), bad)
        }
        XCTAssertNil(DateText.parseDay("2026-02-29"))
        XCTAssertNotNil(DateText.parseDay("2028-02-29"))
        XCTAssertNil(DateText.parseDay("2026-1-01"))
    }

    func testAllDayValueStaysFloating() throws {
        let store = FakeStore()
        let router = makeRouter(store)
        let result = try router.handle(Request(token: testToken, op: .create, args: object([
            ("list_id", .string("L1")), ("title", .string("all day")), ("due", .string("2026-12-24")),
        ])))
        XCTAssertEqual(field(result, "reminder", "due"), .string("2026-12-24"))
        XCTAssertEqual(field(result, "reminder", "due_time_zone"), .string(""))
        XCTAssertEqual(store.item("R1")?.due, .allDay(year: 2026, month: 12, day: 24))

        let error = routerError(router, .create, object([
            ("list_id", .string("L1")), ("title", .string("x")),
            ("due", .string("2026-12-24")), ("due_time_zone", .string("Europe/Paris")),
        ]))
        XCTAssertEqual(error?.code, .validation)
    }

    func testTimedValueWithZoneRoundTrip() throws {
        let store = FakeStore()
        let router = makeRouter(store, zone: "UTC")
        let result = try router.handle(Request(token: testToken, op: .create, args: object([
            ("list_id", .string("L1")), ("title", .string("call")),
            ("due", .string("2026-07-01T09:15:00+02:00")), ("due_time_zone", .string("Europe/Paris")),
        ])))
        XCTAssertEqual(field(result, "reminder", "due"), .string("2026-07-01T07:15:00.000Z"))
        XCTAssertEqual(field(result, "reminder", "due_time_zone"), .string("Europe/Paris"))

        // The output value parses back to the same instant.
        let output = field(result, "reminder", "due")!.stringValue!
        XCTAssertEqual(DateText.parseValue(output), .timed(DateText.parseTimestamp("2026-07-01T09:15:00+02:00")!, timeZoneName: ""))
    }

    func testTimedValueWithoutZoneUsesDefaultZone() throws {
        let router = makeRouter(FakeStore(), zone: "America/New_York")
        let result = try router.handle(Request(token: testToken, op: .create, args: object([
            ("list_id", .string("L1")), ("title", .string("call")), ("start", .string("2026-07-01T09:15:00Z")),
            ("due", .string("2026-07-01T10:15:00Z")),
        ])))
        XCTAssertEqual(field(result, "reminder", "due_time_zone"), .string("America/New_York"))
        XCTAssertEqual(field(result, "reminder", "start"), .string("2026-07-01T09:15:00.000Z"))
    }

    func testUnknownZoneIsRejected() {
        let router = makeRouter(FakeStore())
        let error = routerError(router, .create, object([
            ("list_id", .string("L1")), ("title", .string("x")),
            ("due", .string("2026-07-01T09:15:00Z")), ("due_time_zone", .string("Mars/Olympus")),
        ]))
        XCTAssertEqual(error?.code, .validation)
    }

    func testUpdateZoneOnlyKeepsInstant() throws {
        let store = FakeStore()
        let instant = DateText.parseTimestamp("2026-07-01T07:15:00Z")!
        store.seed(reminder("R1", title: "a", due: .timed(instant, timeZoneName: "Europe/Paris")))
        let router = makeRouter(store)
        let result = try router.handle(Request(token: testToken, op: .update, args: object([
            ("id", .string("R1")), ("if_last_modified", .string(seededToken)),
            ("due_time_zone", .string("Asia/Tokyo")),
        ])))
        XCTAssertEqual(field(result, "reminder", "due"), .string("2026-07-01T07:15:00.000Z"))
        XCTAssertEqual(field(result, "reminder", "due_time_zone"), .string("Asia/Tokyo"))
    }

    func testUpdateDueAndZoneTogether() throws {
        let store = FakeStore()
        store.seed(reminder("R1", title: "a"))
        let router = makeRouter(store, zone: "UTC")
        let result = try router.handle(Request(token: testToken, op: .update, args: object([
            ("id", .string("R1")), ("if_last_modified", .string(seededToken)),
            ("due", .string("2026-07-01T09:00:00+09:00")), ("due_time_zone", .string("Asia/Tokyo")),
        ])))
        XCTAssertEqual(field(result, "reminder", "due"), .string("2026-07-01T00:00:00.000Z"))
        XCTAssertEqual(field(result, "reminder", "due_time_zone"), .string("Asia/Tokyo"))
    }

    func testUpdateNullClearsDue() throws {
        let store = FakeStore()
        store.seed(reminder("R1", title: "a", due: .allDay(year: 2026, month: 1, day: 2)))
        let router = makeRouter(store)
        let result = try router.handle(Request(token: testToken, op: .update, args: object([
            ("id", .string("R1")), ("if_last_modified", .string(seededToken)),
            ("due", .null), ("notes", .null), ("url", .null),
        ])))
        XCTAssertEqual(field(result, "reminder", "due"), .null)
        XCTAssertEqual(field(result, "reminder", "due_time_zone"), .string(""))
    }

    func testZoneWithoutTimedDueIsRejected() {
        let store = FakeStore()
        store.seed(reminder("R1", title: "a", due: .allDay(year: 2026, month: 1, day: 2)))
        let router = makeRouter(store)
        let error = routerError(router, .update, object([
            ("id", .string("R1")), ("if_last_modified", .string(seededToken)),
            ("due_time_zone", .string("Asia/Tokyo")),
        ]))
        XCTAssertEqual(error?.code, .validation)
        XCTAssertEqual(store.writes, 0)
    }

    func testDueRangeRules() {
        let router = makeRouter(FakeStore())
        let cases: [[(String, JSONValue)]] = [
            [("due_from", .string("2026-01-01T00:00:00Z"))],
            [("due_to", .string("2026-01-01T00:00:00Z"))],
            [("due_from", .string("2026-01-01T00:00:00Z")), ("due_to", .string("2027-01-03T00:00:00Z"))],
            [("due_from", .string("2026-02-01T00:00:00Z")), ("due_to", .string("2026-01-01T00:00:00Z"))],
            [("due_from", .string("2026-01-01")), ("due_to", .string("2026-01-02"))],
        ]
        for args in cases {
            XCTAssertEqual(routerError(router, .search, object(args))?.code, .validation, "\(args)")
        }
        XCTAssertNoThrow(try router.handle(Request(token: testToken, op: .search, args: object([
            ("due_from", .string("2026-01-01T00:00:00Z")), ("due_to", .string("2027-01-02T00:00:00Z")),
        ]))))
    }
}
