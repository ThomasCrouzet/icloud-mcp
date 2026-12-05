import Foundation
import XCTest
@testable import HelperCore
@testable import RemindersDomain

final class SearchTests: XCTestCase {
    private func ids(_ result: JSONValue) -> [String] {
        (field(result, "reminders")?.arrayValue ?? []).compactMap { field($0, "id")?.stringValue }
    }

    private func fixture() -> [ReminderRecord] {
        let early = DateText.parseTimestamp("2026-03-01T08:00:00Z")!
        let late = DateText.parseTimestamp("2026-03-02T08:00:00Z")!
        return [
            reminder("c", title: "beta", due: nil),
            reminder("a", title: "beta", due: nil),
            reminder("e", title: "alpha", due: .timed(late, timeZoneName: "UTC")),
            reminder("d", title: "zulu", due: .timed(early, timeZoneName: "UTC")),
            reminder("b", title: "alpha", due: .timed(early, timeZoneName: "Europe/Paris")),
            reminder("f", title: "day", due: .allDay(year: 2026, month: 3, day: 1)),
            reminder("g", title: "Done", notes: "Groceries list", completed: true),
            reminder("h", title: "other list", list: "L2"),
        ]
    }

    func testOrderIsDeterministic() throws {
        // Due ascending (all-day at UTC midnight), nil last, then title, then id.
        let expected = ["f", "b", "d", "e", "g", "a", "c", "h"]
        let store = FakeStore()
        fixture().forEach(store.seed)
        let result = try makeRouter(store).handle(Request(token: testToken, op: .search))
        XCTAssertEqual(ids(result), expected)

        // Every input order gives the same output order.
        let query = try SearchQuery(args: JSONObject())
        var records = fixture()
        let reversed = Search.apply(query: query, to: records.reversed()).reminders.map(\.id)
        XCTAssertEqual(reversed, expected)
        for round in 0..<50 {
            records.shuffle()
            XCTAssertEqual(Search.apply(query: query, to: records).reminders.map(\.id), expected, "round \(round)")
        }
    }

    func testTextMatchesTitleOrNotesCaseInsensitive() throws {
        let store = FakeStore()
        fixture().forEach(store.seed)
        let router = makeRouter(store)
        let byNotes = try router.handle(Request(token: testToken, op: .search, args: object([("text", .string("GROCER"))])))
        XCTAssertEqual(ids(byNotes), ["g"])
        let byTitle = try router.handle(Request(token: testToken, op: .search, args: object([("text", .string("ALPHA"))])))
        XCTAssertEqual(ids(byTitle), ["b", "e"])
    }

    func testFilters() throws {
        let store = FakeStore()
        fixture().forEach(store.seed)
        let router = makeRouter(store)
        let completed = try router.handle(Request(token: testToken, op: .search, args: object([("completed", .bool(true))])))
        XCTAssertEqual(ids(completed), ["g"])
        let open = try router.handle(Request(token: testToken, op: .search, args: object([("completed", .bool(false))])))
        XCTAssertFalse(ids(open).contains("g"))
        let list = try router.handle(Request(token: testToken, op: .search, args: object([("list_ids", .array([.string("L2")]))])))
        XCTAssertEqual(ids(list), ["h"])
        let range = try router.handle(Request(token: testToken, op: .search, args: object([
            ("due_from", .string("2026-03-01T07:00:00Z")), ("due_to", .string("2026-03-01T09:00:00+01:00")),
        ])))
        XCTAssertEqual(ids(range), ["b", "d"])
    }

    func testTruncatedKeepsTheFirstItemsOfTheOrder() throws {
        let store = FakeStore()
        fixture().forEach(store.seed)
        let result = try makeRouter(store).handle(Request(token: testToken, op: .search, args: object([("limit", .number(3))])))
        XCTAssertEqual(ids(result), ["f", "b", "d"])
        XCTAssertEqual(field(result, "truncated"), .bool(true))
    }
}
