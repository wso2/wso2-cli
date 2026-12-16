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

package auth_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	keyring "github.com/zalando/go-keyring"

	"github.com/wso2/wso2-cli/internal/auth"
	"github.com/wso2/wso2-cli/internal/auth/fakeagentmanager"
	"github.com/wso2/wso2-cli/internal/auth/session"
	"github.com/wso2/wso2-cli/internal/contexts"
	"github.com/wso2/wso2-cli/internal/modules"
	"github.com/wso2/wso2-cli/sdk/problem"
)

const (
	basicUsername = "admin"
	// basicPassword is the canary: no refusal, log or grant may carry it.
	basicPassword    = "canary-am-password-91c3"
	basicPasswordVar = "AM_PASSWORD"
	amAudience       = "agent-management"
)

// basicBroker is the broker a command under a basic context builds, against
// a fake Agent Manager, with the password stored as choreo login stores it.
func basicBroker(t *testing.T, am *fakeagentmanager.Server) *auth.Broker {
	t.Helper()
	keyring.MockInit()
	root := t.TempDir()
	broker := &auth.Broker{
		Namespace: "am",
		Capabilities: modules.Capabilities{AuthAudiences: []string{amAudience}, AuthScopes: []string{"amp:agent:read"},
			Product: basicProduct(fakeagentmanager.TokenPath)},
		Selection: contexts.Selection{
			Context: contexts.Context{Name: "local-am"},
			Identity: contexts.Account{
				Name: "local-am", Type: contexts.TypeOnprem,
				Auth: contexts.AccountAuth{Kind: contexts.KindBasic, Username: basicUsername, CredentialRef: "local-am"},
				Products: map[string]contexts.Product{
					"am": {Endpoint: am.URL},
				},
				LoginProduct: "am",
			},
		},
		StateRoot:  root,
		HTTPClient: am.Client(),
		Now:        func() time.Time { return acquiredAt },
	}
	storePassword(t, root, session.Password{URL: am.URL, Username: basicUsername, Password: basicPassword})
	return broker
}

func storePassword(t *testing.T, root string, password session.Password) {
	t.Helper()
	if err := (session.Store{StateRoot: root}).SavePassword("local-am", password); err != nil {
		t.Fatalf("SavePassword: %v", err)
	}
}

func amRequest() auth.Request {
	return auth.Request{Audience: amAudience, Scopes: []string{"amp:agent:read"}}
}

func newAM(t *testing.T) *fakeagentmanager.Server {
	t.Helper()
	return fakeagentmanager.New(t, fakeagentmanager.Options{
		Username: basicUsername, Password: basicPassword, Now: func() time.Time { return acquiredAt },
	})
}

func assertNoPassword(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		return
	}
	var denial auth.Denial
	text := err.Error()
	if errors.As(err, &denial) {
		text += " " + denial.Reported().Message + " " + denial.Reported().Recovery + " " + denial.Guidance
	}
	if strings.Contains(text, basicPassword) {
		t.Fatalf("the refusal carries the password: %v", err)
	}
}

func TestABasicContextMintsATokenPerCommandAtAgentManager(t *testing.T) {
	am := newAM(t)
	for range 2 {
		grant, err := basicBroker(t, am).Acquire(amRequest())
		if err != nil {
			t.Fatalf("Acquire returned %v", err)
		}
		if !am.Issued(grant.Token) {
			t.Fatalf("the module was handed a token Agent Manager did not mint: %q", grant.Token)
		}
		if want := acquiredAt.Add(time.Hour); !grant.ExpiresAt.Equal(want) {
			t.Errorf("the grant expires at %s, want %s", grant.ExpiresAt, want)
		}
	}
	if got := am.TokenRequests(); got != 2 {
		t.Fatalf("Agent Manager was asked %d times, want once per command", got)
	}
	if path := am.LastPath(); path != "/api/v1/auth/token" {
		t.Errorf("the token was asked for at %q", path)
	}
}

func TestABasicContextReadsAPasswordVariable(t *testing.T) {
	am := newAM(t)
	broker := basicBroker(t, am)
	broker.Selection.Identity.Auth.CredentialRef = ""
	broker.Selection.Identity.Auth.PasswordVariable = basicPasswordVar
	broker.Credentials = func(name string) (string, bool) { return basicPassword, name == basicPasswordVar }
	if _, err := broker.Acquire(amRequest()); err != nil {
		t.Fatalf("Acquire returned %v", err)
	}
	broker = basicBroker(t, am)
	broker.Selection.Identity.Auth.CredentialRef = ""
	broker.Selection.Identity.Auth.PasswordVariable = basicPasswordVar
	broker.Credentials = func(string) (string, bool) { return "", false }
	_, err := broker.Acquire(amRequest())
	assertCode(t, err, "auth.credential_unavailable")
}

func TestABasicContextHandsItsGatewayTheSameToken(t *testing.T) {
	am := newAM(t)
	broker := basicBroker(t, am)
	broker.Capabilities.Product.Gateway = &modules.GatewayDescriptor{}
	broker.Selection.Identity.Products["am"] = contexts.Product{Endpoint: am.URL,
		Gateway: &contexts.Gateway{Endpoint: "https://gateway.example"}}
	request := amRequest()
	request.Record = contexts.GatewayRecord
	grant, err := broker.Acquire(request)
	if err != nil {
		t.Fatalf("Acquire returned %v", err)
	}
	if !am.Issued(grant.Token) {
		t.Fatal("the gateway was handed a token Agent Manager did not mint")
	}
}

func TestAWrongPasswordIsRefusedNamingTheLogin(t *testing.T) {
	am := newAM(t)
	broker := basicBroker(t, am)
	storePassword(t, broker.StateRoot, session.Password{URL: am.URL, Username: basicUsername, Password: "wrong-" + basicPassword})
	_, err := broker.Acquire(amRequest())
	assertCode(t, err, "auth.credential_unavailable")
	assertNoPassword(t, err)
	var denial auth.Denial
	errors.As(err, &denial)
	if !strings.Contains(denial.Reported().Recovery, "choreo login --context local-am") {
		t.Errorf("the refusal does not name the login: %v", denial.Reported())
	}
}

func TestNoStoredPasswordIsRefusedNamingLoginAndTheVariable(t *testing.T) {
	am := newAM(t)
	broker := basicBroker(t, am)
	if _, err := (session.Store{StateRoot: broker.StateRoot}).Delete("local-am"); err != nil {
		t.Fatal(err)
	}
	_, err := broker.Acquire(amRequest())
	assertCode(t, err, "auth.login_required")
	var denial auth.Denial
	errors.As(err, &denial)
	reported := denial.Reported().Recovery
	if !strings.Contains(reported, "choreo login --context local-am") || !strings.Contains(reported, "--password-variable") {
		t.Errorf("the refusal does not name both ways in: %v", reported)
	}
	if am.TokenRequests() != 0 {
		t.Error("Agent Manager was asked without a password")
	}
}

func TestAStoredPasswordIsSpentOnlyWhereItWasProved(t *testing.T) {
	am := newAM(t)
	for name, stored := range map[string]session.Password{
		"another url":      {URL: "https://am.elsewhere.example", Username: basicUsername, Password: basicPassword},
		"another username": {URL: am.URL, Username: "root", Password: basicPassword},
	} {
		t.Run(name, func(t *testing.T) {
			broker := basicBroker(t, am)
			storePassword(t, broker.StateRoot, stored)
			before := am.TokenRequests()
			_, err := broker.Acquire(amRequest())
			assertCode(t, err, "auth.login_required")
			if am.TokenRequests() != before {
				t.Error("the password was sent though its binding does not match the context")
			}
		})
	}
}

func TestAgentManagersAnswerIsCheckedBeforeTheModuleGetsIt(t *testing.T) {
	cases := map[string]fakeagentmanager.Options{
		"not a bearer token": {TokenType: "mac"},
		"no access token":    {EmptyToken: true},
		"already expired":    {Lifetime: -time.Minute},
		"no stated lifetime": {Lifetime: 0, NoExpiry: true},
		"a server error":     {Status: http.StatusInternalServerError},
	}
	for name, options := range cases {
		t.Run(name, func(t *testing.T) {
			options.Username, options.Password = basicUsername, basicPassword
			options.Now = func() time.Time { return acquiredAt }
			am := fakeagentmanager.New(t, options)
			_, err := basicBroker(t, am).Acquire(amRequest())
			if err == nil {
				t.Fatal("the answer was handed to the module")
			}
			assertNoPassword(t, err)
		})
	}
}

func TestABasicContextReachesItsLoginProductAlone(t *testing.T) {
	am := newAM(t)
	broker := basicBroker(t, am)
	broker.Namespace = "intg"
	_, err := broker.Acquire(amRequest())
	assertCode(t, err, "auth.product_not_configured")
	if !strings.Contains(err.Error(), "basic") {
		t.Errorf("the refusal does not name the kind: %v", err)
	}
}

func TestABasicContextRefusesAPlaintextRedirect(t *testing.T) {
	am := fakeagentmanager.New(t, fakeagentmanager.Options{
		Username: basicUsername, Password: basicPassword, RedirectTo: "http://am.example.test/api/v1/auth/token",
	})
	_, err := basicBroker(t, am).Acquire(amRequest())
	if err == nil {
		t.Fatal("a redirect to plain http off loopback was followed")
	}
	assertNoPassword(t, err)
}

func TestABasicContextFollowsNoRedirectWithThePassword(t *testing.T) {
	other := newAM(t)
	am := fakeagentmanager.New(t, fakeagentmanager.Options{
		Username: basicUsername, Password: basicPassword, RedirectTo: other.URL + fakeagentmanager.TokenPath,
	})
	_, err := basicBroker(t, am).Acquire(amRequest())
	if err == nil {
		t.Fatal("a redirect to another loopback port was followed")
	}
	assertNoPassword(t, err)
	if other.TokenRequests() != 0 {
		t.Fatal("the password followed the redirect")
	}
}

func assertCode(t *testing.T, err error, code string) {
	t.Helper()
	var reported problem.Problem
	var denial auth.Denial
	switch {
	case errors.As(err, &denial):
		reported = denial.Problem
	case errors.As(err, &reported):
	default:
		t.Fatalf("err = %v, want %s", err, code)
	}
	if reported.Code != code {
		t.Fatalf("code = %s (%v), want %s", reported.Code, err, code)
	}
}

func TestATokenThatExpiresWhileItIsFetchedIsRefused(t *testing.T) {
	am := fakeagentmanager.New(t, fakeagentmanager.Options{
		Username: basicUsername, Password: basicPassword, Lifetime: time.Second,
		Now: func() time.Time { return acquiredAt },
	})
	asked := 0
	clock := func() time.Time {
		asked++
		if asked == 1 {
			return acquiredAt
		}
		return acquiredAt.Add(2 * time.Second)
	}
	_, err := auth.MintBasic(context.Background(), am.Client(), auth.BasicTokenURL(am.URL, fakeagentmanager.TokenPath),
		basicUsername, basicPassword, clock)
	assertCode(t, err, "auth.discovery_failed")
}

func TestTheTokenRouteKeepsTheURLsPathPrefix(t *testing.T) {
	am := newAM(t)
	_, _ = auth.MintBasic(context.Background(), am.Client(),
		auth.BasicTokenURL(am.URL+"/agent-manager/", fakeagentmanager.TokenPath), basicUsername, basicPassword,
		func() time.Time { return acquiredAt })
	if path := am.LastPath(); path != "/agent-manager/api/v1/auth/token" {
		t.Fatalf("the token was asked for at %q", path)
	}
}

func TestARejectedPasswordVariableIsNamedToThePersonAlone(t *testing.T) {
	am := newAM(t)
	broker := basicBroker(t, am)
	broker.Selection.Identity.Auth.CredentialRef = ""
	broker.Selection.Identity.Auth.PasswordVariable = basicPasswordVar
	broker.Credentials = func(name string) (string, bool) { return "wrong-" + basicPassword, name == basicPasswordVar }
	_, err := broker.Acquire(amRequest())
	assertCode(t, err, "auth.credential_unavailable")
	var denial auth.Denial
	errors.As(err, &denial)
	if strings.Contains(denial.Problem.Message+denial.Problem.Recovery, basicPasswordVar) {
		t.Errorf("the problem the module receives names the variable: %+v", denial.Problem)
	}
	if !strings.Contains(denial.Reported().Recovery, basicPasswordVar) {
		t.Errorf("the person is not told which variable to set: %+v", denial.Reported())
	}
}

func basicProduct(tokenPath string) *modules.ProductDescriptor {
	return &modules.ProductDescriptor{Audience: modules.AudienceResource, Grant: contexts.GrantExchange,
		Basic: &modules.BasicDescriptor{TokenPath: tokenPath}}
}

func TestAModuleThatDeclaresNoBasicBlockIsRefusedBeforeThePasswordIsSpent(t *testing.T) {
	for name, descriptor := range map[string]*modules.ProductDescriptor{
		"no descriptor":  nil,
		"no basic block": {Audience: modules.AudienceResource, Grant: contexts.GrantExchange},
	} {
		t.Run(name, func(t *testing.T) {
			am := newAM(t)
			broker := basicBroker(t, am)
			broker.Capabilities.Product = descriptor
			_, err := broker.Acquire(amRequest())
			assertCode(t, err, "auth.product_not_configured")
			if !strings.Contains(err.Error(), "basic") {
				t.Errorf("the refusal does not name the kind: %v", err)
			}
			if am.TokenRequests() != 0 {
				t.Fatal("the password was spent at a product that accepts no basic login")
			}
		})
	}
}

func TestABasicContextMintsAtThePathItsModuleDeclares(t *testing.T) {
	const path = "/auth/v2/token"
	product := fakeagentmanager.New(t, fakeagentmanager.Options{
		Username: basicUsername, Password: basicPassword, Now: func() time.Time { return acquiredAt },
		TokenPath: path,
	})
	broker := basicBroker(t, product)
	broker.Namespace = "intg"
	broker.Capabilities.Product = basicProduct(path)
	broker.Selection.Identity.LoginProduct = "intg"
	broker.Selection.Identity.Products = map[string]contexts.Product{"intg": {Endpoint: product.URL}}
	grant, err := broker.Acquire(amRequest())
	if err != nil {
		t.Fatalf("Acquire returned %v", err)
	}
	if !product.Issued(grant.Token) || product.LastPath() != path {
		t.Fatalf("the token was asked for at %q", product.LastPath())
	}
}
