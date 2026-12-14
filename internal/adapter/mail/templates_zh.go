package mail

import (
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/app"
)

// translated are ward's emails in other languages than English, by the tags
// of the bundle of rpc.Translations.
var translated = map[string]map[accounts.Template]app.MailTemplate{
	"zh-CN": {
		accounts.VerifyEmailMail: {Subject: "请确认你在 {{.AppName}} 的邮箱地址", Text: `你好，

请打开下面的链接，确认你在 {{.AppName}} 的邮箱地址：

{{.Link}}

链接只能使用一次，{{.LinkHours}} 小时后失效。如果你没有注册过，请忽略这封邮件。
`},
		accounts.AccountExistsMail: {Subject: "有人尝试注册 {{.AppName}}", Text: `你好，

有人尝试用这个邮箱地址注册 {{.AppName}}，或把另一个账号改到这个邮箱。该邮箱已经有账号了。

如果是你本人，请直接登录；忘记密码可以重置。如果不是你，请忽略这封邮件，你的账号没有任何变化。
`},
		accounts.ResetPasswordMail: {Subject: "重置你的 {{.AppName}} 密码", Text: `你好，

请打开下面的链接，为 {{.AppName}} 设置新密码：

{{.Link}}

链接只能使用一次，{{.LinkHours}} 小时后失效。如果不是你发起的，请忽略这封邮件，你的密码没有变化。
`},
		accounts.PasswordChangedMail: {Subject: "你的 {{.AppName}} 密码已修改", Text: `你好，

你的 {{.AppName}} 账号密码刚刚被修改，其他设备已退出登录。

如果不是你本人操作，请立即重置密码。
`},
		accounts.ChangeEmailMail: {Subject: "请确认你在 {{.AppName}} 的新邮箱地址", Text: `你好，

请打开下面的链接，把你的 {{.AppName}} 账号换到这个邮箱地址：

{{.Link}}

链接只能使用一次，{{.LinkHours}} 小时后失效。如果不是你发起的，请忽略这封邮件，什么都不会改变。
`},
		accounts.EmailChangeRequestedMail: {Subject: "{{.AppName}} 收到了更换邮箱的请求", Text: `你好，

有人登录了你的 {{.AppName}} 账号，请求把邮箱换成 {{.NewEmail}}。新邮箱确认之前不会有任何变化。

如果不是你本人操作，请立即修改密码，这会取消该请求。
`},
		accounts.EmailChangedMail: {Subject: "你的 {{.AppName}} 邮箱地址已更换", Text: `你好，

你的 {{.AppName}} 账号现在使用 {{.NewEmail}} 登录，本邮箱不再可用于登录。

如果不是你本人操作，请立即联系 {{.AppName}} 的运营方。
`},
		accounts.VerificationCodeMail: {Subject: "你的 {{.AppName}} 验证码", Text: `你好，

请在 {{.AppName}} 中输入下面的验证码以继续：

{{.Code}}

验证码只能使用一次，{{.CodeMinutes}} 分钟内有效。如果不是你本人操作，请忽略这封邮件。
`},
		accounts.PhoneChangedMail: {Subject: "你的 {{.AppName}} 账号手机号已更换", Text: `你好，

用于登录你的 {{.AppName}} 账号的手机号刚刚被更换。如果不是你本人操作，请登录后改回手机号并修改密码。
`},
		accounts.TwoFactorEnabledMail: {Subject: "{{.AppName}} 账号已开启两步验证", Text: `你好，

现在登录你的 {{.AppName}} 账号时，还需要输入验证器应用中的验证码。如果不是你本人操作，请修改密码并联系客服。
`},
		accounts.TwoFactorDisabledMail: {Subject: "{{.AppName}} 账号已关闭两步验证", Text: `你好，

现在登录你的 {{.AppName}} 账号时，不再需要验证器应用中的验证码。如果不是你本人操作，请修改密码并重新开启两步验证。
`},
		accounts.PasskeyAddedMail: {Subject: "你的 {{.AppName}} 账号新增了通行密钥", Text: `你好，

你的 {{.AppName}} 账号新增了一个通行密钥，之后可以用它直接登录。如果不是你本人操作，请删除它、修改密码并联系客服。
`},
		accounts.PasskeyRemovedMail: {Subject: "你的 {{.AppName}} 账号删除了通行密钥", Text: `你好，

你的 {{.AppName}} 账号删除了一个通行密钥，它不能再用来登录。如果不是你本人操作，请修改密码并联系客服。
`},
		accounts.IdentityLinkedMail: {Subject: "你的 {{.AppName}} 账号连接了新的登录方式", Text: `你好，

一个第三方账号已连接到你的 {{.AppName}} 账号，之后可以用它直接登录。如果不是你本人操作，请解除连接、修改密码并联系客服。
`},
		accounts.IdentityRemovedMail: {Subject: "你的 {{.AppName}} 账号解除了一个登录方式", Text: `你好，

一个第三方账号与你的 {{.AppName}} 账号解除了连接，它不能再用来登录。如果不是你本人操作，请修改密码并联系客服。
`},
		accounts.AccountDeletedMail: {Subject: "你的 {{.AppName}} 账号已删除", Text: `你好，

按照你的请求，你的 {{.AppName}} 账号已删除。
`},
	},
}
