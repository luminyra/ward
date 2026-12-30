package ward

import (
	"maps"
	"slices"
	"strings"

	"github.com/luminyra/seal/pass"
	"google.golang.org/grpc/metadata"
)

// GatewayHeaders are the headers in which a gateway, such as quay or pier,
// passes on the identity it signed. An HTTP-to-gRPC gateway of a service
// forwards them, so that Verifier.Authenticate reads them from the call's
// metadata.
var GatewayHeaders = []string{
	pass.HeaderIssuer, pass.HeaderSubject, pass.HeaderApp, pass.HeaderSession, pass.HeaderDevice,
	pass.HeaderPlatform, pass.HeaderRoles, pass.HeaderOrg, pass.HeaderOrgRoles, pass.HeaderScopes,
	pass.HeaderAuthMethod, pass.HeaderClientIP, pass.HeaderSignature,
}

// MetadataCarrier adapts gRPC metadata, whose keys are lower case, to a
// pass.Carrier, so that Verifier.ReadIdentity and pass read and write a
// signed identity in it. A key present more than once gets its values
// joined by line feeds, which pass refuses, so a repeated header fails.
type MetadataCarrier metadata.MD

// Get returns the value of name.
func (m MetadataCarrier) Get(name string) string {
	return strings.Join(metadata.MD(m).Get(name), "\n")
}

// Set replaces the values of name.
func (m MetadataCarrier) Set(name, value string) { metadata.MD(m).Set(name, value) }

// Del removes name.
func (m MetadataCarrier) Del(name string) { metadata.MD(m).Delete(name) }

// Keys returns the names present, in lower case.
func (m MetadataCarrier) Keys() []string { return slices.Collect(maps.Keys(m)) }
