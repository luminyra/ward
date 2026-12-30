import Foundation
import Testing
@testable import LuminyraWard

private let base = URL(string: "https://api.test/gateway")!

private final class MemoryStore: WardSessionStore, @unchecked Sendable {
    private let lock = NSLock()
    private var values: [String: Data] = [:]
    private var broken = false

    var full: Bool {
        get { lock.withLock { broken } }
        set { lock.withLock { broken = newValue } }
    }
    var text: String { lock.withLock { values.values.map { String(decoding: $0, as: UTF8.self) }.joined() } }

    func load(_ scope: String) -> Data? { lock.withLock { values[scope] } }
    func save(_ value: Data, scope: String) throws {
        try lock.withLock {
            if broken { throw CocoaError(.fileWriteOutOfSpace) }
            values[scope] = value
        }
    }
    func delete(_ scope: String) { lock.withLock { values[scope] = nil } }
}

/// Each session accepts its latest token only, and ends when another of its tokens comes back.
private actor FakeWard {
    var offline = false
    var status: Int?
    var delay: Duration?
    var ended: [String] = []
    var organizations: [String?] = []
    private var latest: [String: String] = [:]
    private var serial = 0

    func set(offline: Bool = false, status: Int? = nil, delay: Duration? = nil) {
        (self.offline, self.status, self.delay) = (offline, status, delay)
    }

    func reply(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        if offline { throw URLError(.notConnectedToInternet) }
        let body = try JSONSerialization.jsonObject(with: request.httpBody!) as! [String: Any]
        let sent = body["refreshToken"] as? String
        let user = sent?.split(separator: "-").first.map(String.init)
        switch request.url!.lastPathComponent {
        case "sessions:login": return try tokens(body["identifier"] as! String)
        case "sessions:logout":
            if let user { ended.append(user) }
            return answer(200)
        default:
            if let delay { try await Task.sleep(for: delay) }
            organizations.append(body["organizationId"] as? String)
            if let status { return answer(status) }
            guard let user, !ended.contains(user), latest[user] == sent else { return answer(401) }
            return try tokens(user)
        }
    }

    // Like the gateway: the refresh token comes in a cookie, not in the body.
    private func tokens(_ user: String) throws -> (Data, HTTPURLResponse) {
        serial += 1
        let token = "\(user)-\(serial)"
        latest[user] = token
        let body = Ward.Tokens(accessToken: "access-" + token, accessTokenExpireTime: "2099-10-10T01:00:00Z")
        return answer(200, try JSONEncoder().encode(body),
                      ["Set-Cookie": "__Host-ward_rt_app=\(token); Path=/; Max-Age=3600; Secure; HttpOnly"])
    }

    private func answer(_ status: Int, _ body: Data = Data("{}".utf8),
                        _ headers: [String: String] = [:]) -> (Data, HTTPURLResponse) {
        (body, HTTPURLResponse(url: base, statusCode: status, httpVersion: nil, headerFields: headers)!)
    }

    nonisolated func client(_ base: URL = base) throws -> WardClient {
        try WardClient(baseURL: base, appId: "app", transport: { try await self.reply($0) })
    }

    nonisolated func signIn(_ user: String, _ store: MemoryStore?, organizationId: String? = nil) async throws -> WardSession {
        let client = try client()
        return try WardSession(client: client, tokens: try await client.login(.init(identifier: user)),
                               organizationId: organizationId, store: store)
    }
}

@Test func storedSessionSurvivesALaunch() async throws {
    let (ward, store) = (FakeWard(), MemoryStore())
    _ = try await ward.signIn("ada", store, organizationId: "org")
    let second = try #require(try await WardSession.restore(client: ward.client(), store: store))
    #expect(try await second.accessToken() == "access-ada-2")
    #expect(await ward.organizations == ["org"])
    // The rotated token was stored, so it works once more.
    let third = try #require(try await WardSession.restore(client: ward.client(), store: store))
    #expect(try await third.accessToken() == "access-ada-3")
}

@Test func concurrentRotationKeepsTheLatestToken() async throws {
    let (ward, store) = (FakeWard(), MemoryStore())
    let session = try await ward.signIn("ada", store)
    try await withThrowingTaskGroup(of: Void.self) { group in
        for _ in 0..<16 {
            group.addTask {
                let token = try await session.accessToken(forceRefresh: true)
                let serial = Int(token.split(separator: "-").last!)!
                let saved = Int(store.text.split(separator: "ada-")[1].prefix { $0.isNumber })!
                #expect(saved >= serial)
            }
        }
        try await group.waitForAll()
    }
    #expect(try await WardSession.restore(client: ward.client(), store: store) != nil)
}

@Test func onlyADefiniteRefusalForgetsTheSession() async throws {
    let (ward, store) = (FakeWard(), MemoryStore())
    _ = try await ward.signIn("ada", store)
    for status in [403, 503] {
        await ward.set(status: status)
        await #expect(throws: Ward.HTTPError.self) { try await WardSession.restore(client: ward.client(), store: store) }
    }
    await ward.set(offline: true)
    await #expect(throws: URLError.self) { try await WardSession.restore(client: ward.client(), store: store) }
    await ward.set()
    let session = try #require(try await WardSession.restore(client: ward.client(), store: store))
    await ward.set(status: 403)
    await #expect(throws: Ward.HTTPError.self) { try await session.accessToken(forceRefresh: true) }
    #expect(try await session.accessToken() == "access-ada-2")
    await ward.set(status: 401)
    #expect(try await WardSession.restore(client: ward.client(), store: store) == nil)
    #expect(store.text.isEmpty)
}

@Test func failedLogoutIsFinishedAfterALaunch() async throws {
    let (ward, store) = (FakeWard(), MemoryStore())
    let first = try await ward.signIn("ada", store)
    await ward.set(offline: true)
    await #expect(throws: URLError.self) { try await first.logout() }
    #expect(try await WardSession.restore(client: ward.client(), store: store) == nil)
    #expect(try await WardSession.finishLogout(client: ward.client(), store: store) == false)
    await ward.set()
    // A newer sign-in stays.
    _ = try await ward.signIn("grace", store)
    let next = try #require(try await WardSession.restore(client: ward.client(), store: store))
    #expect(try await next.accessToken() == "access-grace-3")
    #expect(await ward.ended == ["ada"])
    #expect(!store.text.contains("ada"))
}

@Test func failedLogoutCanBeRepeatedWithoutAStore() async throws {
    let ward = FakeWard()
    let session = try await ward.signIn("ada", nil)
    await ward.set(offline: true)
    await #expect(throws: URLError.self) { try await session.logout() }
    await ward.set()
    try await session.logout()
    try await session.logout()
    #expect(await ward.ended == ["ada"])
}

@Test func anOldSessionCannotWriteOverANewSignIn() async throws {
    let (ward, store) = (FakeWard(), MemoryStore())
    let old = try await ward.signIn("ada", store)
    _ = try await ward.signIn("grace", store)
    _ = try await old.accessToken(forceRefresh: true)
    #expect(!store.text.contains("ada"))
    try await old.logout()
    #expect(try await WardSession.restore(client: ward.client(), store: store) != nil)
    #expect(await ward.ended == ["ada"])
}

@Test func logoutDuringRotationLeavesNothingBehind() async throws {
    let (ward, store) = (FakeWard(), MemoryStore())
    let session = try await ward.signIn("ada", store)
    await ward.set(delay: .milliseconds(50))
    let refresh = Task { try await session.accessToken(forceRefresh: true) }
    try await Task.sleep(for: .milliseconds(15))
    try await session.logout()
    await #expect(throws: Ward.ClientError.self) { try await refresh.value }
    #expect(await ward.ended == ["ada"])
    #expect(store.text.isEmpty)
}

@Test func aFailingStoreDoesNotCostTheRunningSession() async throws {
    let (ward, store) = (FakeWard(), MemoryStore())
    let session = try await ward.signIn("ada", store)
    store.full = true
    await #expect(throws: CocoaError.self) { try await session.accessToken(forceRefresh: true) }
    #expect(try await session.accessToken() == "access-ada-2")
    try await session.logout()
    #expect(await ward.ended == ["ada"])
}

@Test func keepsTheRefreshTokenOfALocalWard() async throws {
    let tokens = try await FakeWard().client(URL(string: "http://127.0.0.1:8080")!).login(.init(identifier: "ada"))
    #expect(tokens.refreshToken == "ada-1")
}
