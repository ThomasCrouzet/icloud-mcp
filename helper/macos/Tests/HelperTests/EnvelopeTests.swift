import Foundation
import XCTest
@testable import HelperCore
@testable import RemindersDomain

final class EnvelopeTests: XCTestCase {
    func testDecodesValidRequest() throws {
        let request = try Envelope.decodeRequest(requestLine(op: "get", args: "{\"id\":\"R1\"}").dropLast())
        XCTAssertEqual(request.op, .get)
        XCTAssertEqual(request.token, testToken)
        XCTAssertEqual(request.args["id"], .string("R1"))
    }

    func testArgsMayBeAbsent() throws {
        let body = Data("{\"v\":2,\"domain\":\"reminders\",\"token\":\"\(testToken)\",\"op\":\"status\"}".utf8)
        XCTAssertEqual(try Envelope.decodeRequest(body).op, .status)
    }

    func testRejectsUnknownEnvelopeField() {
        let body = Data("{\"v\":2,\"domain\":\"reminders\",\"token\":\"\(testToken)\",\"op\":\"status\",\"extra\":1}".utf8)
        XCTAssertThrowsError(try Envelope.decodeRequest(body)) { error in
            XCTAssertEqual((error as? HelperError)?.code, .validation)
            XCTAssertEqual((error as? HelperError)?.reason, ErrorReason.unknownField)
        }
    }

    func testRejectsUnknownArgumentFieldForEveryOperation() {
        let router = makeRouter(FakeStore(), allowRequestAccess: true)
        for op in RemindersDomain.operations.sorted(by: { $0.rawValue < $1.rawValue }) {
            let error = routerError(router, op, object([("surprise", .bool(true))]))
            XCTAssertEqual(error?.code, .validation, "\(op)")
            XCTAssertEqual(error?.reason, ErrorReason.unknownField, "\(op)")
        }
    }

    func testRejectsWrongVersionOpAndShapes() {
        let cases: [(String, String)] = [
            // An older client that speaks version 1 fails closed here.
            ("{\"v\":1,\"token\":\"\(testToken)\",\"op\":\"status\"}", ErrorReason.invalidField),
            ("{\"v\":3,\"domain\":\"reminders\",\"token\":\"\(testToken)\",\"op\":\"status\"}", ErrorReason.invalidField),
            ("{\"token\":\"\(testToken)\",\"op\":\"status\"}", ErrorReason.missingField),
            // A request without a domain is refused.
            ("{\"v\":2,\"token\":\"\(testToken)\",\"op\":\"status\"}", ErrorReason.missingField),
            ("{\"v\":2,\"domain\":\"Reminders\",\"token\":\"\(testToken)\",\"op\":\"status\"}", ErrorReason.invalidField),
            ("{\"v\":2,\"domain\":\"reminders\",\"token\":\"\(testToken)\",\"op\":\"drop_all\"}", ErrorReason.unknownOp),
            ("{\"v\":2,\"domain\":\"reminders\",\"token\":\"\(testToken)\",\"op\":\"status\",\"args\":[]}", ErrorReason.invalidField),
            ("{\"v\":2,\"domain\":\"reminders\",\"token\":\"short\",\"op\":\"status\"}", ErrorReason.invalidField),
            ("{\"v\":2.5,\"domain\":\"reminders\",\"token\":\"\(testToken)\",\"op\":\"status\"}", ErrorReason.missingField),
            ("[1,2]", ErrorReason.badRequest),
            ("{\"v\":1,", ErrorReason.badRequest),
        ]
        for (text, reason) in cases {
            XCTAssertThrowsError(try Envelope.decodeRequest(Data(text.utf8)), text) { error in
                XCTAssertEqual((error as? HelperError)?.code, .validation, text)
                XCTAssertEqual((error as? HelperError)?.reason, reason, text)
            }
        }
    }

    func testRejectsInvalidUTF8() {
        var body = Data("{\"v\":2,\"domain\":\"reminders\",\"token\":\"\(testToken)\",\"op\":\"get\",\"args\":{\"id\":\"".utf8)
        body.append(contentsOf: [0xC3, 0x28])
        body.append(contentsOf: Array("\"}}".utf8))
        XCTAssertThrowsError(try Envelope.decodeRequest(body)) { error in
            XCTAssertEqual((error as? HelperError)?.code, .validation)
        }
    }

    func testBooleanIsNotANumber() throws {
        let value = try JSONParser.parse("{\"a\":true,\"b\":1,\"c\":0}")
        XCTAssertEqual(value.objectValue?["a"], .bool(true))
        XCTAssertEqual(value.objectValue?["b"]?.intValue, 1)
        XCTAssertNil(value.objectValue?["a"]?.intValue)
        XCTAssertNil(value.objectValue?["c"]?.boolValue)
    }

    func testFailureEnvelopeShape() {
        let error = HelperError.conflict(ErrorReason.stale, "changed", current: "2026-12-04T20:54:06.389Z")
        XCTAssertEqual(
            JSONWriter.encode(Envelope.failure(error)),
            "{\"v\":2,\"ok\":false,\"error\":{\"code\":\"conflict\",\"reason\":\"stale\",\"message\":\"changed\",\"current_last_modified\":\"2026-12-04T20:54:06.389Z\"}}"
        )
        XCTAssertEqual(
            JSONWriter.encode(Envelope.failure(.validation("x", "y"))),
            "{\"v\":2,\"ok\":false,\"error\":{\"code\":\"validation\",\"reason\":\"x\",\"message\":\"y\"}}"
        )
    }

    func testWriterEscapesControlCharacters() {
        XCTAssertEqual(JSONWriter.encode(.string("a\"b\\c\n\u{01}\u{E9}")), "\"a\\\"b\\\\c\\n\\u0001\u{E9}\"")
    }

    func testTokenCompare() {
        XCTAssertTrue(TokenCompare.equal(testToken, testToken))
        XCTAssertFalse(TokenCompare.equal(testToken, otherToken))
        XCTAssertFalse(TokenCompare.equal(testToken, String(testToken.dropLast())))
        XCTAssertFalse(TokenCompare.equal("", testToken))
    }

    func testLaunchOptions() throws {
        let options = try LaunchOptions.parse([
            "--socket", "/a/helper.sock", "--token-file", "/a/token",
            "--domains", "reminders", "--request-access",
        ])
        XCTAssertEqual(options, LaunchOptions(
            socketPath: "/a/helper.sock",
            tokenFilePath: "/a/token",
            domains: ["reminders"],
            requestAccess: true
        ))
        let plain = try LaunchOptions.parse([
            "-psn_0_1234", "--token-file", "/a/token", "--socket", "/a/s",
            "--domains", "reminders,photos",
        ])
        XCTAssertFalse(plain.requestAccess)
        XCTAssertEqual(plain.domains, ["reminders", "photos"])
        for bad in [
            ["--socket", "/a/s"],
            ["--token-file", "/a/t"],
            ["--socket", "/a/s", "--token-file", "/a/t"],
            ["--socket", "rel", "--token-file", "/a/t", "--domains", "reminders"],
            ["--socket", "/a/s", "--token-file", "/a/t", "--listen", "0.0.0.0", "--domains", "reminders"],
            ["--socket", "/a/s", "--socket", "/b/s", "--token-file", "/a/t", "--domains", "reminders"],
            ["--socket", "/a/s", "--token-file", "/a/t", "--domains", "Reminders"],
            ["--socket", "/a/s", "--token-file", "/a/t", "--domains", ""],
            ["--socket", "/a/s", "--token-file", "/a/t", "--domains", "reminders,reminders"],
            ["--socket", "/a/s", "--token-file", "/a/t", "--domains", "reminders", "--domains", "photos"],
            ["--socket"],
        ] {
            XCTAssertThrowsError(try LaunchOptions.parse(bad), "\(bad)") { error in
                XCTAssertEqual((error as? StartupError)?.exitStatus, 2)
            }
        }
    }
}
