import Foundation
import XCTest
@testable import HelperCore
@testable import RemindersDomain

final class RouterTests: XCTestCase {
    func testPreconditionMismatchGivesConflictWithCurrentValue() {
        let store = FakeStore()
        store.seed(reminder("R1", title: "old"))
        let router = makeRouter(store)
        for op in [RequestOp.update, .delete] {
            var args = object([("id", .string("R1")), ("if_last_modified", .string("2020-01-01T00:00:00.000Z"))])
            if op == .update { args["title"] = .string("new") }
            let error = routerError(router, op, args)
            XCTAssertEqual(error?.code, .conflict, "\(op)")
            XCTAssertEqual(error?.reason, ErrorReason.stale, "\(op)")
            XCTAssertEqual(error?.currentLastModified, seededToken, "\(op)")
        }
        XCTAssertEqual(store.writes, 0)
        XCTAssertEqual(store.item("R1")?.title, "old")
    }

    func testPreconditionIsAnExactStringCompare() {
        let store = FakeStore()
        store.seed(reminder("R1", title: "old"))
        let router = makeRouter(store)
        // Same instant, other spelling: still a conflict.
        let sameInstant = String(seededToken.dropLast()) + "+00:00"
        let error = routerError(router, .update, object([
            ("id", .string("R1")), ("if_last_modified", .string(sameInstant)), ("title", .string("new")),
        ]))
        XCTAssertEqual(error?.code, .conflict)
        XCTAssertEqual(store.writes, 0)
    }

    func testNilLastModifiedGivesConflict() {
        let store = FakeStore()
        store.seed(reminder("R1", title: "old", lastModified: nil))
        let router = makeRouter(store)
        for op in [RequestOp.update, .delete] {
            let error = routerError(router, op, object([("id", .string("R1")), ("if_last_modified", .string(seededToken))]))
            XCTAssertEqual(error?.code, .conflict, "\(op)")
            XCTAssertEqual(error?.reason, ErrorReason.stale, "\(op)")
            XCTAssertNil(error?.currentLastModified, "\(op)")
            let json = error.map { JSONWriter.encode($0.json) } ?? ""
            XCTAssertFalse(json.contains("current_last_modified"))
        }
        XCTAssertEqual(store.writes, 0)
    }

    func testMatchingPreconditionWritesAndMovesToken() throws {
        let store = FakeStore()
        store.seed(reminder("R1", title: "old"))
        let router = makeRouter(store)
        let result = try router.handle(Request(token: testToken, op: .update, args: object([
            ("id", .string("R1")), ("if_last_modified", .string(seededToken)),
            ("title", .string("new")), ("priority", .number(5)), ("completed", .bool(true)),
        ])))
        XCTAssertEqual(field(result, "reminder", "title"), .string("new"))
        XCTAssertEqual(field(result, "reminder", "priority"), .number(5))
        let next = field(result, "reminder", "last_modified")?.stringValue
        XCTAssertNotNil(next)
        XCTAssertNotEqual(next, seededToken)

        // The old token is now stale; the new token deletes.
        XCTAssertEqual(routerError(router, .delete, object([
            ("id", .string("R1")), ("if_last_modified", .string(seededToken)),
        ]))?.currentLastModified, next)
        let deleted = try router.handle(Request(token: testToken, op: .delete, args: object([
            ("id", .string("R1")), ("if_last_modified", .string(next!)),
        ])))
        XCTAssertEqual(JSONWriter.encode(deleted), "{\"deleted\":true,\"id\":\"R1\"}")
        XCTAssertNil(store.item("R1"))
    }

    func testPreconditionIsRequired() {
        let store = FakeStore()
        store.seed(reminder("R1", title: "old"))
        let router = makeRouter(store)
        for op in [RequestOp.update, .delete] {
            let missing = routerError(router, op, object([("id", .string("R1"))]))
            XCTAssertEqual(missing?.reason, ErrorReason.missingField)
            let empty = routerError(router, op, object([("id", .string("R1")), ("if_last_modified", .string(""))]))
            XCTAssertEqual(empty?.code, .validation)
        }
        XCTAssertEqual(store.writes, 0)
    }

    func testReadOnlyList() {
        let store = FakeStore()
        store.seed(reminder("R2", title: "shared", list: "L2"))
        let router = makeRouter(store)
        let create = routerError(router, .create, object([("list_id", .string("L2")), ("title", .string("x"))]))
        let update = routerError(router, .update, object([
            ("id", .string("R2")), ("if_last_modified", .string(seededToken)), ("title", .string("x")),
        ]))
        let delete = routerError(router, .delete, object([("id", .string("R2")), ("if_last_modified", .string(seededToken))]))
        for error in [create, update, delete] {
            XCTAssertEqual(error?.code, .authorization)
            XCTAssertEqual(error?.reason, ErrorReason.listReadOnly)
        }
        XCTAssertEqual(store.writes, 0)
    }

    func testNotFound() {
        let router = makeRouter(FakeStore())
        XCTAssertEqual(routerError(router, .get, object([("id", .string("nope"))]))?.code, .notFound)
        XCTAssertEqual(routerError(router, .update, object([
            ("id", .string("nope")), ("if_last_modified", .string(seededToken)),
        ]))?.code, .notFound)
        XCTAssertEqual(routerError(router, .delete, object([
            ("id", .string("nope")), ("if_last_modified", .string(seededToken)),
        ]))?.code, .notFound)
        let list = routerError(router, .create, object([("list_id", .string("L9")), ("title", .string("x"))]))
        XCTAssertEqual(list?.code, .notFound)
        XCTAssertEqual(list?.reason, ErrorReason.listMissing)
    }

    func testAccessIsRequiredExceptForStatus() throws {
        let cases: [(AuthorizationStatus, String)] = [
            (.notDetermined, ErrorReason.tccNotDetermined),
            (.denied, ErrorReason.tccDenied),
            (.restricted, ErrorReason.tccRestricted),
            (.writeOnly, ErrorReason.tccWriteOnly),
        ]
        for (status, reason) in cases {
            let router = makeRouter(FakeStore(status: status))
            let result = try router.handle(Request(token: testToken, op: .status))
            XCTAssertEqual(field(result, "authorization"), .string(status.rawValue))
            for op in [RequestOp.listLists, .search, .get, .create, .update, .delete] {
                let error = routerError(router, op, JSONObject())
                XCTAssertEqual(error?.code, .authorization, "\(op) \(status)")
                XCTAssertEqual(error?.reason, reason, "\(op) \(status)")
            }
        }
    }

    func testStatusShape() throws {
        let result = try makeRouter(FakeStore()).handle(Request(token: testToken, op: .status))
        XCTAssertEqual(
            JSONWriter.encode(result),
            "{\"helper_version\":\"test\",\"macos_version\":\"14.0.0\",\"authorization\":\"full_access\"}"
        )
    }

    func testRequestAccessNeedsLaunchFlag() throws {
        let error = routerError(makeRouter(FakeStore(status: .notDetermined)), .requestAccess, JSONObject())
        XCTAssertEqual(error?.code, .authorization)
        XCTAssertEqual(error?.reason, ErrorReason.notAllowed)

        let allowed = makeRouter(FakeStore(status: .notDetermined), allowRequestAccess: true)
        let result = try allowed.handle(Request(token: testToken, op: .requestAccess))
        XCTAssertEqual(field(result, "authorization"), .string("full_access"))
    }

    func testReminderShape() throws {
        let store = FakeStore()
        let router = makeRouter(store, zone: "UTC")
        let result = try router.handle(Request(token: testToken, op: .create, args: object([
            ("list_id", .string("L1")), ("title", .string("pay")), ("notes", .string("rent")),
            ("url", .string("https://example.com")), ("priority", .number(1)),
            ("due", .string("2026-12-24")),
        ])))
        let created = DateText.formatTimestamp(store.clock)
        XCTAssertEqual(
            JSONWriter.encode(result),
            "{\"reminder\":{\"id\":\"R1\",\"external_id\":\"XR1\",\"list_id\":\"L1\",\"list_title\":\"Home\",\"title\":\"pay\",\"notes\":\"rent\",\"url\":\"https://example.com\",\"priority\":1,\"completed\":false,\"completion_date\":null,\"due\":\"2026-12-24\",\"due_time_zone\":\"\",\"start\":null,\"location\":null,\"alarms\":[],\"recurrence\":null,\"created\":\"\(created)\",\"last_modified\":\"\(created)\"}}"
        )
    }

    func testStoreFailureDoesNotLeakDetails() {
        let error = RequestRouter.mapStoreError(NSError(domain: "EKErrorDomain", code: 57, userInfo: [NSLocalizedDescriptionKey: "list Secret"]))
        XCTAssertEqual(error.code, .internalError)
        XCTAssertEqual(error.reason, "eventkit_error")
        XCTAssertFalse(error.message.contains("Secret"))
    }
}
