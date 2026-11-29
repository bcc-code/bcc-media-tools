package main

import (
	apiv1 "bcc-media-tools/api/v1"
	"cmp"
	"fmt"
	"net/http"
	"os"

	"connectrpc.com/connect"
)

// EmailHeader is added by the Proxy server
//
// The server handles all authentication, so we can trust that the email is authenticated,
// and we can use it to look up permissions.
const EmailHeader = "x-token-user-email"

// emailFrom returns the caller's email: DEBUG_AUTH_EMAIL when set (local
// development), otherwise the header the proxy adds.
func emailFrom(h http.Header) string {
	return cmp.Or(os.Getenv("DEBUG_AUTH_EMAIL"), h.Get(EmailHeader))
}

// requirePerm authenticates the caller and checks allowed against their
// permissions (nil allows any signed-in caller). The returned permissions
// carry the caller's email.
func requirePerm(req connect.AnyRequest, allowed func(*apiv1.Permissions) bool) (*apiv1.Permissions, error) {
	email := emailFrom(req.Header())
	if email == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("missing email header"))
	}
	perms := PermissionsForEmail(email)
	if allowed != nil && !allowed(perms) {
		return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf("not authorized"))
	}
	return perms, nil
}

// requireEditorial authenticates the caller and checks they have at least the
// given editorial role (see apiv1.EditorialRole). Returns the email.
func requireEditorial(req connect.AnyRequest, role apiv1.EditorialRole) (string, error) {
	email := emailFrom(req.Header())
	if email == "" {
		return "", connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("missing email header"))
	}
	if PermissionsForEmail(email).EditorialRole() < role {
		return "", connect.NewError(connect.CodePermissionDenied, fmt.Errorf("not authorized: needs the %s editorial role", editorialRoleNames[role]))
	}
	return email, nil
}

// requireMembers is requireEditorial(editor) plus the members permission:
// what looking people up in BCC Members needs.
func requireMembers(req connect.AnyRequest) (string, error) {
	email, err := requireEditorial(req, apiv1.EditorialEditor)
	if err != nil {
		return "", err
	}
	if !PermissionsForEmail(email).CanLookUpMembers() {
		return "", connect.NewError(connect.CodePermissionDenied, fmt.Errorf("not authorized: needs the members permission"))
	}
	return email, nil
}

var editorialRoleNames = map[apiv1.EditorialRole]string{
	apiv1.EditorialReviewer: "reviewer",
	apiv1.EditorialEditor:   "editor",
	apiv1.EditorialLive:     "live",
	apiv1.EditorialAdmin:    "admin",
}
