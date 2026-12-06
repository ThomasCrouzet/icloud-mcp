import Foundation
import XCTest
@testable import HelperCore
@testable import RemindersDomain

/// List create, update, and delete.
final class ListTests: XCTestCase {
    private func handle(_ router: RequestRouter, _ op: RequestOp, _ args: JSONObject) throws -> JSONValue {
        try router.handle(Request(token: testToken, op: op, args: args))
    }

    func testCreateListStoresTheTitleAndColor() throws {
        let store = FakeStore()
        let result = try handle(makeRouter(store), .createList, object([
            ("title", .string("Groceries")),
            ("color", .string("#1f6feb")),
        ]))
        XCTAssertEqual(field(result, "list", "title"), .string("Groceries"))
        XCTAssertEqual(field(result, "list", "color"), .string("#1F6FEB"))
        XCTAssertEqual(field(result, "list", "is_default"), .bool(false))
        XCTAssertEqual(field(result, "list", "allows_modify"), .bool(true))
        XCTAssertEqual(field(result, "color_applied"), .bool(true))
        XCTAssertEqual(store.writes, 1)
    }

    func testCreateListRefusesADuplicateTitle() {
        let store = FakeStore()
        let error = routerError(makeRouter(store), .createList, object([
            ("title", .string("Home")),
        ]))
        XCTAssertEqual(error?.code, .validation)
        XCTAssertEqual(error?.reason, ErrorReason.listExists)
        XCTAssertEqual(store.writes, 0)
    }

    func testCreateListRefusesABlankTitle() {
        let store = FakeStore()
        let error = routerError(makeRouter(store), .createList, object([
            ("title", .string("   ")),
        ]))
        XCTAssertEqual(error?.reason, ErrorReason.invalidField)
        XCTAssertEqual(store.writes, 0)
    }

    func testCreateListRefusesABadColor() {
        let store = FakeStore()
        for color in ["blue", "#12345", "#12345G", "1F6FEB"] {
            let error = routerError(makeRouter(store), .createList, object([
                ("title", .string("Groceries")),
                ("color", .string(color)),
            ]))
            XCTAssertEqual(error?.reason, ErrorReason.invalidField, color)
        }
        XCTAssertEqual(store.writes, 0)
    }

    func testCreateListRefusesAnUnknownField() {
        let store = FakeStore()
        let error = routerError(makeRouter(store), .createList, object([
            ("title", .string("Groceries")),
            ("source", .string("iCloud")),
        ]))
        XCTAssertEqual(error?.reason, ErrorReason.unknownField)
    }

    func testUpdateListRenamesAndRecolors() throws {
        let store = FakeStore()
        let result = try handle(makeRouter(store), .updateList, object([
            ("id", .string("L1")),
            ("title", .string("Maison")),
            ("color", .string("#2C6BB0")),
        ]))
        XCTAssertEqual(field(result, "list", "title"), .string("Maison"))
        XCTAssertEqual(field(result, "list", "color"), .string("#2C6BB0"))
        XCTAssertEqual(field(result, "color_applied"), .bool(true))
    }

    func testUpdateListReportsAnIgnoredColor() throws {
        let store = FakeStore()
        store.ignoreColorChanges = true
        let result = try handle(makeRouter(store), .updateList, object([
            ("id", .string("L1")),
            ("color", .string("#2C6BB0")),
        ]))
        XCTAssertEqual(field(result, "list", "color"), .null)
        XCTAssertEqual(field(result, "color_applied"), .bool(false))
    }

    func testUpdateListNeedsAField() {
        let store = FakeStore()
        let error = routerError(makeRouter(store), .updateList, object([
            ("id", .string("L1")),
        ]))
        XCTAssertEqual(error?.code, .validation)
        XCTAssertEqual(store.writes, 0)
    }

    func testUpdateListRefusesAReadOnlyList() {
        let store = FakeStore()
        let error = routerError(makeRouter(store), .updateList, object([
            ("id", .string("L2")),
            ("title", .string("Renamed")),
        ]))
        XCTAssertEqual(error?.code, .authorization)
        XCTAssertEqual(error?.reason, ErrorReason.listReadOnly)
    }

    func testUpdateListRefusesAnUnknownList() {
        let store = FakeStore()
        let error = routerError(makeRouter(store), .updateList, object([
            ("id", .string("L9")),
            ("title", .string("Renamed")),
        ]))
        XCTAssertEqual(error?.code, .notFound)
        XCTAssertEqual(error?.reason, ErrorReason.listMissing)
    }

    func testUpdateListRefusesADuplicateTitle() {
        let store = FakeStore()
        let error = routerError(makeRouter(store), .updateList, object([
            ("id", .string("L1")),
            ("title", .string("Shared")),
        ]))
        XCTAssertEqual(error?.reason, ErrorReason.listExists)
        XCTAssertEqual(store.writes, 0)
    }

    func testDeleteListNeedsTheExactTitle() {
        let store = FakeStore()
        let error = routerError(makeRouter(store), .deleteList, object([
            ("id", .string("L1")),
            ("confirm_name", .string("home")),
        ]))
        XCTAssertEqual(error?.code, .validation)
        XCTAssertEqual(error?.reason, ErrorReason.invalidField)
        XCTAssertEqual(store.writes, 0)
    }

    func testDeleteListRefusesTheDefaultList() {
        let store = FakeStore()
        let error = routerError(makeRouter(store), .deleteList, object([
            ("id", .string("L1")),
            ("confirm_name", .string("Home")),
        ]))
        XCTAssertEqual(error?.reason, ErrorReason.defaultList)
        XCTAssertEqual(store.writes, 0)
    }

    func testDeleteListRefusesANonEmptyList() throws {
        let store = FakeStore()
        _ = try store.createList(ListDraft(title: "Errands"))
        store.seed(reminder("R1", title: "Buy milk", list: "L3"))
        let refusal = routerError(makeRouter(store), .deleteList, object([
            ("id", .string("L3")),
            ("confirm_name", .string("Errands")),
        ]))
        XCTAssertEqual(refusal?.code, .validation)
        XCTAssertEqual(refusal?.reason, ErrorReason.listNotEmpty)
        XCTAssertEqual(refusal?.message.contains("1"), true)
        XCTAssertNotNil(store.item("R1"))
    }

    func testDeleteListRemovesTheRemindersWithTheFlag() throws {
        let store = FakeStore()
        _ = try store.createList(ListDraft(title: "Errands"))
        store.seed(reminder("R1", title: "Buy milk", list: "L3"))
        store.seed(reminder("R2", title: "Buy eggs", list: "L3"))
        let result = try handle(makeRouter(store), .deleteList, object([
            ("id", .string("L3")),
            ("confirm_name", .string("Errands")),
            ("delete_reminders", .bool(true)),
        ]))
        XCTAssertEqual(field(result, "deleted"), .bool(true))
        XCTAssertEqual(field(result, "deleted_reminders"), .number(2))
        XCTAssertEqual(field(result, "title"), .string("Errands"))
        XCTAssertNil(store.item("R1"))
        XCTAssertNil(store.item("R2"))
        XCTAssertFalse(try store.lists().contains { $0.id == "L3" })
    }

    func testDeleteListRefusesAnUnknownList() {
        let store = FakeStore()
        let error = routerError(makeRouter(store), .deleteList, object([
            ("id", .string("L9")),
            ("confirm_name", .string("Errands")),
        ]))
        XCTAssertEqual(error?.code, .notFound)
    }

    func testDeleteListRefusesAReadOnlyList() {
        let store = FakeStore()
        let error = routerError(makeRouter(store), .deleteList, object([
            ("id", .string("L2")),
            ("confirm_name", .string("Shared")),
        ]))
        XCTAssertEqual(error?.code, .authorization)
        XCTAssertEqual(error?.reason, ErrorReason.listReadOnly)
        XCTAssertEqual(store.writes, 0)
    }

    func testListOperationsNeedFullAccess() {
        let store = FakeStore(status: .denied)
        for op in [RequestOp.createList, .updateList, .deleteList] {
            let error = routerError(makeRouter(store), op, object([("id", .string("L1"))]))
            XCTAssertEqual(error?.code, .authorization, "\(op)")
            XCTAssertEqual(error?.reason, ErrorReason.tccDenied, "\(op)")
        }
    }
}
