package rpc

import (
	"time"

	appv1 "github.com/luminyra/ward/api/gen/go/ward/app/v1"
	"github.com/luminyra/ward/internal/domain/app"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func appToProto(a *app.App) *appv1.App {
	origins := a.AllowedOrigins()
	allowed := make([]string, len(origins))
	for i, o := range origins {
		allowed[i] = string(o)
	}
	links := a.EmailLinks()
	return &appv1.App{
		AppId: a.ID().String(), Name: a.Name(), AllowedOrigins: allowed, CreateTime: timestamppb.New(a.CreatedAt()),
		VerifyEmailUrl: string(links.VerifyEmail), ResetPasswordUrl: string(links.ResetPassword),
		ChangeEmailUrl: string(links.ChangeEmail),
	}
}

func secretKeyToProto(k *app.SecretKey) *appv1.SecretKey {
	return &appv1.SecretKey{
		KeyId: k.ID().String(), Hint: k.Hint(), CreateTime: timestamppb.New(k.CreatedAt()), RevokeTime: optionalTime(k.RevokedAt()),
	}
}

func optionalTime(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}
