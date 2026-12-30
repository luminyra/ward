import Foundation
#if canImport(Security)
import Security
#endif

/// Keeps one small secret value per scope across launches. The value lets its holder act as
/// the user, so an implementation must encrypt it and keep it out of backups. A scope names
/// one app at one ward.
public protocol WardSessionStore: Sendable {
    func load(_ scope: String) throws -> Data?
    /// Replaces the value as a whole. It must be durable on return.
    func save(_ value: Data, scope: String) throws
    func delete(_ scope: String) throws
}

#if canImport(Security)
/// Readable after the first unlock, on this device only. On macOS the app must be signed
/// with a keychain access group. Failures are `NSError`s with an `OSStatus` code.
public struct KeychainSessionStore: WardSessionStore {
    private let service: String
    private let accessGroup: String?

    public init(service: String = "dev.luminyra.ward.session", accessGroup: String? = nil) {
        self.service = service
        self.accessGroup = accessGroup
    }

    private func item(_ scope: String) -> [CFString: Any] {
        var item: [CFString: Any] = [
            kSecClass: kSecClassGenericPassword, kSecAttrService: service, kSecAttrAccount: scope,
            kSecUseDataProtectionKeychain: true,
        ]
        item[kSecAttrAccessGroup] = accessGroup
        return item
    }

    private func check(_ status: OSStatus) throws {
        guard status == errSecSuccess else { throw NSError(domain: NSOSStatusErrorDomain, code: Int(status)) }
    }

    public func load(_ scope: String) throws -> Data? {
        var query = item(scope)
        query[kSecReturnData] = true
        var value: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &value)
        if status == errSecItemNotFound { return nil }
        try check(status)
        return value as? Data
    }

    public func save(_ value: Data, scope: String) throws {
        let content: [CFString: Any] = [
            kSecValueData: value, kSecAttrAccessible: kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly,
        ]
        let status = SecItemUpdate(item(scope) as CFDictionary, content as CFDictionary)
        guard status == errSecItemNotFound else { return try check(status) }
        try check(SecItemAdd(item(scope).merging(content) { $1 } as CFDictionary, nil))
    }

    public func delete(_ scope: String) throws {
        let status = SecItemDelete(item(scope) as CFDictionary)
        if status != errSecItemNotFound { try check(status) }
    }
}
#endif

/// What a `WardSessionStore` holds. Signed-out sessions are only ever used to finish their sign-out.
struct StoredSessions: Codable {
    struct Credential: Codable {
        let token: String
        let expiresAt: Date?
        var usable: Bool { !token.isEmpty && expiresAt.map { $0 > Date() } ?? true }
    }

    /// The session that may change `current`. An older one must not write over a newer sign-in.
    var owner: UUID?
    var current: Credential?
    var organizationId: String?
    var signedOut: [Credential] = []

    mutating func forgetCurrent() {
        owner = nil
        current = nil
        organizationId = nil
    }
}

struct SessionRecord: Sendable {
    // Several sessions of one app may share a store.
    private static let lock = NSLock()
    let store: any WardSessionStore
    let scope: String

    init(_ store: any WardSessionStore, _ client: WardClient) throws {
        self.store = store
        scope = try client.endpoint("/").absoluteString + " " + client.appId.lowercased()
    }

    func read() throws -> StoredSessions {
        guard let data = try store.load(scope) else { return .init() }
        return (try? JSONDecoder().decode(StoredSessions.self, from: data)) ?? .init()
    }

    func change(_ body: (inout StoredSessions) -> Void) throws {
        try Self.lock.withLock {
            var value = try read()
            body(&value)
            if value.current == nil, value.signedOut.isEmpty { try store.delete(scope) }
            else { try store.save(JSONEncoder().encode(value), scope: scope) }
        }
    }
}
