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

package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func secretFile(t *testing.T, content string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// tokenWorld stands up the environment's identity provider and the
// deployment's management routes pointing at it.
func tokenWorld(t *testing.T, answer int, body string) (management *httptest.Server, form *string, user, pass *string) {
	t.Helper()
	form, user, pass = new(string), new(string), new(string)
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oauth2/token" {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		*form = string(raw)
		*user, *pass, _ = r.BasicAuth()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(answer)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(idp.Close)
	management = newRoutedStub(t, map[string]route{
		"GET /applications": {body: `{"totalResults":1,"applications":[
			{"id":"app-1","name":"hello-client","clientId":"cid-1","type":"m2m"}]}`},
		"GET /environments": {body: `{"environments":[{"id":"development","rank":1,
			"gateway":{"id":"gw","name":"gw","baseUrl":"` + idp.URL + `"}}]}`},
	}, nil)
	return management, form, user, pass
}

func TestAppTokenCreateMintsAClientCredentialsTokenBoundToTheResource(t *testing.T) {
	management, form, user, pass := tokenWorld(t, http.StatusOK,
		`{"access_token":"minted","token_type":"Bearer","expires_in":3600}`)
	outcome := runApps(management.URL, "shop", []string{"app", "token", "create"}, "hello-client",
		"--resource", "https://hello.example/api", "--client-secret-file", secretFile(t, "s3cret\n"))
	if outcome.Err != nil || outcome.Problem != nil {
		t.Fatalf("app token create failed: err=%v problem=%v", outcome.Err, outcome.Problem)
	}
	if *form != "grant_type=client_credentials&resource=https%3A%2F%2Fhello.example%2Fapi" {
		t.Fatalf("the token request was %q", *form)
	}
	if *user != "cid-1" || *pass != "s3cret" {
		t.Fatalf("the client authenticated as %q / %q", *user, *pass)
	}
	out := renderFields(outcome)
	if !strings.Contains(out, "token=minted") || !strings.Contains(out, "expiresAt=") {
		t.Fatalf("the result does not carry the token and its expiry:\n%s", out)
	}
}

func TestAppTokenCreateExplainsAnUnknownClientAsAnUndeployedApplication(t *testing.T) {
	management, _, _, _ := tokenWorld(t, http.StatusUnauthorized,
		`{"error":"invalid_client","error_description":"Client authentication failed"}`)
	outcome := runApps(management.URL, "shop", []string{"app", "token", "create"}, "cid-1",
		"--resource", "https://hello.example/api", "--client-secret-file", secretFile(t, "s3cret"))
	if outcome.Problem == nil || outcome.Problem.Code != "iam.token_refused" {
		t.Fatalf("problem = %+v, want iam.token_refused", outcome.Problem)
	}
	if !strings.Contains(outcome.Problem.Message, "invalid_client") ||
		!strings.Contains(outcome.Problem.Recovery, "choreo iam environment deploy development") {
		t.Fatalf("the refusal does not say why or what to run: %+v", outcome.Problem)
	}
}

func TestAppTokenCreateRefusesABadResourceOrSecretFileBeforeCallingAnything(t *testing.T) {
	management, form, _, _ := tokenWorld(t, http.StatusOK, `{}`)
	for _, arguments := range [][]string{
		{"hello-client", "--resource", "not-a-uri", "--client-secret-file", secretFile(t, "s")},
		{"hello-client", "--resource", "https://hello.example", "--client-secret-file", secretFile(t, "")},
		{"hello-client", "--resource", "https://hello.example", "--client-secret-file", "/no/such/file"},
	} {
		outcome := runApps(management.URL, "shop", []string{"app", "token", "create"}, arguments...)
		if outcome.Problem == nil || outcome.Problem.Code != "iam.invalid_argument" {
			t.Errorf("%v: problem = %+v, want iam.invalid_argument", arguments, outcome.Problem)
		}
	}
	if *form != "" {
		t.Fatalf("a refused command still asked for a token: %q", *form)
	}
}

func TestAppTokenCreateRefusesAnEnvironmentWithNoIdentityProviderYet(t *testing.T) {
	management := newRoutedStub(t, map[string]route{
		"GET /applications": {body: `{"applications":[{"id":"a","name":"hello-client","clientId":"cid-1"}]}`},
		"GET /environments": {body: `{"environments":[{"id":"development","rank":1}]}`},
	}, nil)
	outcome := runApps(management.URL, "shop", []string{"app", "token", "create"}, "hello-client",
		"--resource", "https://hello.example", "--client-secret-file", secretFile(t, "s"))
	if outcome.Problem == nil || outcome.Problem.Code != "iam.no_identity_provider" {
		t.Fatalf("problem = %+v, want iam.no_identity_provider", outcome.Problem)
	}
}
