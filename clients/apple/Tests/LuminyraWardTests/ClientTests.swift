import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
import Testing
import LuminyraWard

private let base = URL(string: "https://gateway.test/api/")!

@Test func requestBinding() async throws {
    let client = try WardClient(baseURL: base, appId: "app", accessToken: { "user" }, transport: { request in
        #expect(request.httpMethod == "POST")
        #expect(request.url?.absoluteString == base.absoluteString + "v1/users:register")
        #expect(request.value(forHTTPHeaderField: "Authorization") == nil)
        #expect(request.value(forHTTPHeaderField: "X-Ward-App") == "app")
        #expect(request.httpShouldHandleCookies)
        let sent = try #require(request.httpBody)
        let object = try JSONSerialization.jsonObject(with: sent) as? NSDictionary
        let expected = try JSONSerialization.jsonObject(with: Data(#"{"inviteCode":"join"}"#.utf8)) as? NSDictionary
        #expect(object == expected)
        return (Data(#"{}"#.utf8), HTTPURLResponse(url: base, statusCode: 200, httpVersion: nil, headerFields: nil)!)
    })
    _ = try await client.register(.init(inviteCode: "join"))
}

@Test func rejectsUnsafeCredentials() async throws {
    #expect(throws: Ward.ClientError.self) {
        _ = try WardClient(baseURL: URL(string: "http://example.test/")!, appId: "app", accessToken: { nil })
    }
    for token in ["", "sk_x", "till_sk_x", "ward_sk_x", "parley_sk_x", "berth_enroll_x", "my-app_enroll_x", "Bearer bad", "x\r\ny"] {
        let client = try WardClient(baseURL: base, appId: "app", accessToken: { token }, transport: { _ in
            Issue.record("Unexpected network call")
            throw CancellationError()
        })
        await #expect(throws: Ward.ClientError.self) {
            _ = try await client.getProfile()
        }
    }
}

@Test func errorDetails() async throws {
    let client = try WardClient(baseURL: base, appId: "app", accessToken: { "user" }, transport: { _ in
        let response = HTTPURLResponse(url: base, statusCode: 429, httpVersion: nil, headerFields: ["Retry-After": "7"])!
        return (Data(#"{"details":[{"reason":"RATE_LIMITED"}]}"#.utf8), response)
    })
    do {
        _ = try await client.register(.init(inviteCode: "join"))
        Issue.record("Expected HTTP error")
    } catch let error as Ward.HTTPError {
        #expect(error.code == "RATE_LIMITED")
        #expect(error.status == 429)
        #expect(error.retryAfter == "7")
    }
}

@Test func oneTimeCodeCarriesInvite() async throws {
    let client = try WardClient(baseURL: base, appId: "app", accessToken: { "user" }, transport: { request in
        #expect(request.value(forHTTPHeaderField: "Authorization") == nil)
        #expect(request.value(forHTTPHeaderField: "X-Ward-App") == "app")
        let sent = try #require(request.httpBody)
        let body = try JSONDecoder().decode([String: String].self, from: sent)
        #expect(body == ["challengeId": "c", "code": "123456", "inviteCode": "join"])
        return (Data("{}".utf8), HTTPURLResponse(url: base, statusCode: 200, httpVersion: nil, headerFields: nil)!)
    })
    _ = try await client.signInWithCode(.init(challengeId: "c", code: "123456", inviteCode: "join"))
}

private actor SessionCalls {
    var calls: [String] = []
    func record(_ path: String) { calls.append(path) }
}

@Test func sharedRefreshAndAccountIsolation() async throws {
    let calls = SessionCalls()
    let client = try WardClient(baseURL: base, appId: "app", transport: { request in
        await calls.record(request.url!.lastPathComponent)
        #expect(request.httpShouldHandleCookies)
        #expect(request.value(forHTTPHeaderField: "Authorization") == nil)
        let body = try JSONDecoder().decode(Ward.RefreshRequest.self, from: request.httpBody!)
        #expect(body.organizationId == "org")
        try await Task.sleep(for: .milliseconds(15))
        let updated = Ward.Tokens(accessToken: "updated", accessTokenExpireTime: "2099-11-17T08:00:00.000Z")
        return (try JSONEncoder().encode(updated), HTTPURLResponse(url: base, statusCode: 200, httpVersion: nil, headerFields: nil)!)
    })
    let session = try WardSession(client: client, tokens: .init(accessToken: "old"), organizationId: "org")
    let second = try WardSession(client: WardClient(baseURL: base, appId: "app"),
                                 tokens: .init(accessToken: "other", accessTokenExpireTime: "2099-10-10T01:00:00Z"))
    try await withThrowingTaskGroup(of: String?.self) { group in
        for _ in 0..<20 { group.addTask { try await session.provider() } }
        for try await token in group { #expect(token == "updated") }
    }
    #expect(try await second.accessToken() == "other")
    #expect(await calls.calls == ["sessions:refresh"])
    #expect(try await session.accessToken(forceRefresh: true) == "updated")
    #expect(await calls.calls.count == 2)
}

@Test func rejectedRefreshPermanentlyClearsSession() async throws {
    let calls = SessionCalls()
    let client = try WardClient(baseURL: base, appId: "app", transport: { request in
        await calls.record(request.url!.lastPathComponent)
        return (Data("{}".utf8), HTTPURLResponse(url: base, statusCode: 401, httpVersion: nil, headerFields: nil)!)
    })
    let session = try WardSession(client: client, tokens: .init(accessToken: "old"))
    await #expect(throws: Ward.HTTPError.self) { try await session.accessToken() }
    await #expect(throws: Ward.ClientError.self) { try await session.accessToken() }
    #expect(await calls.calls.count == 1)
}

@Test func logoutDuringRotation() async throws {
    let started = AsyncStream<Void>.makeStream()
    let client = try WardClient(baseURL: base, appId: "app", transport: { request in
        let reply = HTTPURLResponse(url: base, statusCode: 200, httpVersion: nil, headerFields: nil)!
        if request.url?.lastPathComponent == "sessions:logout" {
            let body = try JSONDecoder().decode(Ward.LogoutRequest.self, from: request.httpBody!)
            #expect(body.refreshToken == "rotated")
            return (Data("{}".utf8), reply)
        }
        started.continuation.yield(())
        try await Task.sleep(for: .milliseconds(50))
        let tokens = Ward.Tokens(accessToken: "new", accessTokenExpireTime: "2099-10-10T01:00:00Z", refreshToken: "rotated")
        return (try JSONEncoder().encode(tokens), reply)
    })
    let session = try WardSession(client: client, tokens: .init(accessToken: "old"))
    let pending = Task { try await session.accessToken() }
    for await _ in started.stream { break }
    try await session.logout()
    await #expect(throws: Ward.ClientError.self) { try await pending.value }
    await #expect(throws: Ward.ClientError.self) { try await session.accessToken() }
}

@Test func connectionProviderStopsAfterUnauthorizedAndRejectsServiceKeys() async throws {
    let client = try WardClient(baseURL: base, appId: "app", transport: { _ in
        (Data("{}".utf8), HTTPURLResponse(url: base, statusCode: 401, httpVersion: nil, headerFields: nil)!)
    })
    #expect(throws: Ward.ClientError.self) {
        try WardSession(client: client, tokens: .init(accessToken: "ward_sk_invalid"))
    }
    let session = try WardSession(client: client, tokens: .init(accessToken: "old"))
    #expect(try await session.connectionProvider() == nil)
    #expect(try await session.connectionProvider() == nil)
}
