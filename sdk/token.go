package ward

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/luminyra/seal"
)

// NewVerifier returns a verifier of the access tokens that ward gives the
// app. issuer is ward's public URL, as its issuer setting says, and appID the
// app's ID, which the tokens carry as their audience. The keys are fetched
// when first needed, cached, and fetched again as ward rotates them.
//
// Its HTTP and Authenticate methods guard a net/http handler or a gRPC
// service, after which FromContext says who is calling.
func NewVerifier(issuer, appID string) (*seal.Verifier, error) {
	return seal.NewVerifier(seal.VerifierConfig{
		Issuer:   issuer,
		Audience: []string{appID},
		// The keys of access tokens alone, so that no ID token passes for one.
		Keys: seal.JWKS(strings.TrimSuffix(issuer, "/")+"/.well-known/jwks.json", seal.JWKSConfig{}),
	})
}

// Identity is who an access token is of.
type Identity struct {
	// UserID is the user's ID, the key of an app's own data about them.
	UserID string
	// SessionID names the session, as session.ended does.
	SessionID string

	// The user's address, number and username, empty without one. ward lets
	// users sign in before they verify, so check the flags where it matters.
	Email         string
	EmailVerified bool
	Username      string
	Phone         string
	PhoneVerified bool

	// DeviceID and Platform are those of the session, as its client told.
	DeviceID string
	Platform string

	// Roles are the user's in the app. OrganizationID names the organization
	// the session speaks for, and OrganizationRoles the user's roles in it.
	Roles             []string
	OrganizationID    string
	OrganizationRoles []string
}

// FromContext returns who the verified token of a request is of. It reports
// false when the request was not verified.
func FromContext(ctx context.Context) (Identity, bool) {
	claims, ok := seal.FromContext(ctx)
	if !ok {
		return Identity{}, false
	}
	return IdentityOf(claims), true
}

// IdentityOf returns who verified claims are of.
func IdentityOf(c *seal.Claims) Identity {
	id := Identity{UserID: c.Subject}
	// A claim that is absent, as ward leaves out what a user has not, leaves
	// its field empty.
	for name, field := range map[string]any{
		"sid": &id.SessionID, "email": &id.Email, "email_verified": &id.EmailVerified,
		"preferred_username": &id.Username, "phone_number": &id.Phone, "phone_number_verified": &id.PhoneVerified,
		"device_id": &id.DeviceID, "platform": &id.Platform, "roles": &id.Roles,
		"org_id": &id.OrganizationID, "org_roles": &id.OrganizationRoles,
	} {
		if raw, ok := c.Raw[name]; ok {
			_ = json.Unmarshal(raw, field) // a claim of another type stays empty
		}
	}
	return id
}
