package bmm

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
)

// TokenSource gets BMM access tokens from Auth0 with client credentials,
// cached and refreshed before they expire. BMM_DEBUG_TOKEN, when set, is used
// as is.
func TokenSource(authBaseURL, clientID, clientSecret, audience string) oauth2.TokenSource {
	if token := os.Getenv("BMM_DEBUG_TOKEN"); token != "" {
		fmt.Printf("WARNING: Using DEBUG token. Expired token will not be automatically refreshed\n")
		return oauth2.StaticTokenSource(&oauth2.Token{AccessToken: token})
	}
	cfg := clientcredentials.Config{
		ClientID:       clientID,
		ClientSecret:   clientSecret,
		TokenURL:       strings.TrimRight(authBaseURL, "/") + "/oauth/token",
		EndpointParams: url.Values{"audience": {audience}},
		AuthStyle:      oauth2.AuthStyleInParams,
	}
	return cfg.TokenSource(context.Background())
}
