import Foundation
import Testing
import LuminyraWard

private let environment = ProcessInfo.processInfo.environment

private final class Values: WardSessionStore, @unchecked Sendable {
    private let lock = NSLock()
    private var values: [String: Data]
    init(_ values: [String: Data] = [:]) { self.values = values }
    var copy: Values { lock.withLock { Values(values) } }
    func load(_ scope: String) -> Data? { lock.withLock { values[scope] } }
    func save(_ value: Data, scope: String) { lock.withLock { values[scope] = value } }
    func delete(_ scope: String) { lock.withLock { values[scope] = nil } }
}

/// sdk/contract/server_test.go starts ward and sets WARD_URL.
@Test(.enabled(if: environment["WARD_URL"] != nil)) func againstWard() async throws {
    let url = try #require(environment["WARD_URL"].flatMap(URL.init))
    let appId = try #require(environment["WARD_APP_ID"])
    let client = { try WardClient(baseURL: url, appId: appId) }
    let store = Values()
    let username = "mac\(Int(Date().timeIntervalSince1970 * 1000))"
    let password = "correct horse battery"
    _ = try await client().register(.init(password: password, username: username))
    let login = try client()
    let wrong = await #expect(throws: Ward.HTTPError.self) {
        try await login.login(.init(identifier: username, password: "wrong password!!"))
    }
    #expect(wrong?.code == "INVALID_LOGIN")
    let tokens = try await login.login(.init(identifier: username, password: password))
    let session = try WardSession(client: login, tokens: tokens, store: store)
    let profile = { (session: WardSession) in
        try await WardClient(baseURL: url, appId: appId, accessToken: session.provider).getProfile().username
    }
    #expect(try await profile(session) == username)
    #expect(try await session.accessToken(forceRefresh: true) != tokens.accessToken)

    let restarted = try #require(try await WardSession.restore(client: client(), store: store))
    #expect(try await profile(restarted) == username)
    let copy = store.copy
    try await restarted.logout()
    #expect(try await WardSession.restore(client: client(), store: store) == nil)
    // Ward ended the session, not only this device.
    #expect(try await WardSession.restore(client: client(), store: copy) == nil)
}
