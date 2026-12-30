import Foundation

/// One login, including one cookie jar. A logged-out session can never be reused.
public actor WardSession {
    private let client: WardClient
    private let organizationId: String?
    private let leeway: TimeInterval
    private var tokens: Ward.Tokens?
    private var pending: (id: UUID, task: Task<Ward.Tokens, Error>)?

    public init(client: WardClient, tokens: Ward.Tokens, organizationId: String? = nil,
                leeway: TimeInterval = 60) throws {
        guard leeway.isFinite, leeway >= 0 else { throw Ward.ClientError.invalidInput }
        try Self.validate(tokens)
        self.client = client
        self.tokens = tokens
        self.organizationId = organizationId
        self.leeway = leeway
    }

    private static func expiration(_ tokens: Ward.Tokens) -> Date? {
        guard let string = tokens.accessTokenExpireTime else { return nil }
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
            }
            try Task.checkCancellation()
            guard let token = tokens?.accessToken else { throw Ward.ClientError.invalidToken }
            return token
        } catch {
            if pending?.id == refresh.id {
                pending = nil
                if (error as? Ward.HTTPError)?.status == 401 { tokens = nil }
            }
            throw error
        }
    }

    /// Revoke locally first. Let any in-flight rotation finish before revoking the latest cookie.
    public func logout() async throws {
        guard let current = tokens else { return }
        tokens = nil
        let rotation = pending?.task
        pending = nil
        let rotated = try? await rotation?.value
        _ = try await client.logout(.init(refreshToken: rotated?.refreshToken ?? current.refreshToken))
    }
}
