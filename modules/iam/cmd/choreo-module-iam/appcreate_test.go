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
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wso2/wso2-cli/sdk/module"
	"github.com/wso2/wso2-cli/sdk/testkit"
)

const twoProjectUnits = `{"totalResults":2,"organizationUnits":[
	{"id":"ou-shop","handle":"shop","name":"Shop"},
	{"id":"ou-bank","handle":"bank","name":"Bank"}]}`

const twoProjects = `{"projects":[{"id":"p-shop","name":"shop","handle":"shop"},
	{"id":"p-bank","name":"bank","handle":"bank"}]}`

const createdBackendApp = `{"id":"app-1","name":"hello-client","type":"m2m",
	"inboundAuthConfig":[{"type":"oauth2","config":{"clientId":"cid-1","clientSecret":"s3cret"}}]}`

func runApps(server string, project string, command []string, arguments ...string) testkit.Outcome {
	return testkit.Run(context.Background(), moduleOptions(), commands().Commands(), testkit.Invocation{
		Command:   command,
		Arguments: arguments,
		Context:   module.Context{Name: "c1", Endpoint: server, Project: project},
		Access:    &testkit.Access{Token: "brokered-token"},
	})
}

func TestAppCreateMakesABackendClientInTheContextsProjectByIdAndShowsItsSecretOnce(t *testing.T) {
	var captured string
	server := newRoutedStub(t, map[string]route{
		"GET /projects":      {body: twoProjects},
		"POST /applications": {status: http.StatusCreated, body: createdBackendApp},
	}, &captured)

	outcome := runApps(server.URL, "shop", []string{"app", "create"}, "hello-client")
	if outcome.Err != nil || outcome.Problem != nil {
		t.Fatalf("app create failed: err=%v problem=%v", outcome.Err, outcome.Problem)
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(captured), &sent); err != nil {
		t.Fatal(err)
	}
	if sent["projectId"] != "p-shop" || sent["ouId"] != nil || sent["type"] != "m2m" || sent["name"] != "hello-client" {
		t.Fatalf("the create body was %s", captured)
	}
	if !strings.Contains(captured, `"grantTypes":["client_credentials"]`) ||
		!strings.Contains(captured, `"tokenEndpointAuthMethod":"client_secret_basic"`) {
		t.Fatalf("the create body does not ask for a client-credentials client: %s", captured)
	}
	out := renderFields(outcome)
	if !strings.Contains(out, "clientId=cid-1") || !strings.Contains(out, "clientSecret=s3cret") {
		t.Fatalf("the result does not carry the client id and secret:\n%s", out)
	}
	assertEndsWithNext(t, outcome)
}

func TestAppCreateWritesTheSecretToANewFileInsteadOfShowingIt(t *testing.T) {
	server := newRoutedStub(t, map[string]route{
		"GET /projects":      {body: twoProjects},
		"POST /applications": {status: http.StatusCreated, body: createdBackendApp},
	}, nil)
	file := filepath.Join(t.TempDir(), "secret")

	outcome := runApps(server.URL, "", []string{"app", "create"}, "hello-client", "--project", "bank",
		"--secret-file", file)
	if outcome.Err != nil || outcome.Problem != nil {
		t.Fatalf("app create failed: err=%v problem=%v", outcome.Err, outcome.Problem)
	}
	if strings.Contains(renderFields(outcome), "s3cret") {
		t.Fatalf("the secret was shown although --secret-file was given:\n%s", renderFields(outcome))
	}
	data, err := os.ReadFile(file)
	if err != nil || strings.TrimSpace(string(data)) != "s3cret" {
		t.Fatalf("the secret file holds %q (%v)", data, err)
	}
	if info, _ := os.Stat(file); info.Mode().Perm() != 0o600 {
		t.Fatalf("the secret file has mode %v, want 0600", info.Mode().Perm())
	}
}

func TestAppCreateRefusesToOverwriteASecretFileAndCreatesNothing(t *testing.T) {
	var captured string
	server := newRoutedStub(t, map[string]route{
		"GET /projects":      {body: twoProjects},
		"POST /applications": {status: http.StatusCreated, body: createdBackendApp},
	}, &captured)
	file := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(file, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	outcome := runApps(server.URL, "shop", []string{"app", "create"}, "hello-client", "--secret-file", file)
	if outcome.Problem == nil || outcome.Problem.Code != "iam.invalid_argument" || captured != "" {
		t.Fatalf("an existing secret file was not refused before creating: %+v, sent %q", outcome.Problem, captured)
	}
}

func TestAppCreateWithAnOUAndNoProjectPlacesItInThatUnit(t *testing.T) {
	var captured string
	server := newRoutedStub(t, map[string]route{
		"GET /organization-units": {body: twoProjectUnits},
		"POST /applications":      {status: http.StatusCreated, body: createdBackendApp},
	}, &captured)
	outcome := runApps(server.URL, "", []string{"app", "create"}, "hello-client", "--ou", "bank")
	if outcome.Problem != nil || !strings.Contains(captured, `"ouId":"ou-bank"`) || strings.Contains(captured, "projectId") {
		t.Fatalf("problem %+v, sent %s", outcome.Problem, captured)
	}
}

func TestAppCreateRefusesAProjectTheDeploymentDoesNotRecord(t *testing.T) {
	server := newRoutedStub(t, map[string]route{"GET /projects": {body: twoProjects}}, nil)
	outcome := runApps(server.URL, "", []string{"app", "create"}, "hello-client", "--project", "nope")
	if outcome.Problem == nil || outcome.Problem.Code != "iam.invalid_argument" {
		t.Fatalf("problem = %+v", outcome.Problem)
	}
}

func TestAppCreateWithNoProjectOnADeploymentOfManyUnitsNamesThem(t *testing.T) {
	server := newRoutedStub(t, map[string]route{
		"GET /organization-units": {body: twoProjectUnits},
	}, nil)
	outcome := runApps(server.URL, "", []string{"app", "create"}, "hello-client")
	if outcome.Problem == nil || !strings.Contains(outcome.Problem.Message, "shop (ou-shop)") {
		t.Fatalf("problem = %+v, want one naming the units", outcome.Problem)
	}
}
