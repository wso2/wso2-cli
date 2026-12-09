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
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wso2/wso2-cli/sdk/module"
	"github.com/wso2/wso2-cli/sdk/testkit"
)

const pipelineAPI = `{"id":"hello-api","projectId":"shop","upstream":{"main":{"url":"https://backend.example"}}}`

// pipelineServer answers the API record and the project pipeline's routes as
// WSO2 Cloud does, recording each call and the last POST body.
func pipelineServer(t *testing.T, stages string, posted *string, calls *[]string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*calls = append(*calls, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v0.9/rest-apis/hello-api":
			_, _ = w.Write([]byte(pipelineAPI))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v0.9/projects/shop/apis/hello-api/deployments":
			_, _ = w.Write([]byte(stages))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v0.9/projects/shop/apis/hello-api/deployments":
			body, _ := io.ReadAll(r.Body)
			*posted = string(body)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"list":[{"gatewayId":"dev-default","deploymentId":"dep-1","status":"DEPLOYING",
				"buildId":"2026-12-09-1","endpointUrl":"https://backend.example"}]}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/undeploy"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"Not Found"}`))
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func runDeploy(server *httptest.Server, arguments ...string) testkit.Outcome {
	return testkit.Run(context.Background(), moduleOptions(), commands().Commands(), testkit.Invocation{
		Command:   []string{"api", "deploy"},
		Arguments: arguments,
		Context:   module.Context{Name: "c1", Endpoint: server.URL},
		Access:    &testkit.Access{Token: "control-plane-token"},
	})
}

func TestApisDeployThroughAProjectPipelineBuildsAndDeploysToTheFirstEnvironmentsDefaultGateway(t *testing.T) {
	var posted string
	var calls []string
	server := pipelineServer(t, `{"list":[
		{"environment":"development","gateways":[
			{"gatewayId":"dev-edge","status":"NOT_DEPLOYED"},
			{"gatewayId":"dev-default","status":"NOT_DEPLOYED","isDefault":true}]},
		{"environment":"production","gateways":[{"gatewayId":"prod-default","isDefault":true}]}]}`, &posted, &calls)

	outcome := runDeploy(server, "hello-api")
	if outcome.Err != nil || outcome.Problem != nil {
		t.Fatalf("api deploy failed: err=%v problem=%v", outcome.Err, outcome.Problem)
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(posted), &sent); err != nil {
		t.Fatalf("the deploy body is not JSON: %v\n%s", err, posted)
	}
	got, _ := json.Marshal(sent)
	want := `{"environment":"development","gateways":[{"gatewayId":"dev-default",` +
		`"parameters":{"productionEndpoint":"https://backend.example"}}]}`
	if string(got) != want {
		t.Fatalf("the deploy body was\n%s\nwant\n%s", got, want)
	}
	if !strings.Contains(strings.Join(calls, "\n"), "POST /api/v0.9/projects/shop/apis/hello-api/deployments?kind=RestApi") {
		t.Fatalf("the deploy did not go through the pipeline route:\n%s", strings.Join(calls, "\n"))
	}
	if out := rendered(outcome); !strings.Contains(out, "dep-1") || !strings.Contains(out, "2026-12-09-1") {
		t.Fatalf("the result does not report the deployment and its build:\n%s", out)
	}
}

func TestApisDeployThroughAPipelineCarriesTheGatewaysAlreadyServingAndTheNamedBuild(t *testing.T) {
	// One environment runs one build of an API, so the deployment refuses a
	// deploy that leaves out a gateway the API already runs on there.
	var posted string
	var calls []string
	server := pipelineServer(t, `{"list":[{"environment":"development","gateways":[
		{"gatewayId":"dev-default","status":"DEPLOYED","isDefault":true},
		{"gatewayId":"dev-edge","status":"NOT_DEPLOYED"}]}]}`, &posted, &calls)

	outcome := runDeploy(server, "hello-api", "--env", "development", "--gateway-id", "dev-edge",
		"--build-id", "2026-12-09-1", "--endpoint-url", "https://other.example")
	if outcome.Err != nil || outcome.Problem != nil {
		t.Fatalf("api deploy failed: err=%v problem=%v", outcome.Err, outcome.Problem)
	}
	var sent struct {
		BuildID  string `json:"buildId"`
		Gateways []struct {
			GatewayID  string `json:"gatewayId"`
			Parameters struct {
				ProductionEndpoint string `json:"productionEndpoint"`
			} `json:"parameters"`
		} `json:"gateways"`
	}
	if err := json.Unmarshal([]byte(posted), &sent); err != nil {
		t.Fatal(err)
	}
	if sent.BuildID != "2026-12-09-1" || len(sent.Gateways) != 2 ||
		sent.Gateways[0].GatewayID != "dev-edge" || sent.Gateways[1].GatewayID != "dev-default" ||
		sent.Gateways[0].Parameters.ProductionEndpoint != "https://other.example" {
		t.Fatalf("the deploy body was %s", posted)
	}
}

func TestApisDeployThroughAPipelineRefusesAnEnvironmentOrGatewayItDoesNotHave(t *testing.T) {
	var posted string
	var calls []string
	server := pipelineServer(t, `{"list":[{"environment":"development","gateways":[
		{"gatewayId":"dev-default","isDefault":true}]}]}`, &posted, &calls)

	for _, testCase := range []struct {
		arguments []string
		names     string
	}{
		{[]string{"hello-api", "--env", "staging"}, "development"},
		{[]string{"hello-api", "--gateway-id", "nope"}, "dev-default"},
	} {
		outcome := runDeploy(server, testCase.arguments...)
		if outcome.Problem == nil {
			t.Fatalf("%v was deployed: %+v", testCase.arguments, outcome.Result)
		}
		if !strings.Contains(outcome.Problem.Recovery, testCase.names) {
			t.Errorf("%v: the recovery %q does not name %s", testCase.arguments, outcome.Problem.Recovery, testCase.names)
		}
	}
	if posted != "" {
		t.Fatalf("a refused deploy still posted %s", posted)
	}
}

func TestApisDeployWaitReadsTheDeploymentsUntilTheGatewayReportsDeployed(t *testing.T) {
	waitPollInterval = time.Millisecond
	t.Cleanup(func() { waitPollInterval = 3 * time.Second })
	reads := 0
	var posted string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v0.9/rest-apis/hello-api":
			_, _ = w.Write([]byte(pipelineAPI))
		case r.Method == http.MethodGet:
			reads++
			status := "DEPLOYING"
			if reads > 2 {
				status = "DEPLOYED"
			}
			_, _ = w.Write([]byte(`{"list":[{"environment":"development","gateways":[
				{"gatewayId":"dev-default","deploymentId":"dep-1","isDefault":true,"status":"` + status + `"}]}]}`))
		default:
			body, _ := io.ReadAll(r.Body)
			posted = string(body)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"list":[{"gatewayId":"dev-default","deploymentId":"dep-1","status":"DEPLOYING"}]}`))
		}
	}))
	t.Cleanup(server.Close)

	outcome := runDeploy(server, "hello-api", "--wait")
	if outcome.Err != nil || outcome.Problem != nil {
		t.Fatalf("api deploy --wait failed: err=%v problem=%v", outcome.Err, outcome.Problem)
	}
	if posted == "" || !strings.Contains(rendered(outcome), "DEPLOYED") {
		t.Fatalf("--wait did not report the deployed state:\n%s", rendered(outcome))
	}
}

func TestApisUndeployThroughAPipelineUndeploysEachServingGatewayInItsEnvironment(t *testing.T) {
	var posted string
	var calls []string
	server := pipelineServer(t, `{"list":[{"environment":"development","gateways":[
		{"gatewayId":"dev-default","deploymentId":"dep-1","status":"DEPLOYED"},
		{"gatewayId":"dev-edge","status":"NOT_DEPLOYED"}]}]}`, &posted, &calls)

	outcome := testkit.Run(context.Background(), moduleOptions(), commands().Commands(), testkit.Invocation{
		Command:   []string{"api", "undeploy"},
		Arguments: []string{"hello-api"},
		Context:   module.Context{Name: "c1", Endpoint: server.URL},
		Access:    &testkit.Access{Token: "control-plane-token"},
	})
	if outcome.Err != nil || outcome.Problem != nil {
		t.Fatalf("api undeploy failed: err=%v problem=%v", outcome.Err, outcome.Problem)
	}
	want := "POST /api/v0.9/projects/shop/apis/hello-api/deployments/dep-1/undeploy?" +
		"environment=development&gatewayId=dev-default&kind=RestApi"
	if last := calls[len(calls)-1]; last != want {
		t.Fatalf("the last call was\n%s\nwant\n%s", last, want)
	}
}

func TestApisDeployWaitRefusesANonPositiveTimeoutBeforeDeploying(t *testing.T) {
	var posted string
	var calls []string
	server := pipelineServer(t, `{"list":[{"environment":"development","gateways":[
		{"gatewayId":"dev-default","isDefault":true}]}]}`, &posted, &calls)
	outcome := runDeploy(server, "hello-api", "--wait", "--wait-timeout", "0s")
	if outcome.Problem == nil || outcome.Problem.Code != "apim.invalid_argument" || posted != "" {
		t.Fatalf("problem %+v, posted %q", outcome.Problem, posted)
	}
}

func TestApisDeleteRightAfterAnUndeployTreatsTheLaggingDeploymentAsUndeployed(t *testing.T) {
	// Seen on WSO2 Cloud: right after api undeploy the pipeline still lists
	// the deployment, and undeploying it again answers "No active deployment
	// found".
	var posted string
	var calls []string
	server := pipelineServer(t, `{"list":[{"environment":"development","gateways":[
		{"gatewayId":"dev-default","deploymentId":"dep-1","status":"DEPLOYED"}]}]}`, &posted, &calls)
	pipeline := server.Config.Handler
	deleted := false
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/undeploy"):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"code":"404","message":"No active deployment found"}`))
		case r.Method == http.MethodDelete:
			deleted = true
			w.WriteHeader(http.StatusNoContent)
		default:
			pipeline.ServeHTTP(w, r)
		}
	})
	outcome := testkit.Run(context.Background(), moduleOptions(), commands().Commands(), testkit.Invocation{
		Command:   []string{"api", "delete"},
		Arguments: []string{"hello-api", "--yes"},
		Context:   module.Context{Name: "c1", Endpoint: server.URL},
		Access:    &testkit.Access{Token: "control-plane-token"},
	})
	if outcome.Err != nil || outcome.Problem != nil || !deleted {
		t.Fatalf("api delete stopped at an inactive deployment: err=%v problem=%v", outcome.Err, outcome.Problem)
	}
}

func TestApisDeployDeclaresTheShellsCeilingSoWaitIsNotCutShort(t *testing.T) {
	for _, command := range commands().Declare().Commands {
		if strings.Join(command.Path, " ") == "api deploy" {
			if command.TimeoutSeconds != int(deployDeadline.Seconds()) {
				t.Fatalf("api deploy declares %ds, want %s", command.TimeoutSeconds, deployDeadline)
			}
			return
		}
	}
	t.Fatal("api deploy is not declared")
}

func TestApisDeployWaitRefusesATimeoutPastTheDeclaredDeadline(t *testing.T) {
	var posted string
	var calls []string
	server := pipelineServer(t, `{"list":[{"environment":"development","gateways":[
		{"gatewayId":"dev-default","isDefault":true}]}]}`, &posted, &calls)
	outcome := runDeploy(server, "hello-api", "--wait", "--wait-timeout", "26m")
	if outcome.Problem == nil || outcome.Problem.Code != "apim.invalid_argument" || posted != "" {
		t.Fatalf("problem %+v, posted %q", outcome.Problem, posted)
	}
}

func TestApisDeployWaitTimesOutOnAReadThatOutlastsTheWaitTimeout(t *testing.T) {
	posted := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v0.9/rest-apis/hello-api":
			_, _ = w.Write([]byte(pipelineAPI))
		case r.Method == http.MethodGet:
			if posted {
				select {
				case <-r.Context().Done():
				case <-time.After(5 * time.Second):
				}
			}
			_, _ = w.Write([]byte(`{"list":[{"environment":"development","gateways":[
				{"gatewayId":"dev-default","deploymentId":"dep-1","isDefault":true,"status":"DEPLOYED"}]}]}`))
		default:
			posted = true
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"list":[{"gatewayId":"dev-default","deploymentId":"dep-1","status":"DEPLOYING"}]}`))
		}
	}))
	t.Cleanup(server.Close)

	started := time.Now()
	outcome := runDeploy(server, "hello-api", "--wait", "--wait-timeout", "200ms")
	if outcome.Problem == nil || outcome.Problem.Code != "apim.deploy_timeout" {
		t.Fatalf("problem %+v", outcome.Problem)
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("the wait ran %s past a 200ms --wait-timeout", elapsed)
	}
}
