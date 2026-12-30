# LuminyraWard

Swift 6.2 用户端 SDK，支持 iOS 16、Mac Catalyst 16 和 macOS 13 起的系统。提供登录、注册、个人资料、认证因素、会话、组织和个人机器能力，运行时仅依赖系统框架。

## Swift Package Manager

在应用的 `Package.swift` 中引用相邻仓库，再把产品加入应用目标的依赖列表。

```swift
// Package.dependencies
.package(path: "../ward")

// Target.dependencies
.product(name: "LuminyraWard", package: "ward")
```

远程集成使用仓库根地址 `https://github.com/luminyra/ward.git`，选择已包含此客户端的提交或标签。

## 使用

```swift
import Foundation
import LuminyraWard

func example(baseURL: URL, appId: String, token: @escaping Ward.AccessToken) async throws {
    let client = try WardClient(baseURL: baseURL, appId: appId, accessToken: token)
    let result = try await client.getProfile()
    // 在应用中使用 result
    _ = result
}
```

`appId` 会写入 `X-Ward-App`。`register` 和 `signInWithCode` 支持 `inviteCode`。登录、刷新等公开方法不传用户令牌。默认传输使用独立的临时 Cookie 存储，服务端通过 HttpOnly Cookie 返回刷新凭据时，同一个账号应复用同一客户端执行 `refresh()` 和 `logout()`。登录和刷新返回的 `refreshToken` 就是该 Cookie 中的凭据，请勿记录。可用下文的 WardSession 自动续期和保存登录状态。

`baseURL` 使用可信 HTTPS 地址，允许路径前缀，只有回环地址允许 HTTP。`accessToken` 在需要认证时读取当前用户的原始访问令牌，不含 `Bearer ` 前缀。不要在应用中嵌入服务密钥。默认传输使用 `URLSession` 并拒绝重定向。测试可注入 `transport`，自定义传输也需拒绝重定向。请求超过 30 秒没有收到数据会超时，长轮询另加等待时间。

`Ward.ClientError` 表示客户端校验或响应格式错误。`Ward.HTTPError` 提供 `status`、`code`、`message`、原始 `details` 和 `retryAfter`。网络错误、取消和解码错误原样抛出。请避免记录完整响应内容。

所有方法见 [API.swift](Sources/LuminyraWard/API.swift)。

## 维护接口

[`sdk/contract/rpc.json`](../../sdk/contract/rpc.json) 是各端共用的用户接口清单。生成器依据 `api/proto` 的 HTTP 绑定和消息定义生成 Swift 方法、请求和响应类型。按 protobuf JSON 约定，64 位整数使用十进制字符串，时间戳使用 RFC 3339 字符串，字节使用 Base64 字符串。

三端共用[同一个生成器](../typescript/tool/generate.mjs)。使用 Node.js 在仓库根目录执行以下操作，应用构建无须 Node.js。

```sh
cd sdk/typescript
npm ci
npm run generate
```

在 Luminyra 工作区中，从本仓库根目录通过 `tug dev run -only ward -- swift test -j 2` 验证，远端需已配置 Swift 6.2。测试使用模拟传输，不访问真实用户数据。`sdk/contract/contract.sh swift` 另对真实 ward 运行 `ServerTests`，需要 Docker 和 Go。

## 登录会话与自动续期

每次登录使用独立的 `WardClient`，完成二次认证后，把登录返回的 `Ward.Tokens` 交给会话。

```swift
let session = try WardSession(client: loginClient, tokens: tokens)
let profileClient = try WardClient(baseURL: baseURL, appId: appId, accessToken: session.provider)
let profile = try await profileClient.getProfile()
```

`session.provider` 可直接用于其他中台的用户端 HTTP 客户端。每次请求前检查有效期，默认提前 60 秒续期，并发刷新共享一次请求。未提供到期时间时会立即刷新。需主动轮换时使用 `try await session.accessToken(forceRefresh: true)`。SDK 不会自动重放业务请求。

刷新返回 401 后必须重新登录。长连接建议使用 `session.connectionProvider`，凭据失效或退出时返回 nil 让连接停止重试，网络异常仍抛出。切换账号时先关闭连接和队列，再 `try await session.logout()`。退出立即使本地令牌失效，等待进行中的刷新结束再撤销最新凭据，即使远端退出失败也不能复用旧会话。

远端退出失败时 `logout()` 会抛出错误，再次调用即可重试。

## 重启后保持登录

会话默认只保存在内存中。传入 `store` 后，刷新凭据会存入钥匙串，仅限本机，设备首次解锁后可读。

```swift
let store = KeychainSessionStore()
let session = try WardSession(client: loginClient, tokens: tokens, store: store)

// 应用启动时
let restored = try await WardSession.restore(client: newClient, store: store)
```

`restore` 返回 nil 表示需要重新登录，无法连接 ward 时抛出错误并保留已存的会话。每次轮换都先保存新凭据再交出会话。退出、`clear()`、新的登录，以及刷新返回 401 都会删除已存的会话。未能送达 ward 的退出会单独保存，由 `restore` 或联网后调用的 `WardSession.finishLogout(client:store:)` 完成。iOS 卸载应用不会清除钥匙串，重装后会话仍可恢复，如不需要，请在首次启动时恢复后立即 `logout()`。macOS 应用需要带钥匙串访问组的签名。使用其他存储时请实现 `WardSessionStore`。
