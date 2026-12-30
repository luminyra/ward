import Foundation

/// One login, including one cookie jar. A logged-out session can never be reused.
/// It lives in memory unless `store` is given, for example a `KeychainSessionStore`. Then
/// call `restore` once at launch. A failing store fails the call that needed it.
public actor WardSession {
    private let client: WardClient
    private let organizationId: String?
    private let leeway: TimeInterval
    private var tokens: Ward.Tokens?
    private var pending: (id: UUID, task: Task<Ward.Tokens, Error>)?
    /// The token in the store, and the latest one.
    private var unfinishedLogout: (stored: String?, latest: String?)?
    private let record: SessionRecord?
    private let id: UUID

    /// Starts from a completed login. It replaces the session in `store`, if any.
    public init(client: WardClient, tokens: Ward.Tokens, organizationId: String? = nil,
                leeway: TimeInterval = 60, store: (any WardSessionStore)? = nil) throws {
        guard leeway.isFinite, leeway >= 0 else { throw Ward.ClientError.invalidInput }
        try Self.validate(tokens)
        self.client = client
        self.tokens = tokens
        self.organizationId = organizationId
        self.leeway = leeway
        id = UUID()
        record = try store.map { try SessionRecord($0, client) }
        try record?.change { [id] in
            $0.owner = id
            $0.current = Self.credential(tokens)
            $0.organizationId = organizationId
        }
    }

    private init(client: WardClient, stored: StoredSessions, owner: UUID, leeway: TimeInterval, record: SessionRecord) {
        self.client = client
        tokens = .init(refreshToken: stored.current?.token)
        organizationId = stored.organizationId
        self.leeway = leeway
        id = owner
        self.record = record
    }

    /// Resumes the stored session after a launch. Nil means that the user has to sign in:
    /// nothing was stored, or ward refused it. Other failures keep it stored and throw, so
    /// call again. Also completes sign-outs that did not reach ward. Use a new client.
    public static func restore(client: WardClient, leeway: TimeInterval = 60,
                               store: any WardSessionStore) async throws -> WardSession? {
        guard leeway.isFinite, leeway >= 0 else { throw Ward.ClientError.invalidInput }
        let record = try SessionRecord(store, client)
        let stored = try record.read()
        var session: WardSession?
        if let owner = stored.owner, stored.current?.usable == true {
            let resumed = WardSession(client: client, stored: stored, owner: owner, leeway: leeway, record: record)
            do {
                _ = try await resumed.accessToken(forceRefresh: true)
                session = resumed
            } catch let error as Ward.HTTPError where error.status == 401 {}
        }
        _ = try await finishLogout(client: client, store: store)
        return session
    }

    /// Retries sign-outs that did not reach ward, for example when online again. False if some remain.
    @discardableResult
    public static func finishLogout(client: WardClient, store: any WardSessionStore) async throws -> Bool {
        let record = try SessionRecord(store, client)
        for credential in try record.read().signedOut {
            if credential.usable {
                do { _ = try await client.logout(.init(refreshToken: credential.token)) }
                catch is CancellationError { throw CancellationError() }
                catch { return false }
            }
            try record.change { $0.signedOut.removeAll { $0.token == credential.token } }
        }
        return true
    }

    private static func credential(_ tokens: Ward.Tokens) -> StoredSessions.Credential? {
        tokens.refreshToken.map { .init(token: $0, expiresAt: date(tokens.refreshTokenExpireTime)) }
    }

    private static func expiration(_ tokens: Ward.Tokens) -> Date? { date(tokens.accessTokenExpireTime) }

    private static func date(_ value: String?) -> Date? {
        guard let string = value else { return nil }
        let parser = ISO8601DateFormatter()
        if let date = parser.date(from: string) { return date }
        parser.formatOptions.insert(.withFractionalSeconds)
        return parser.date(from: string)
    }

    private static func validate(_ value: Ward.Tokens) throws {
        guard let token = value.accessToken, value.secondFactor == nil,
              value.accessTokenExpireTime == nil || expiration(value) != nil else {
            throw Ward.ClientError.invalidToken
        }
        try validateUserToken(token)
    }

    /// A provider for any Luminyra user client. Expiration is checked on every use.
    public nonisolated var provider: Ward.AccessToken { { try await self.accessToken() } }

    /// Reconnecting sockets interpret nil as a permanent sign-in failure.
    public nonisolated var connectionProvider: Ward.AccessToken {
        {
            do { return try await self.accessToken() }
            catch Ward.ClientError.invalidToken { return nil }
            catch let error as Ward.HTTPError where error.status == 401 { return nil }
        }
    }

    public func accessToken(forceRefresh: Bool = false) async throws -> String {
        try Task.checkCancellation()
        guard let current = tokens else { throw Ward.ClientError.invalidToken }
        if !forceRefresh, pending == nil, let token = current.accessToken,
           let expiry = Self.expiration(current), expiry.timeIntervalSinceNow > leeway {
            return token
        }
        let refresh = pending ?? (id: UUID(), task: Task { [client, organizationId] in
            let updated = try await client.refresh(.init(refreshToken: current.refreshToken,
                                                         organizationId: organizationId))
            try Self.validate(updated)
            guard let expiry = Self.expiration(updated), expiry > Date() else {
                throw Ward.ClientError.invalidToken
            }
            return updated
        })
        pending = refresh
        do {
            let result = try await refresh.task.value
            guard tokens != nil else { throw Ward.ClientError.invalidToken }
            if pending?.id == refresh.id {
                tokens = result
                pending = nil
                // The old refresh token is spent, so store the new one before anyone gets the session.
                try record?.change { [id] in
                    if $0.owner == id { $0.current = Self.credential(result) }
                }
            }
            try Task.checkCancellation()
            guard let token = tokens?.accessToken else { throw Ward.ClientError.invalidToken }
            return token
        } catch {
            if pending?.id == refresh.id {
                pending = nil
                // Ward refuses a refresh for good with 401 only. A 403 is a wrong setup.
                if (error as? Ward.HTTPError)?.status == 401 { try? clear() }
            }
            throw error
        }
    }

    /// Revoke locally first. Let any in-flight rotation finish before revoking the latest cookie.
    /// If ward cannot be reached this throws. The session stays signed out here, after a launch
    /// too. Call it again, or `finishLogout` or `restore` if there is a store.
    public func logout() async throws {
        if let current = tokens {
            tokens = nil
            let leaving = Self.credential(current)
            // If this fails, revoking the session makes a stored token useless as well.
            // Ward ends a session by any of its tokens, so a rotation still in flight does not matter.
            try? record?.change { [id] in
                if $0.owner == id { $0.forgetCurrent() }
                $0.signedOut = Array(($0.signedOut + [leaving].compactMap { $0 }).filter(\.usable).suffix(8))
            }
            unfinishedLogout = (leaving?.token, current.refreshToken)
            let rotation = pending?.task
            pending = nil
            if let latest = try? await rotation?.value.refreshToken { unfinishedLogout?.latest = latest }
        }
        guard let (stored, latest) = unfinishedLogout else { return }
        _ = try await client.logout(.init(refreshToken: latest))
        unfinishedLogout = nil
        // What a failing store keeps is revoked, and dropped by the next restore.
        if let stored { try? record?.change { $0.signedOut.removeAll { $0.token == stored } } }
    }

    /// Forget the session here, in the store too, without telling ward.
    public func clear() throws {
        tokens = nil
        pending = nil
        try record?.change { [id] in
            if $0.owner == id { $0.forgetCurrent() }
        }
    }
}
