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
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/wso2/wso2-cli/sdk/problem"
)

func agentDeleteRoutes(deleted stubRoute) map[string]stubRoute {
	return map[string]stubRoute{
		"GET " + agentAPI:    {status: http.StatusOK, body: supportAgent},
		"DELETE " + agentAPI: deleted,
	}
}

func deleted(stub *productStub) bool {
	return slices.ContainsFunc(stub.requests(), func(call string) bool { return strings.HasPrefix(call, "DELETE ") })
}

func TestAgentDeleteDeletesWithYes(t *testing.T) {
	stub := newProductStub(t, agentDeleteRoutes(stubRoute{status: http.StatusNoContent}))

	outcome := run(stub.inProject().running("agent", "delete").with("support-agent", "--yes"))

	mustSucceed(t, outcome)
	if !slices.Contains(stub.requests(), "DELETE "+basePath+agentAPI) {
		t.Errorf("called %v, want the delete", stub.requests())
	}
	if state, _ := field(outcome, "state"); state != "deleting" {
		t.Errorf("state = %q, want deleting", state)
	}
	if warnings, _ := field(outcome, "warnings"); warnings != "-" {
		t.Errorf("warnings = %q, want none", warnings)
	}
	if next, _ := field(outcome, "next"); !strings.Contains(next, "choreo am agent list --project demo") {
		t.Errorf("next = %q, want the listing that shows when it is gone", next)
	}
	assertBearer(t, stub)
}

func TestAgentDeleteReportsTheWarningsAgentManagerAnswers(t *testing.T) {
	stub := newProductStub(t, agentDeleteRoutes(stubRoute{status: http.StatusOK, body: `{"warnings":[` +
		`{"code":"AGENT_IDENTITY_OUTSIDE_PIPELINE","message":"Delete the agent identity by hand",` +
		`"environments":["staging"]}]}`}))

	outcome := run(stub.inProject().running("agent", "delete").with("support-agent", "--yes"))

	mustSucceed(t, outcome)
	if warnings, _ := field(outcome, "warnings"); warnings != "Delete the agent identity by hand (staging)" {
		t.Errorf("warnings = %q, want the API's message and environment", warnings)
	}
}

func TestAgentDeleteAsksFirst(t *testing.T) {
	stub := newProductStub(t, agentDeleteRoutes(stubRoute{status: http.StatusNoContent}))

	outcome := run(stub.inProject().running("agent", "delete").with("support-agent"))

	if outcome.Problem == nil || len(outcome.Confirmations) != 1 {
		t.Fatalf("answered %+v with %v, want an unanswered question", outcome.Problem, outcome.Confirmations)
	}
	if question := outcome.Confirmations[0].Question; !strings.Contains(question, "support-agent") ||
		!strings.Contains(question, "demo") {
		t.Errorf("question = %q, want it to name the agent and the project", question)
	}
	if deleted(stub) {
		t.Error("the agent was deleted without an answer")
	}
}

func TestAgentDeleteRefusesAnUnknownAgentBeforeAsking(t *testing.T) {
	stub := newProductStub(t, map[string]stubRoute{})

	outcome := run(stub.inProject().running("agent", "delete").with("nobody"))

	refusal := mustRefuse(t, outcome, "am.not_found", problem.CategoryNotFound)
	if !strings.Contains(refusal.Recovery, "choreo am agent list --project demo") {
		t.Errorf("recovery = %q, want the agent listing", refusal.Recovery)
	}
	if len(outcome.Confirmations) != 0 || deleted(stub) {
		t.Errorf("asked %v and called %v, want neither", outcome.Confirmations, stub.requests())
	}
}

func TestAgentDeleteNeedsAProject(t *testing.T) {
	stub := newProductStub(t, agentDeleteRoutes(stubRoute{status: http.StatusNoContent}))

	outcome := run(invocation{context: stub.recording(), access: granted()}.running("agent", "delete").
		with("support-agent", "--yes"))

	refusal := mustRefuse(t, outcome, "am.project_required", problem.CategoryUsage)
	if !strings.Contains(refusal.Recovery, "--project") {
		t.Errorf("recovery = %q, want --project", refusal.Recovery)
	}
	if len(stub.requests()) != 0 {
		t.Errorf("called %v, want nothing", stub.requests())
	}
}

func TestAgentDeleteNamesARefusedDelete(t *testing.T) {
	stub := newProductStub(t, agentDeleteRoutes(stubRoute{status: http.StatusConflict,
		body: `{"message":"agent is the source of a published agent kind","code":"CONFLICT"}`}))

	outcome := run(stub.inProject().running("agent", "delete").with("support-agent", "--yes"))

	refusal := mustRefuse(t, outcome, "am.call_failed", problem.CategoryUsage)
	if !strings.Contains(refusal.Message, "agent kind") {
		t.Errorf("message = %q, want the API's words", refusal.Message)
	}
}
