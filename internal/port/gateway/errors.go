package gateway

import (
	"github.com/luminyra/trans"
	"github.com/luminyra/ward/internal/port/rpc"
)

// The gateway's own errors, written with trans.WriteError as problem
// details like the RPCs' errors, so clients parse one format.
var (
	errOriginNotAllowed  = rpc.ErrorDomain.Error(trans.PermissionDenied, "ORIGIN_NOT_ALLOWED", "Origin not allowed.")
	errBrowserCredential = rpc.ErrorDomain.Error(trans.PermissionDenied, "CREDENTIAL_NOT_ALLOWED",
		"Browsers may send only a user's access token.")
	errOriginCheck     = rpc.ErrorDomain.Error(trans.Unavailable, "ORIGIN_CHECK_FAILED", "Origin check failed. Try again later.")
	errSessionBody     = rpc.ErrorDomain.Error(trans.InvalidArgument, "INVALID_BODY", "The request body is too large or not a JSON object.")
	errSessionResponse = rpc.ErrorDomain.Error(trans.Internal, "INTERNAL", "Internal server error.")
)
