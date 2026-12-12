// Package port declares the outside capabilities the user use cases need.
package port

import "context"

// PasswordHasher turns a password that meets the policy into a stored hash.
type PasswordHasher interface {
	Hash(ctx context.Context, password string) (string, error)
}
