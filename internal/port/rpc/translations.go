package rpc

import (
	"context"
	"embed"
	"io/fs"
	"strings"

	"github.com/luminyra/glot"
	"github.com/luminyra/trans/rpc/mw"
	"github.com/luminyra/ward/internal/application/accounts"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

//go:embed locales
var locales embed.FS

// Translations returns the messages of ward's errors, the gateway's too, in
// every language ward speaks. A request's Accept-Language picks one.
func Translations() (*glot.Bundle, error) {
	files, err := fs.Sub(locales, "locales")
	if err != nil {
		return nil, err
	}
	return glot.Load(glot.Options{Default: "en"}, files)
}

// Language records the language of each call, in which the emails the call
// causes are written.
func Language(messages *glot.Bundle) mw.Server {
	return mw.Server{Unary: func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		header := strings.Join(metadata.ValueFromIncomingContext(ctx, "accept-language"), ",")
		return next(accounts.WithLanguage(ctx, messages.For(header).Language()), req)
	}}
}
