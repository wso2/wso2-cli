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
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/wso2/wso2-cli/sdk/module"
	"github.com/wso2/wso2-cli/sdk/problem"
	"github.com/wso2/wso2-cli/sdk/testkit"
)

// laggingDraft answers as WSO2 Cloud does while an IAM write has not reached
// the configuration draft: the first dry runs show before, later ones after.
type laggingDraft struct {
	*httptest.Server
	calls   []string
	lag     int
	before  string
	after   string
	dryRuns int
	delay   time.Duration
}

func newLaggingDraft(t *testing.T, lag int, before, after string) *laggingDraft {
	t.Helper()
	draft := &laggingDraft{lag: lag, before: before, after: after}
	draft.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		draft.calls = append(draft.calls, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/projects":
			_, _ = w.Write([]byte(twoProjects))
		case r.Method == http.MethodGet && r.URL.Path == "/environments":
			_, _ = w.Write([]byte(twoEnvironments))
		case r.Method == http.MethodGet && r.URL.Path == "/applications":
			_, _ = w.Write([]byte(`{"totalResults":1,"applications":[
				{"id":"app-1","name":"hello-client","clientId":"cid-1","type":"m2m"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/resource-servers":
			_, _ = w.Write([]byte(twoResourceServers))
		case r.Method == http.MethodGet && r.URL.Path == "/resource-servers/rs-2/resources":
			_, _ = w.Write([]byte(`{"resources":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/applications":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(createdBackendApp))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/apply"):
			if !strings.Contains(string(body), `"dryRun":true`) {
				_, _ = w.Write([]byte(`{"recorded":true}`))
				return
			}
			draft.dryRuns++
			select {
			case <-r.Context().Done():
				return
			case <-time.After(draft.delay):
			}
			changes := draft.before
			if draft.dryRuns > draft.lag {
				changes = draft.after
			}
			_, _ = w.Write([]byte(`{"dryRun":true,"diff":{"changes":[` + changes + `]}}`))
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(draft.Close)
	return draft
}

func (d *laggingDraft) count(call string) int {
	n := 0
	for _, c := range d.calls {
		if c == call {
			n++
		}
	}
	return n
}

const draftApp = `{"key":"application/app-1","id":"app-1","name":"hello-client","resourceType":"application",` +
	`"change":"%s","section":"project"}`

func appChange(change string) string { return strings.Replace(draftApp, "%s", change, 1) }

func TestAppCreateWaitsUntilTheDraftShowsTheApplication(t *testing.T) {
	draft := newLaggingDraft(t, 2, "", appChange("added"))
	outcome := runApps(draft.URL, "shop", []string{"app", "create"}, "hello-client")
	if outcome.Err != nil || outcome.Problem != nil {
		t.Fatalf("app create failed: err=%v problem=%v", outcome.Err, outcome.Problem)
	}
	if draft.dryRuns != 3 {
		t.Fatalf("the draft was read %d times, want 3: %v", draft.dryRuns, draft.calls)
	}
}

func TestAppCreateStopsWaitingAfterTheLastReadAndStillSucceeds(t *testing.T) {
	draft := newLaggingDraft(t, 100, "", appChange("added"))
	outcome := runApps(draft.URL, "shop", []string{"app", "create"}, "hello-client")
	if outcome.Err != nil || outcome.Problem != nil {
		t.Fatalf("app create failed: err=%v problem=%v", outcome.Err, outcome.Problem)
	}
	if draft.dryRuns != draftPolls {
		t.Fatalf("the draft was read %d times, want %d", draft.dryRuns, draftPolls)
	}
}

func TestAppCreateInAnOUWatchesNoDraft(t *testing.T) {
	draft := newLaggingDraft(t, 0, "", appChange("added"))
	runApps(draft.URL, "", []string{"app", "create"}, "hello-client", "--ou", "ou-shop")
	if draft.dryRuns != 0 {
		t.Fatalf("an app outside a project dry-ran a project's deploy: %v", draft.calls)
	}
}

func deleteApp(t *testing.T, draft *laggingDraft, confirm *testkit.Confirmation, arguments ...string) testkit.Outcome {
	t.Helper()
	return testkit.Run(context.Background(), moduleOptions(), commands().Commands(), testkit.Invocation{
		Command:   []string{"app", "delete"},
		Arguments: arguments,
		Context:   module.Context{Name: "c1", Endpoint: draft.URL},
		Access:    &testkit.Access{Token: "brokered-token"},
		Confirm:   confirm,
	})
}

func TestAppDeleteByClientIDDeletesItAndWaitsForTheDraftToShowTheDeletion(t *testing.T) {
	// A deployed application is unchanged in the draft until its deletion shows.
	draft := newLaggingDraft(t, 2, appChange("unchanged"), appChange("deleted"))
	outcome := deleteApp(t, draft, &testkit.Confirmation{}, "cid-1", "--project", "shop")
	if outcome.Err != nil || outcome.Problem != nil {
		t.Fatalf("app delete failed: err=%v problem=%v", outcome.Err, outcome.Problem)
	}
	if draft.count("DELETE /applications/app-1") != 1 || draft.dryRuns != 3 {
		t.Fatalf("calls were %v", draft.calls)
	}
	out := renderFields(outcome)
	if !strings.Contains(out, "id=app-1") || !strings.Contains(out, "--project shop before deleting the project") {
		t.Fatalf("the result was\n%s", out)
	}
	assertEndsWithNext(t, outcome)
}

func TestAppDeleteOfAnUndeployedAppWaitsForItToDropOutOfTheDraft(t *testing.T) {
	draft := newLaggingDraft(t, 2, appChange("added"), "")
	outcome := deleteApp(t, draft, &testkit.Confirmation{}, "hello-client", "--project", "shop", "--yes")
	if outcome.Err != nil || outcome.Problem != nil || draft.dryRuns != 3 {
		t.Fatalf("problem %+v after %v", outcome.Problem, draft.calls)
	}
}

func TestAppDeleteAsksFirstAndDeletesNothingOnANo(t *testing.T) {
	draft := newLaggingDraft(t, 0, "", "")
	outcome := deleteApp(t, draft, &testkit.Confirmation{Refuse: &testkit.Declined}, "hello-client")
	if outcome.Problem == nil || draft.count("DELETE /applications/app-1") != 0 || len(draft.calls) != 0 {
		t.Fatalf("problem %+v after %v", outcome.Problem, draft.calls)
	}
}

func TestAppDeleteOfAnUnknownAppIsNotFound(t *testing.T) {
	draft := newLaggingDraft(t, 0, "", "")
	outcome := deleteApp(t, draft, nil, "nobody", "--yes")
	if outcome.Problem == nil || outcome.Problem.Code != "iam.not_found" || draft.count("DELETE /applications/app-1") != 0 {
		t.Fatalf("problem %+v after %v", outcome.Problem, draft.calls)
	}
}

const sharedRS = `{"key":"resource_server/rs-2","id":"rs-2","name":"hello-api","resourceType":"resource_server",` +
	`"change":"deleted","section":"shared"}`

func TestResourceServerDeleteWaitsForTheDraftOfTheNamedProject(t *testing.T) {
	draft := newLaggingDraft(t, 2, "", sharedRS)
	outcome := runApps(draft.URL, "", []string{"resource-server", "delete"}, "rs-2", "--project", "shop", "--yes")
	if outcome.Err != nil || outcome.Problem != nil || draft.count("DELETE /resource-servers/rs-2") != 1 ||
		draft.dryRuns != 3 {
		t.Fatalf("problem %+v after %v", outcome.Problem, draft.calls)
	}
	next := fieldValue(outcome, NextField)
	const prefix = "until the deletion is deployed: run choreo iam environment deploy "
	start := strings.Index(next, prefix)
	end := strings.Index(next, ". Elsewhere")
	if start < 0 || end < start {
		t.Fatalf("the next step names no deploy: %s", next)
	}
	suggested := strings.Fields(next[start+len(prefix) : end])
	if strings.Join(suggested, " ") != "--project shop --shared hello-api" {
		t.Fatalf("the suggested deploy is %v", suggested)
	}
	deployed := runApps(draft.URL, "", []string{"environment", "deploy"}, suggested...)
	if deployed.Err != nil || deployed.Problem != nil ||
		!strings.Contains(renderFields(deployed), "resource_server hello-api (deleted)") {
		t.Fatalf("the suggested deploy failed: problem %+v\n%s", deployed.Problem, renderFields(deployed))
	}
}

func TestEnvironmentDeployWaitsForASharedChangeItNamesToReachTheDraft(t *testing.T) {
	draft := newLaggingDraft(t, 2, appChange("deleted"), appChange("deleted")+","+sharedRS)
	outcome := runApps(draft.URL, "shop", []string{"environment", "deploy"}, "--shared", "hello-api")
	if outcome.Err != nil || outcome.Problem != nil {
		t.Fatalf("deploy failed: err=%v problem=%v after %v", outcome.Err, outcome.Problem, draft.calls)
	}
	if draft.dryRuns != 3 || !strings.Contains(renderFields(outcome), "resource_server hello-api (deleted)") {
		t.Fatalf("the draft was read %d times; result\n%s", draft.dryRuns, renderFields(outcome))
	}
}

func TestEnvironmentDeployExplainsAResourceDeployedUnderAnotherProject(t *testing.T) {
	stub := newOrgMgtStub(t, twoEnvironments)
	stub.applied = `{"code":"GTW-1039","message":{"defaultValue":"application hello-client belongs to another project"}}`
	stub.Config.Handler = wrapRealApply(stub.Config.Handler, http.StatusConflict)
	outcome := runApps(stub.URL, "shop", []string{"environment", "deploy"})
	if outcome.Problem == nil || outcome.Problem.Code != "iam.owned_by_another_project" ||
		!strings.Contains(outcome.Problem.Message, "belongs to another project") ||
		!strings.Contains(outcome.Problem.Recovery, "before deleting a project") {
		t.Fatalf("problem %+v", outcome.Problem)
	}
}

func TestEnvironmentDeployOfOnlyDeletionsPointsAtTheProjectNotAToken(t *testing.T) {
	draft := newLaggingDraft(t, 0, "", appChange("deleted")+","+sharedRS)
	outcome := runApps(draft.URL, "shop", []string{"environment", "deploy"}, "--shared", "hello-api")
	if outcome.Err != nil || outcome.Problem != nil {
		t.Fatalf("deploy failed: err=%v problem=%v", outcome.Err, outcome.Problem)
	}
	out := renderFields(outcome)
	if strings.Contains(out, "app token create") || !strings.Contains(out, "run choreo project delete shop to remove the project") {
		t.Fatalf("the result was\n%s", out)
	}
	assertEndsWithNext(t, outcome)
}

func TestEveryCommandThatWaitsForTheDraftDeclaresMoreThanTheShellsDefault(t *testing.T) {
	waits := map[string]bool{"app create": true, "app delete": true, "resource-server delete": true,
		"environment deploy": true}
	for _, command := range commands().Declare().Commands {
		path := strings.Join(command.Path, " ")
		if waits[path] {
			if command.TimeoutSeconds < int(draftDeadline.Seconds()) {
				t.Errorf("%s declares %ds, want %s", path, command.TimeoutSeconds, draftDeadline)
			}
			delete(waits, path)
		}
	}
	if len(waits) != 0 {
		t.Fatalf("not declared: %v", waits)
	}
}

func TestAQueuedDeletionOnlyDeploySaysToWaitBeforeDeletingTheProject(t *testing.T) {
	draft := newLaggingDraft(t, 0, "", appChange("deleted"))
	draft.Config.Handler = queueApplies(draft.Config.Handler)
	outcome := runApps(draft.URL, "shop", []string{"environment", "deploy"})
	if outcome.Err != nil || outcome.Problem != nil {
		t.Fatalf("deploy failed: err=%v problem=%v", outcome.Err, outcome.Problem)
	}
	out := renderFields(outcome)
	if !strings.Contains(out, "queued=true\n") ||
		!strings.Contains(out, "Wait until choreo iam environment list shows development running v2 before") {
		t.Fatalf("the result was\n%s", out)
	}
}

// queueApplies answers a real apply as WSO2 Cloud does while another deploy runs.
func queueApplies(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.HasSuffix(r.URL.Path, "/apply") && !strings.Contains(string(body), `"dryRun":true`) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"queued":true,"diff":{"toVersion":"v2"}}`))
			return
		}
		r.Body = io.NopCloser(strings.NewReader(string(body)))
		next.ServeHTTP(w, r)
	})
}

func TestAppCreateRefusesBothProjectAndOU(t *testing.T) {
	draft := newLaggingDraft(t, 0, "", "")
	outcome := runApps(draft.URL, "", []string{"app", "create"}, "hello-client", "--project", "shop", "--ou", "ou-1")
	if outcome.Problem == nil || outcome.Problem.Code != "iam.invalid_argument" || len(draft.calls) != 0 {
		t.Fatalf("problem %+v after %v", outcome.Problem, draft.calls)
	}
}

func TestAppCreateKeepsTheProjectInItsNextSteps(t *testing.T) {
	draft := newLaggingDraft(t, 0, "", appChange("added"))
	outcome := runApps(draft.URL, "", []string{"app", "create"}, "hello-client", "--project", "shop")
	if out := renderFields(outcome); !strings.Contains(out, "environment deploy --project shop") ||
		!strings.Contains(out, "--client-secret-file <file> --project shop") {
		t.Fatalf("the result was\n%s", out)
	}
}

func TestEnvironmentDeployNamesItsTargetInTheTokenCommand(t *testing.T) {
	draft := newLaggingDraft(t, 0, "", appChange("added"))
	outcome := runApps(draft.URL, "shop", []string{"environment", "deploy"})
	if out := renderFields(outcome); !strings.Contains(out, "--env development --project shop") {
		t.Fatalf("the result was\n%s", out)
	}
}

func TestEnvironmentDeployDoesNotRepeatTheSharedNameItRefuses(t *testing.T) {
	draft := newLaggingDraft(t, 0, "", appChange("added")+","+sharedRS)
	outcome := runApps(draft.URL, "shop", []string{"environment", "deploy"}, "--shared", "hello-api",
		"--shared", "typo name")
	if outcome.Problem == nil || !strings.Contains(outcome.Problem.Message, `--shared 'typo name' names no`) ||
		!strings.Contains(outcome.Problem.Message, "--project shop --shared hello-api --dry-run") {
		t.Fatalf("problem %+v", outcome.Problem)
	}
}

func TestAnAnswerThatIsNotJSONIsReportedAsSuchNotAsUnreachable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`<html>proxy</html>`))
	}))
	t.Cleanup(server.Close)
	outcome := runApps(server.URL, "shop", []string{"environment", "list"})
	if outcome.Problem == nil || outcome.Problem.Code != "iam.unexpected_answer" ||
		outcome.Problem.Category != problem.CategoryProductService {
		t.Fatalf("problem %+v", outcome.Problem)
	}
}

func TestShellWordQuotesForAPOSIXShell(t *testing.T) {
	for word, want := range map[string]string{
		"hello-api":  "hello-api",
		"My Project": "'My Project'",
		`Team\API`:   `'Team\API'`,
		"it's":       `'it'\''s'`,
		"":           "''",
	} {
		if got := shellWord(word); got != want {
			t.Errorf("shellWord(%q) = %s, want %s", word, got, want)
		}
	}
}

func fieldValue(outcome testkit.Outcome, name string) string {
	if outcome.Result == nil {
		return ""
	}
	for _, field := range outcome.Result.Fields {
		if field.Name == name {
			return field.Value
		}
	}
	return ""
}

func TestAppCreateStopsWaitingAtItsDeadlineAndStillReturnsTheSecret(t *testing.T) {
	draftMargin = draftDeadline + time.Second
	t.Cleanup(func() { draftMargin = 20 * time.Second })
	draft := newLaggingDraft(t, 100, "", appChange("added"))
	outcome := runApps(draft.URL, "shop", []string{"app", "create"}, "hello-client")
	if outcome.Err != nil || outcome.Problem != nil || !strings.Contains(renderFields(outcome), "clientSecret=s3cret") {
		t.Fatalf("err=%v problem=%+v\n%s", outcome.Err, outcome.Problem, renderFields(outcome))
	}
	if draft.dryRuns > 1 {
		t.Fatalf("the draft was read %d times past the deadline", draft.dryRuns)
	}
}

func TestAppCreateCutsAnInFlightDraftReadAtItsDeadlineAndStillReturnsTheSecret(t *testing.T) {
	draftMargin = draftDeadline - 300*time.Millisecond
	t.Cleanup(func() { draftMargin = 20 * time.Second })
	draft := newLaggingDraft(t, 100, "", appChange("added"))
	draft.delay = 5 * time.Second
	started := time.Now()
	outcome := runApps(draft.URL, "shop", []string{"app", "create"}, "hello-client")
	if outcome.Err != nil || outcome.Problem != nil || !strings.Contains(renderFields(outcome), "clientSecret=s3cret") {
		t.Fatalf("err=%v problem=%+v\n%s", outcome.Err, outcome.Problem, renderFields(outcome))
	}
	draft.Close()
	if draft.dryRuns != 1 {
		t.Fatalf("the draft was read %d times, want the one cut short", draft.dryRuns)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("the wait took %s past a 300ms deadline", elapsed)
	}
}

func TestTheDraftWaitAnchorsOnTheShellsDeadlineWhenItPassesOne(t *testing.T) {
	shell := time.Now().Add(time.Minute)
	ctx, cancel := context.WithDeadline(context.Background(), shell)
	defer cancel()
	if got := draftWaitDeadline(ctx, time.Now().Add(time.Hour)); !got.Equal(shell.Add(-draftMargin)) {
		t.Fatalf("deadline %s, want %s", got, shell.Add(-draftMargin))
	}
}

func TestEnvironmentDeployAppliesOnlyWhatItsDryRunPreviewed(t *testing.T) {
	stub := newOrgMgtStub(t, twoEnvironments)
	stub.dryRun = `{"dryRun":true,"diff":{"changes":[
		{"key":"application/a-1","id":"a-1","name":"hello","change":"added","section":"project"},
		{"id":"a-2","name":"keyless","change":"added","section":"other"}]}}`
	outcome := runApps(stub.URL, "shop", []string{"environment", "deploy"})
	if outcome.Err != nil || outcome.Problem != nil {
		t.Fatalf("deploy failed: err=%v problem=%+v", outcome.Err, outcome.Problem)
	}
	want := `POST /environments/development/apply {"version":"latest","project":"shop","selection":["application/a-1"]}`
	if stub.calls[2] != want {
		t.Fatalf("the apply was\n%s\nwant\n%s", stub.calls[2], want)
	}
}

func TestEnvironmentDeployRefusesAPreviewedChangeWithNoKeyAndAppliesNothing(t *testing.T) {
	stub := newOrgMgtStub(t, twoEnvironments)
	stub.dryRun = `{"dryRun":true,"diff":{"changes":[
		{"key":"application/a-1","id":"a-1","name":"hello","change":"added","section":"project"},
		{"id":"a-2","name":"keyless","resourceType":"application","change":"added","section":"project"}]}}`
	outcome := runApps(stub.URL, "shop", []string{"environment", "deploy"})
	if outcome.Problem == nil || outcome.Problem.Code != "iam.change_without_key" ||
		!strings.Contains(outcome.Problem.Message, "application keyless (added)") || len(stub.calls) != 2 {
		t.Fatalf("problem %+v after %v", outcome.Problem, stub.calls)
	}
}
