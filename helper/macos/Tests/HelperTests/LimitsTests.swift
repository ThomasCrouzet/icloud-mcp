import Foundation
import XCTest
@testable import HelperCore
@testable import RemindersDomain

final class LimitsTests: XCTestCase {
    private func createArgs(_ extra: [(String, JSONValue)]) -> JSONObject {
        object([("list_id", .string("L1")), ("title", .string("t"))] + extra)
    }

    func testTitleLimitInBytes() throws {
        let store = FakeStore()
        let router = makeRouter(store)
        let exact = String(repeating: "a", count: 1024)
        _ = try router.handle(Request(token: testToken, op: .create, args: createArgs([("title", .string(exact))])))
        let multibyte = String(repeating: "\u{E9}", count: 513) // 1,026 bytes, 513 characters
        for title in [exact + "a", multibyte] {
            let error = routerError(router, .create, createArgs([("title", .string(title))]))
            XCTAssertEqual(error?.code, .validation)
            XCTAssertEqual(error?.reason, ErrorReason.fieldTooLarge)
        }
    }

    func testNotesLimitAndTruncationFlag() throws {
        let store = FakeStore()
        let router = makeRouter(store)
        let exact = String(repeating: "n", count: 32 * 1024)
        let created = try router.handle(Request(token: testToken, op: .create, args: createArgs([("notes", .string(exact))])))
        XCTAssertNil(field(created, "reminder", "notes_truncated"))
        XCTAssertEqual(routerError(router, .create, createArgs([("notes", .string(exact + "n"))]))?.reason, ErrorReason.fieldTooLarge)

        // A longer stored note is cut on a scalar boundary and flagged.
        let stored = String(repeating: "n", count: 32 * 1024 - 1) + "\u{20AC}\u{20AC}\u{20AC}"
        store.seed(reminder("R9", title: "long", notes: stored))
        let result = try router.handle(Request(token: testToken, op: .get, args: object([("id", .string("R9"))])))
        XCTAssertEqual(field(result, "reminder", "notes_truncated"), .bool(true))
        let notes = field(result, "reminder", "notes")?.stringValue ?? ""
        XCTAssertEqual(notes.utf8.count, 32 * 1024 - 1)
        XCTAssertTrue(notes.allSatisfy { $0 == "n" })
    }

    func testURLSchemeAndLength() throws {
        let router = makeRouter(FakeStore())
        for good in ["https://example.com/a", "http://example.com", "mailto:someone@example.com", "HTTPS://EXAMPLE.COM"] {
            XCTAssertNoThrow(try router.handle(Request(token: testToken, op: .create, args: createArgs([("url", .string(good))]))), good)
        }
        for bad in ["ftp://example.com", "javascript:alert(1)", "file:///etc/passwd", "example.com", ""] {
            XCTAssertEqual(routerError(router, .create, createArgs([("url", .string(bad))]))?.code, .validation, bad)
        }
        let prefix = "https://example.com/"
        let exact = prefix + String(repeating: "a", count: 2048 - prefix.utf8.count)
        XCTAssertNoThrow(try router.handle(Request(token: testToken, op: .create, args: createArgs([("url", .string(exact))]))))
        XCTAssertEqual(routerError(router, .create, createArgs([("url", .string(exact + "a"))]))?.reason, ErrorReason.fieldTooLarge)
    }

    func testPriorityRange() {
        let router = makeRouter(FakeStore())
        for bad: JSONValue in [.number(10), .number(-1), .number(1.5), .string("1")] {
            XCTAssertEqual(routerError(router, .create, createArgs([("priority", bad)]))?.code, .validation)
        }
    }

    func testSearchTextLimit() throws {
        let router = makeRouter(FakeStore())
        let exact = String(repeating: "s", count: 256)
        XCTAssertNoThrow(try router.handle(Request(token: testToken, op: .search, args: object([("text", .string(exact))]))))
        XCTAssertEqual(routerError(router, .search, object([("text", .string(exact + "s"))]))?.reason, ErrorReason.fieldTooLarge)
    }

    func testSearchLimitDefaultAndMaximum() throws {
        let store = FakeStore()
        for index in 0..<250 {
            store.seed(reminder(String(format: "R%03d", index), title: "item"))
        }
        let router = makeRouter(store)
        let byDefault = try router.handle(Request(token: testToken, op: .search, args: JSONObject()))
        XCTAssertEqual(field(byDefault, "reminders")?.arrayValue?.count, 50)
        XCTAssertEqual(field(byDefault, "truncated"), .bool(true))

        let maximum = try router.handle(Request(token: testToken, op: .search, args: object([("limit", .number(200))])))
        XCTAssertEqual(field(maximum, "reminders")?.arrayValue?.count, 200)
        XCTAssertEqual(field(maximum, "truncated"), .bool(true))

        for bad in [201.0, 0, -1, 2.5] {
            XCTAssertEqual(routerError(router, .search, object([("limit", .number(bad))]))?.code, .validation, "\(bad)")
        }
    }

    func testSearchListIDsCap() {
        let router = makeRouter(FakeStore())
        let ids = (0..<51).map { JSONValue.string("L\($0)") }
        XCTAssertEqual(routerError(router, .search, object([("list_ids", .array(ids))]))?.code, .validation)
        XCTAssertEqual(routerError(router, .search, object([("list_ids", .array([.number(1)]))]))?.code, .validation)
    }

    func testListsTruncatedAt500() throws {
        let lists = (0..<501).map { index in
            ListRecord(id: String(format: "L%03d", index), title: String(format: "List %03d", index),
                       sourceTitle: "iCloud", sourceType: .caldav, allowsModify: true, isDefault: index == 0)
        }
        let router = makeRouter(FakeStore(lists: lists))
        let result = try router.handle(Request(token: testToken, op: .listLists, args: JSONObject()))
        let returned = field(result, "lists")?.arrayValue ?? []
        XCTAssertEqual(returned.count, 500)
        XCTAssertEqual(field(result, "truncated"), .bool(true))
        XCTAssertEqual(returned.first.flatMap { field($0, "id") }, .string("L000"))
        XCTAssertEqual(
            JSONWriter.encode(returned[0]),
            "{\"id\":\"L000\",\"title\":\"List 000\",\"source_title\":\"iCloud\",\"source_type\":\"caldav\",\"allows_modify\":true,\"is_default\":true,\"color\":null}"
        )

        let exact = makeRouter(FakeStore(lists: Array(lists.prefix(500))))
        let full = try exact.handle(Request(token: testToken, op: .listLists, args: JSONObject()))
        XCTAssertEqual(field(full, "truncated"), .bool(false))
    }
}
