package app

import (
	"context"
	"errors"
	"uuid"
)

// MailTemplate is the subject and text of one of ward's emails, named as
// ward names it. An app may replace any of them with its own.
type MailTemplate struct {
	Name    string
	Subject string
	Text    string
}

var (
	// ErrUnknownMailTemplate reports a name ward has no email by.
	ErrUnknownMailTemplate = errors.New("app: no such mail template")
	// ErrNoMailTemplate reports that the app has not replaced the template.
	ErrNoMailTemplate = errors.New("app: mail template not replaced")
)

// MailTemplateRepository stores the templates apps replaced. They go with
// their app.
type MailTemplateRepository interface {
	// Get fails with ErrNoMailTemplate when the app has none by the name.
	Get(ctx context.Context, appID uuid.UUID, name string) (MailTemplate, error)
	List(ctx context.Context, appID uuid.UUID) ([]MailTemplate, error)
	// Put stores t in place of the app's earlier one of its name.
	Put(ctx context.Context, appID uuid.UUID, t MailTemplate) error
	// Delete does nothing when the app has none by the name.
	Delete(ctx context.Context, appID uuid.UUID, name string) error
}
