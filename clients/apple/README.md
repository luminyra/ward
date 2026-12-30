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

`appId` 会写入 `X-Ward-App`。`register` 和 `signInWithCode` 支持 `inviteCode`。登录、刷新等公开方法不传用户令牌。默认传输使用独立的临时 Cookie 存储，服务端通过 HttpOnly Cookie 返回刷新凭据时，同一个账号应复用同一客户端执行 `refresh()` 和 `logout()`。可用下文的 WardSession 自动续期，客户端销毁后不能依赖内存 Cookie 继续刷新。

`baseURL` 使用可信 HTTPS 地址，允许路径前缀，只有回环地址允许 HTTP。`accessToken` 在需要认证时读取当前用户的原始访问令牌，不含 `Bearer ` 前缀。不要在应用中嵌入服务密钥。默认传输使用 `URLSession` 并拒绝重定向。测试可注入 `transport`，自定义传输也需拒绝重定向。

`Ward.ClientError` 表示客户端校验或响应格式错误。`Ward.HTTPError` 提供 `status`、`code`、`message`、原始 `details` 和 `retryAfter`。网络错误、取消和解码错误原样抛出。请避免记录完整响应内容。

所有方法见 [API.swift](Sources/LuminyraWard/API.swift)。

## 维护接口

`clients/rpc.json` 是各端共用的用户接口清单。生成器依据 `api/proto` 的 HTTP 绑定和消息定义生成 Swift 方法、请求和响应类型。按 protobuf JSON 约定，64 位整数使用十进制字符串，时间戳使用 RFC 3339 字符串，字节使用 Base64 字符串。

使用 Node.js 在仓库根目录执行以下操作。只检查差异时保留 `--check`，更新 `API.swift` 时去掉该选项。应用构建无须 Node.js。

```sh
tmp=$(mktemp -d)
npm install --prefix "$tmp" --ignore-scripts protobufjs@8
NODE_PATH="$tmp/node_modules" node clients/apple/Tools/generate.cjs --check
```

在 Luminyra 工作区中，从本仓库根目录通过 `tug dev run -only ward -- swift test -j 2` 验证，远端需已配置 Swift 6.2。测试使用模拟传输，不访问真实用户数据。

## 登录会话与自动续期

每次登录使用独立的 `WardClient`，完成二次认证后，把登录返回的 `Ward.Tokens` 交给会话。

```swift
let session = try WardSession(client: loginClient, tokens: tokens)
let profileClient = try WardClient(baseURL: baseURL, appId: appId, accessToken: session.provider)
let profile = try await profileClient.getProfile()
```

`session.provider` 可直接用于其他中台的用户端 HTTP 客户端。每次请求前检查有效期，默认提前 60 秒续期，并发刷新共享一次请求。未提供到期时间时会立即刷新。需主动轮换时使用 `try await session.accessToken(forceRefresh: true)`。SDK 不会自动重放业务请求。

刷新返回 401 后必须重新登录。长连接建议使用 `session.connectionProvider`，凭据失效或退出时返回 nil 让连接停止重试，网络异常仍抛出。切换账号时先关闭连接和队列，再 `try await session.logout()`。退出立即使本地令牌失效，等待进行中的刷新结束再撤销最新凭据，即使远端退出失败也不能复用旧会话。
