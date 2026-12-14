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

// BasicTokenPath is Agent Manager's token route, below its url: HTTP Basic
// in, a Bearer JWT for its own API out. No released Agent Manager serves it
// yet (ADR 0032).
const BasicTokenPath = "/api/v1/auth/token"

// basicSource mints a token per command at Agent Manager from a basic
// context's password. The password is read into memory, spent on one
// request, and never reaches the module, a log or a refusal.
type basicSource struct {
	contextName string
	url         string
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
	grant, err := MintBasic(ctx, s.client, s.url, s.username, s.password, s.clock)
	if errors.Is(err, ErrBasicRejected) {
		return Grant{}, basicRejected(s.contextName, s.fromVariable)
	}
	return grant, err
}

// ErrBasicRejected is Agent Manager's 401: the username or password is wrong.
var ErrBasicRejected = errors.New("auth: Agent Manager rejected the username or password")

// MintBasic asks Agent Manager at url for a token as username, and returns it
// once it is proved a Bearer token that has not expired by the time it
// arrived. A 401 is ErrBasicRejected for the caller to word; every other
// failure is a refusal of its own. choreo login calls it to prove a password
// before storing it.
func MintBasic(ctx context.Context, client *http.Client, url, username, password string,
	clock func() time.Time) (Grant, error) {
	now := clock()
	post, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(url, "/")+BasicTokenPath, nil)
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
// and as the username the context names now.
func (b *Broker) basicSource(request Request) (source, error) {
	name := b.Selection.Context.Name
	if b.Namespace != contexts.BasicProduct {
		return nil, denial("auth.product_not_configured",
			fmt.Sprintf("the %q context uses the %s login kind, which reaches only the %s product, and the %q "+
				"module asked for access", name, contexts.KindBasic, contexts.BasicProduct, b.namespace()),
			"Select a context that reaches this product.")
	}
	product, recorded := b.Selection.Identity.Products[contexts.BasicProduct]
	switch {
	case !recorded:
		return nil, denial("auth.product_not_configured",
			fmt.Sprintf("the %q context does not configure the %q product", name, contexts.BasicProduct),
			"Select a context that reaches it.")
	case request.Record == contexts.APIRecord:
		return nil, denial("auth.invocation_unavailable",
			fmt.Sprintf("the %q context cannot obtain access to an API: its %s login kind reaches the %s "+
				"product alone", name, contexts.KindBasic, contexts.BasicProduct),
			"Select a context that signs in interactively and reaches the product by the exchange grant.")
	case request.Record == contexts.GatewayRecord && product.Gateway == nil:
		return nil, denial("auth.product_not_configured",
			fmt.Sprintf("the %q context records no gateway for its %q product", name, contexts.BasicProduct),
			fmt.Sprintf("Run choreo context product add %s --url <url> --gateway <gateway-url> --replace "+
				"--context %s, then retry the command.", contexts.BasicProduct, name))
	}
	auth := b.Selection.Identity.Auth
	resolved := basicSource{contextName: name, url: product.Endpoint, username: auth.Username, client: b.httpClient(),
		clock: b.now}
	if auth.PasswordVariable != "" {
		password, err := b.namedSecret(auth.PasswordVariable, "the Agent Manager password")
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
			return nil, basicLoginRequired(name)
		}
		return nil, err
	}
	if !stored.BoundTo(product.Endpoint, auth.Username) {
		return nil, basicLoginRequired(name)
	}
	resolved.password = stored.Password
	return resolved, nil
}

func basicLoginRequired(contextName string) Denial {
	return denial("auth.login_required",
		fmt.Sprintf("no password is stored for the %q context at its url and username", contextName),
		fmt.Sprintf("Run choreo login --context %s to store one, or create a context that reads it from the "+
			"environment with choreo context create <name> --login-product %s --url <url> --username <user> "+
			"--password-variable <VARIABLE>.", contextName, contexts.BasicProduct))
}

func basicRejected(contextName, fromVariable string) Denial {
	message := fmt.Sprintf("Agent Manager did not accept the username and password of the %q context", contextName)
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
	return denial("auth.discovery_failed", "Agent Manager "+what,
		"Check that the context's url is an Agent Manager that serves "+BasicTokenPath+
			" (the basic login kind is experimental), then retry.")
}

func basicUnreachable() Denial {
	return categorizedDenial(problem.CategoryUnreachable, "auth.discovery_failed",
		"the shell could not reach Agent Manager to obtain access for this command",
		"Check that this machine can reach the context's url, then retry.")
}
