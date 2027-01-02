import Darwin
import Foundation

/// The private directory for the video of a running import. PhotoKit refuses
/// a video from memory, so a video needs a file for a short time.
///
/// The directory has mode 0700 and each file 0600. The helper makes each name
/// itself: no caller text is part of a path. Each file carries an exclusive
/// lock while its helper uses it. Several helpers can run at the same time,
/// and the lock tells a file in use from a file that a crash left.
struct ImportFileStore: Sendable {
    let directory: String

    init(directory: String) {
        self.directory = directory
    }

    /// The store inside the per-user temporary directory of macOS. Nil when
    /// macOS reports no such directory. There is no fallback to /tmp.
    static func system() -> ImportFileStore? {
        var buffer = [CChar](repeating: 0, count: Int(PATH_MAX))
        let length = confstr(_CS_DARWIN_USER_TEMP_DIR, &buffer, buffer.count)
        guard length > 1, length <= buffer.count else { return nil }
        let bytes = buffer.prefix(length - 1).map { UInt8(bitPattern: $0) }
        let base = String(decoding: bytes, as: UTF8.self)
        guard base.hasPrefix("/") else { return nil }
        return ImportFileStore(directory: (base as NSString).appendingPathComponent("icloud-mcp-photos-\(getuid())"))
    }

    /// Writes `data` to a new private file.
    func create(_ data: Data, fileExtension: String) throws -> ImportFile {
        if mkdir(directory, 0o700) != 0, errno != EEXIST { throw Self.failure }
        guard let folder = openDirectory() else { throw Self.failure }
        defer { close(folder) }
        let name = Self.prefix + UUID().uuidString + "." + fileExtension
        // O_EXLOCK takes the lock in the same call that makes the file.
        let flags = O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW | O_EXLOCK | O_NONBLOCK | O_CLOEXEC
        let descriptor = openat(folder, name, flags, 0o600)
        guard descriptor >= 0 else { throw Self.failure }
        let file = ImportFile(path: (directory as NSString).appendingPathComponent(name), descriptor: descriptor)
        let written = data.withUnsafeBytes { raw -> Bool in
            var offset = 0
            while offset < raw.count {
                let count = write(descriptor, raw.baseAddress! + offset, raw.count - offset)
                if count < 0, errno == EINTR { continue }
                guard count > 0 else { return false }
                offset += count
            }
            return true
        }
        guard written else {
            file.remove()
            throw Self.failure
        }
        return file
    }

    /// Removes the files that a crashed helper left. A locked file belongs to
    /// a helper that still runs, so it stays.
    func removeStale() {
        guard let folder = openDirectory() else { return }
        defer { close(folder) }
        let names = (try? FileManager.default.contentsOfDirectory(atPath: directory)) ?? []
        for name in names where name.hasPrefix(Self.prefix) {
            let descriptor = openat(folder, name, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)
            guard descriptor >= 0 else { continue }
            defer { close(descriptor) }
            if flock(descriptor, LOCK_EX | LOCK_NB) == 0 { unlinkat(folder, name, 0) }
        }
    }

    private static let prefix = "import-"
    private static let failure = PhotoStoreError.failed("the private import file could not be written")

    /// Opens the directory only when it is a real directory of this user that
    /// denies group and other. A symbolic link is refused.
    private func openDirectory() -> Int32? {
        let folder = open(directory, O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)
        guard folder >= 0 else { return nil }
        var info = stat()
        guard fstat(folder, &info) == 0, info.st_uid == getuid(), (info.st_mode & 0o077) == 0 else {
            close(folder)
            return nil
        }
        return folder
    }
}

/// One private file. `remove` deletes it and releases its lock. A repeat does
/// nothing.
final class ImportFile: @unchecked Sendable {
    let path: String
    var url: URL { URL(fileURLWithPath: path) }
    private let lock = NSLock()
    private var descriptor: Int32

    init(path: String, descriptor: Int32) {
        self.path = path
        self.descriptor = descriptor
    }

    func remove() {
        lock.lock()
        defer { lock.unlock() }
        guard descriptor >= 0 else { return }
        unlink(path)
        close(descriptor)
        descriptor = -1
    }
}
