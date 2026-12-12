package port

import "context"

// Template names an email ward sends to users.
type Template string

const (
	// VerifyEmailMail carries a link that confirms the address.
	VerifyEmailMail Template = "verify_email"
	// AccountExistsMail tells the owner of an address that someone tried
	// to register it again.
	AccountExistsMail Template = "account_exists"
	// ResetPasswordMail carries a link that sets a new password.
	ResetPasswordMail Template = "reset_password"
	// PasswordChangedMail confirms a password reset.
	PasswordChangedMail Template = "password_changed"
)

// Mail is one email to one user.
type Mail struct {
	Template Template
	To       string
	AppName  string
	// Link is the full URL with its token, for the templates that have one.
	Link string
}

// Mailer queues mail. Inside a Transactor's transaction the mail is sent
// only if the transaction commits.
type Mailer interface {
	Send(ctx context.Context, m Mail) error
}
