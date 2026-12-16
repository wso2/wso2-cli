// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/wso2/wso2-cli/internal/auth/session"
	"github.com/wso2/wso2-cli/internal/contexts"
	"github.com/wso2/wso2-cli/sdk/problem"
)

// BasicTokenURL is where a product at url mints a token from HTTP Basic: its
// url, path and all, followed by the token path its module declares (ADR
// 0032). The receipt refuses a token path that could name another host or
// climb out of the url's path, so the result stays under url.
func BasicTokenURL(url, tokenPath string) string {
	return strings.TrimRight(url, "/") + tokenPath
}

// basicSource mints a token per command at the login product from a basic
// context's password. The password is read into memory, spent on one
// request, and never reaches the module, a log or a refusal.
type basicSource struct {
	contextName string
	tokenURL    string
	username    string
	password    string
	// fromVariable names the environment variable the password came from,
	// empty when it was stored by choreo login; it decides the recovery.
	fromVariable string
	client       *http.Client
	clock        func() time.Time
}

func (s basicSource) mint(Request, time.Time) (Grant, error) {
	ctx, cancel := context.WithTimeout(context.Background(), grantDeadline)
	defer cancel()
	grant, err := MintBasic(ctx, s.client, s.tokenURL, s.username, s.password, s.clock)
	if errors.Is(err, ErrBasicRejected) {
		return Grant{}, basicRejected(s.contextName, s.fromVariable)
	}
	return grant, err
}

// ErrBasicRejected is the product's 401: the username or password is wrong.
var ErrBasicRejected = errors.New("auth: the product rejected the username or password")

// MintBasic asks the product at tokenURL for a token as username, and returns it
// once it is proved a Bearer token that has not expired by the time it
// arrived. A 401 is ErrBasicRejected for the caller to word; every other
// failure is a refusal of its own. choreo login calls it to prove a password
// before storing it.
func MintBasic(ctx context.Context, client *http.Client, tokenURL, username, password string,
	clock func() time.Time) (Grant, error) {
	now := clock()
	post, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, nil)
	if err != nil {
		return Grant{}, basicUnreachable()
	}
	post.SetBasicAuth(username, password)
	post.Header.Set("Accept", "application/json")
	// Go keeps the Authorization header on a redirect to the same host on
	// another port, or to a subdomain, so the password would follow one.
	unredirected := *client
	unredirected.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	answer, err := unredirected.Do(post)
	if err != nil {
		return Grant{}, basicUnreachable()
	}
	defer func() { _ = answer.Body.Close() }()
	read, err := io.ReadAll(io.LimitReader(answer.Body, grantResponseLimit))
	if err != nil {
		return Grant{}, basicUnreachable()
	}
	switch answer.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return Grant{}, ErrBasicRejected
	default:
		if answer.StatusCode >= 300 && answer.StatusCode < 400 {
			return Grant{}, basicUnusable("redirected the token request, which the shell does not follow " +
				"with a password")
		}
		return Grant{}, basicUnusable(fmt.Sprintf("answered the token request with HTTP %d", answer.StatusCode))
	}
	var issued struct {
		AccessToken string          `json:"access_token"`
		TokenType   string          `json:"token_type"`
		ExpiresIn   optionalSeconds `json:"expires_in"`
	}
	if json.Unmarshal(read, &issued) != nil || issued.AccessToken == "" {
		return Grant{}, basicUnusable("answered the token request without an access token")
	}
	if !strings.EqualFold(issued.TokenType, "Bearer") {
		return Grant{}, basicUnusable("answered the token request with a token that is not a Bearer token")
	}
	expiresAt := time.Time{}
	if facts, err := bearerClaims(issued.AccessToken); err == nil {
		expiresAt = facts.ExpiresAt
	}
	if issued.ExpiresIn > 0 {
		stated := now.Add(time.Duration(int64(issued.ExpiresIn)) * time.Second).UTC()
		if expiresAt.IsZero() || stated.Before(expiresAt) {
			expiresAt = stated
		}
	}
	if expiresAt.IsZero() {
		return Grant{}, basicUnusable("answered the token request with a token that states no lifetime")
	}
	if !expiresAt.After(clock()) {
		return Grant{}, basicUnusable("answered the token request with a token that has already expired")
	}
	return Grant{Token: issued.AccessToken, ExpiresAt: expiresAt}, nil
}

// basicSource reads a basic context's password and returns the source that
// spends it. A stored password is spent only where it was proved: at the url
// and as the username the context names now. Nothing is spent at a product
// whose module does not declare a token path for a basic login.
func (b *Broker) basicSource(request Request) (source, error) {
	name := b.Selection.Context.Name
	loginProduct := b.Selection.Identity.LoginProduct
	if b.Namespace != loginProduct {
		return nil, denial("auth.product_not_configured",
			fmt.Sprintf("the %q context uses the %s login kind, which reaches only its login product, %s, "+
				"and the %q module asked for access", name, contexts.KindBasic, loginProduct, b.namespace()),
			"Select a context that reaches this product.")
	}
	product, recorded := b.Selection.Identity.Products[loginProduct]
	switch {
	case !recorded:
		return nil, denial("auth.product_not_configured",
			fmt.Sprintf("the %q context does not configure the %q product", name, loginProduct),
			"Select a context that reaches it.")
	case !b.Capabilities.Product.AcceptsBasic():
		return nil, denial("auth.product_not_configured",
			fmt.Sprintf("the %q context uses the %s login kind, and the installed %s module does not accept "+
				"one", name, contexts.KindBasic, loginProduct),
			fmt.Sprintf("Install a version of %s that declares a basic login, or log in to it with a context "+
				"of another kind.", loginProduct))
	case request.Record == contexts.APIRecord:
		return nil, denial("auth.invocation_unavailable",
			fmt.Sprintf("the %q context cannot obtain access to an API: its %s login kind reaches the %s "+
				"product alone", name, contexts.KindBasic, loginProduct),
			"Select a context that signs in interactively and reaches the product by the exchange grant.")
	case request.Record == contexts.GatewayRecord && product.Gateway == nil:
		return nil, denial("auth.product_not_configured",
			fmt.Sprintf("the %q context records no gateway for its %q product", name, loginProduct),
			fmt.Sprintf("Run choreo context product add %s --url <url> --gateway <gateway-url> --replace "+
				"--context %s, then retry the command.", loginProduct, name))
	}
	auth := b.Selection.Identity.Auth
	resolved := basicSource{contextName: name, username: auth.Username, client: b.httpClient(), clock: b.now,
		tokenURL: BasicTokenURL(product.Endpoint, b.Capabilities.Product.Basic.TokenPath)}
	if auth.PasswordVariable != "" {
		password, err := b.namedSecret(auth.PasswordVariable, "the "+loginProduct+" password")
		if err != nil {
			return nil, err
		}
		resolved.password, resolved.fromVariable = password, auth.PasswordVariable
		return resolved, nil
	}
	stored, err := session.Store{StateRoot: b.StateRoot}.LoadPassword(auth.CredentialRef)
	if err != nil {
		var reported problem.Problem
		if errors.As(err, &reported) && reported.Code == "auth.login_required" {
			return nil, basicLoginRequired(name, loginProduct)
		}
		return nil, err
	}
	if !stored.BoundTo(product.Endpoint, auth.Username) {
		return nil, basicLoginRequired(name, loginProduct)
	}
	resolved.password = stored.Password
	return resolved, nil
}

func basicLoginRequired(contextName, loginProduct string) Denial {
	return denial("auth.login_required",
		fmt.Sprintf("no password is stored for the %q context at its url and username", contextName),
		fmt.Sprintf("Run choreo login --context %s to store one, or create a context that reads it from the "+
			"environment with choreo context create <name> --login-product %s --url <url> --username <user> "+
			"--password-variable <VARIABLE>.", contextName, loginProduct))
}

func basicRejected(contextName, fromVariable string) Denial {
	message := fmt.Sprintf("the product did not accept the username and password of the %q context", contextName)
	if fromVariable == "" {
		return denial("auth.credential_unavailable", message,
			fmt.Sprintf("Run choreo login --context %s with the current password.", contextName))
	}
	refusal := denial("auth.credential_unavailable", message,
		"Set the credential source this context names to the current password, then retry the command.")
	refusal.Guidance = fmt.Sprintf("Set %s to the current password, then retry the command.", fromVariable)
	return refusal
}

func basicUnusable(what string) Denial {
	return denial("auth.discovery_failed", "the product "+what,
		"Check that the context's url is the product's, and that it serves the token route its module "+
			"declares (the basic login kind is experimental), then retry.")
}

func basicUnreachable() Denial {
	return categorizedDenial(problem.CategoryUnreachable, "auth.discovery_failed",
		"the shell could not reach the product to obtain access for this command",
		"Check that this machine can reach the context's url, then retry.")
}
