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
	"strings"
	"testing"
)

func init() {
	draftPollInterval = 0
	draftPolls = 3
}

// orgMgtStub answers the environments and their apply as WSO2 Cloud's
// organization management service does, recording each call with its body.
type orgMgtStub struct {
	*httptest.Server
	calls   []string
	dryRun  string
	applied string
}

func newOrgMgtStub(t *testing.T, environments string) *orgMgtStub {
	t.Helper()
	stub := &orgMgtStub{dryRun: `{"dryRun":true,"diff":{"toVersion":"abc1234","summary":{"added":2},
		"changes":[{"key":"resource_server/rs-1","id":"rs-1","name":"hello","resourceType":"resource_server",
			"change":"added","section":"project"},
			{"key":"resource_server/rs-2","id":"rs-2","name":"shared-api","resourceType":"resource_server",
			"change":"added","section":"shared"},
			{"key":"application/a-9","id":"a-9","name":"theirs","change":"added","section":"other"}]}}`,
		applied: `{"gatewayId":"gw-dev","recorded":true,"diff":{"toVersion":"abc1234","summary":{"added":2}}}`}
	stub.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		stub.calls = append(stub.calls, r.Method+" "+r.URL.RequestURI()+" "+string(body))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/environments":
			_, _ = w.Write([]byte(environments))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/apply"):
			if strings.Contains(string(body), `"dryRun":true`) {
				_, _ = w.Write([]byte(stub.dryRun))
				return
			}
			_, _ = w.Write([]byte(stub.applied))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"no such route"}`))
		}
	}))
	t.Cleanup(stub.Close)
	return stub
}

const twoEnvironments = `{"environments":[
	{"id":"production","name":"Production","rank":2},
	{"id":"development","name":"Development","rank":1,
		"gateway":{"id":"gw-dev","name":"widp-dp-org-development","baseUrl":"https://dev-idp.example/"},
		"applied":{"appliedVersion":"0ld0ld0"}}]}`

func TestEnvironmentListShowsEachEnvironmentInPromotionOrderWithItsIssuer(t *testing.T) {
	stub := newOrgMgtStub(t, twoEnvironments)
	outcome := runApps(stub.URL, "shop", []string{"environment", "list"})
	if outcome.Err != nil || outcome.Problem != nil {
		t.Fatalf("environment list failed: err=%v problem=%v", outcome.Err, outcome.Problem)
	}
	out := renderFields(outcome)
	want := "development\tDevelopment\t0ld0ld0\thttps://dev-idp.example\nproduction\tProduction\t-\t-\n"
	if !strings.Contains(out, want) {
		t.Fatalf("the listing was\n%s\nwant rows\n%s", out, want)
	}
	if stub.calls[0] != "GET /environments?project=shop " {
		t.Fatalf("the environments were read with %q", stub.calls[0])
	}
}

func TestEnvironmentDeployChecksWithADryRunThenAppliesTheProjectsChangesToTheFirstEnvironment(t *testing.T) {
	stub := newOrgMgtStub(t, twoEnvironments)
	outcome := runApps(stub.URL, "shop", []string{"environment", "deploy"})
	if outcome.Err != nil || outcome.Problem != nil {
		t.Fatalf("environment deploy failed: err=%v problem=%v", outcome.Err, outcome.Problem)
	}
	want := []string{
		"GET /environments?project=shop ",
		`POST /environments/development/apply {"version":"latest","dryRun":true,"project":"shop"}`,
		`POST /environments/development/apply {"version":"latest","project":"shop","selection":["resource_server/rs-1"]}`,
	}
	if strings.Join(stub.calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("the calls were\n%s\nwant\n%s", strings.Join(stub.calls, "\n"), strings.Join(want, "\n"))
	}
	out := renderFields(outcome)
	for _, carried := range []string{"recorded=true", "version=abc1234", "changes=resource_server hello (added)\n",
		"https://dev-idp.example/oauth2/token"} {
		if !strings.Contains(out, carried) {
			t.Errorf("the result does not carry %q:\n%s", carried, out)
		}
	}
}

func TestEnvironmentDeployStopsAtAValueTheEnvironmentLacksAndAppliesNothing(t *testing.T) {
	stub := newOrgMgtStub(t, twoEnvironments)
	stub.dryRun = `{"dryRun":true,"diff":{"changes":[
			{"id":"app-x","name":"Admin Console","change":"added","section":"needed"},
			{"id":"app-y","name":"Elsewhere","change":"added","section":"other"}]},
		"missing":{"variables":["APPLICATION__X__CLIENT_ID","APPLICATION__Y__CLIENT_ID"],
		"references":[{"name":"APPLICATION__X__CLIENT_ID","kind":"variable","resourceType":"application",
			"resourceId":"app-x","resourceName":"Admin Console","field":"clientId"},
			{"name":"APPLICATION__Y__CLIENT_ID","kind":"variable","resourceType":"application",
			"resourceId":"app-y","resourceName":"Elsewhere","field":"clientId"}]}}`
	outcome := runApps(stub.URL, "shop", []string{"environment", "deploy"}, "development")
	if outcome.Problem == nil || outcome.Problem.Code != "iam.values_missing" {
		t.Fatalf("problem = %+v, want iam.values_missing", outcome.Problem)
	}
	if !strings.Contains(outcome.Problem.Message,
		"variable APPLICATION__X__CLIENT_ID (used by application Admin Console, field clientId)") {
		t.Fatalf("the refusal does not name the value and its use: %q", outcome.Problem.Message)
	}
	if strings.Contains(outcome.Problem.Message, "APPLICATION__Y") {
		t.Fatalf("the refusal names a value of a resource this project's apply does not send: %q",
			outcome.Problem.Message)
	}
	if len(stub.calls) != 2 {
		t.Fatalf("a deploy missing a value went past the dry run: %v", stub.calls)
	}
}

func TestEnvironmentDeployDryRunAppliesNothing(t *testing.T) {
	stub := newOrgMgtStub(t, twoEnvironments)
	outcome := runApps(stub.URL, "shop", []string{"environment", "deploy"}, "--dry-run")
	if outcome.Err != nil || outcome.Problem != nil || len(stub.calls) != 2 {
		t.Fatalf("problem %+v after %v", outcome.Problem, stub.calls)
	}
	if !strings.Contains(renderFields(outcome), "dryRun=true") {
		t.Fatalf("the result does not say it was a dry run:\n%s", renderFields(outcome))
	}
}

func TestEnvironmentDeploySendsANamedSharedChangeAsASelectionAndNoOtherProjects(t *testing.T) {
	for _, flag := range [][]string{{"--shared", "shared-api"}, {"--include-shared"}} {
		stub := newOrgMgtStub(t, twoEnvironments)
		outcome := runApps(stub.URL, "shop", []string{"environment", "deploy"}, flag...)
		if outcome.Err != nil || outcome.Problem != nil {
			t.Fatalf("%v: problem %+v", flag, outcome.Problem)
		}
		want := `POST /environments/development/apply {"version":"latest","project":"shop",` +
			`"selection":["resource_server/rs-1","resource_server/rs-2"]}`
		if stub.calls[2] != want {
			t.Fatalf("%v: the apply was\n%s\nwant\n%s", flag, stub.calls[2], want)
		}
	}
}

func TestEnvironmentDeployRefusesASharedNameThatIsNotPending(t *testing.T) {
	stub := newOrgMgtStub(t, twoEnvironments)
	outcome := runApps(stub.URL, "shop", []string{"environment", "deploy"}, "--shared", "theirs")
	if outcome.Problem == nil || outcome.Problem.Code != "iam.invalid_argument" ||
		!strings.Contains(outcome.Problem.Message, "shared-api") || len(stub.calls) != 1+draftPolls {
		t.Fatalf("problem %+v after %v", outcome.Problem, stub.calls)
	}
}

func TestEnvironmentDeployWithNoProjectIsRefused(t *testing.T) {
	stub := newOrgMgtStub(t, twoEnvironments)
	outcome := runApps(stub.URL, "", []string{"environment", "deploy"})
	if outcome.Problem == nil || outcome.Problem.Code != "iam.invalid_argument" || len(stub.calls) != 0 {
		t.Fatalf("problem = %+v after calls %v", outcome.Problem, stub.calls)
	}
}

func TestEnvironmentDeployRefusesAnEnvironmentThePipelineDoesNotHave(t *testing.T) {
	stub := newOrgMgtStub(t, twoEnvironments)
	outcome := runApps(stub.URL, "shop", []string{"environment", "deploy"}, "staging")
	if outcome.Problem == nil || !strings.Contains(outcome.Problem.Recovery, "development, production") {
		t.Fatalf("an unknown environment was not refused naming the known ones: %+v", outcome.Problem)
	}
}

func TestEnvironmentDeployCarriesTheServicesOwnRefusal(t *testing.T) {
	// org-mgt-service states its own refusals as {"error": "<message>"}.
	stub := newOrgMgtStub(t, twoEnvironments)
	stub.dryRun = `{"error":"the environment has no gateway"}`
	stub.Config.Handler = wrapStatus(stub.Config.Handler, http.StatusConflict)
	outcome := runApps(stub.URL, "shop", []string{"environment", "deploy"})
	if outcome.Problem == nil || !strings.Contains(outcome.Problem.Message, "the environment has no gateway") {
		t.Fatalf("the service's own words were lost: %+v", outcome.Problem)
	}
}

// wrapStatus answers every apply with status, keeping the stub's body.
func wrapStatus(next http.Handler, status int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/apply") {
			w = statusWriter{ResponseWriter: w, status: status}
		}
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s statusWriter) WriteHeader(int) { s.ResponseWriter.WriteHeader(s.status) }

func (s statusWriter) Write(b []byte) (int, error) {
	s.ResponseWriter.WriteHeader(s.status)
	return s.ResponseWriter.Write(b)
}

func TestEnvironmentDeployOfAProjectWithOnlySharedChangesPointsAtIncludeShared(t *testing.T) {
	stub := newOrgMgtStub(t, twoEnvironments)
	stub.dryRun = `{"dryRun":true,"diff":{"changes":[
		{"id":"rs-1","name":"hello","change":"added","section":"shared"},
		{"id":"a-1","name":"other","change":"updated","section":"other"}]}}`
	outcome := runApps(stub.URL, "shop", []string{"environment", "deploy"})
	if outcome.Problem == nil || outcome.Problem.Code != "iam.nothing_to_deploy" ||
		!strings.Contains(outcome.Problem.Message, "the pending shared changes are hello") ||
		!strings.Contains(outcome.Problem.Recovery, "--shared <name>") || len(stub.calls) != 2 {
		t.Fatalf("problem = %+v after %v", outcome.Problem, stub.calls)
	}
}

func TestEnvironmentDeployReportsAMissingDependencyAndOffersWithDependencies(t *testing.T) {
	stub := newOrgMgtStub(t, twoEnvironments)
	stub.applied = `{"code":"GTW-1032","message":{"defaultValue":"dependency_not_deployed: flow/f-1"}}`
	withoutConflict := stub.Config.Handler
	stub.Config.Handler = wrapRealApply(withoutConflict, http.StatusConflict)
	outcome := runApps(stub.URL, "shop", []string{"environment", "deploy"})
	if outcome.Problem == nil || outcome.Problem.Code != "iam.dependency_not_deployed" ||
		!strings.Contains(outcome.Problem.Message, "flow/f-1") ||
		!strings.Contains(outcome.Problem.Recovery, "--with-dependencies") || len(stub.calls) != 3 {
		t.Fatalf("problem %+v after %v", outcome.Problem, stub.calls)
	}

	stub.calls = nil
	stub.applied = `{"gatewayId":"gw-dev","recorded":true,"diff":{"toVersion":"abc1234"}}`
	stub.Config.Handler = wrapRealApplyUnless(withoutConflict, http.StatusConflict, `"withDependencies":true`)
	retried := runApps(stub.URL, "shop", []string{"environment", "deploy"}, "--with-dependencies")
	if retried.Err != nil || retried.Problem != nil {
		t.Fatalf("the retry failed: err=%v problem=%+v", retried.Err, retried.Problem)
	}
	want := `POST /environments/development/apply {"version":"latest","project":"shop",` +
		`"selection":["resource_server/rs-1"],"withDependencies":true}`
	if stub.calls[2] != want {
		t.Fatalf("the retry sent\n%s\nwant\n%s", stub.calls[2], want)
	}
	if out := renderFields(retried); !strings.Contains(out, "recorded=true") || !strings.Contains(out, "version=abc1234") {
		t.Fatalf("the retry's result was\n%s", out)
	}
}

// wrapRealApply answers the apply that is not a dry run with status.
func wrapRealApply(next http.Handler, status int) http.Handler {
	return wrapRealApplyUnless(next, status, "")
}

// wrapRealApplyUnless answers a real apply with status, except one whose body
// carries accepted.
func wrapRealApplyUnless(next http.Handler, status int, accepted string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(strings.NewReader(string(body)))
		if strings.HasSuffix(r.URL.Path, "/apply") && !strings.Contains(string(body), `"dryRun":true`) &&
			(accepted == "" || !strings.Contains(string(body), accepted)) {
			w = statusWriter{ResponseWriter: w, status: status}
		}
		next.ServeHTTP(w, r)
	})
}

func TestEnvironmentDeployStopsAtAMissingValueNoResourceIsNamedFor(t *testing.T) {
	stub := newOrgMgtStub(t, twoEnvironments)
	stub.dryRun = `{"dryRun":true,"diff":{"changes":[{"id":"rs-1","name":"hello","change":"added","section":"project"}]},
		"missing":{"secrets":["ORPHAN_SECRET"]}}`
	outcome := runApps(stub.URL, "shop", []string{"environment", "deploy"})
	if outcome.Problem == nil || outcome.Problem.Code != "iam.values_missing" ||
		!strings.Contains(outcome.Problem.Message, "secret ORPHAN_SECRET") || len(stub.calls) != 2 {
		t.Fatalf("problem %+v after %v", outcome.Problem, stub.calls)
	}
}
