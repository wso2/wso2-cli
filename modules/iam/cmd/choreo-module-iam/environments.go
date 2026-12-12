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
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/wso2/wso2-cli/modules/iam/internal/thunder"
	"github.com/wso2/wso2-cli/sdk/module"
	"github.com/wso2/wso2-cli/sdk/result"
)

// The semantic shapes of the environment commands' answers.
const (
	EnvironmentsSchema = "iam.environments/v1"
	ApplySchema        = "iam.apply/v1"
)

// environment is one stage of the organization's deployment pipeline, as
// WSO2 Cloud's organization management service reports it beside the
// identity provider's own routes.
type environment struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Rank    int    `json:"rank"`
	Gateway *struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		BaseURL string `json:"baseUrl"`
	} `json:"gateway"`
	Applied *struct {
		AppliedVersion string `json:"appliedVersion"`
	} `json:"applied"`
}

func (e environment) issuer() string {
	if e.Gateway == nil {
		return ""
	}
	return strings.TrimSuffix(e.Gateway.BaseURL, "/")
}

func (e environment) appliedVersion() string {
	if e.Applied == nil {
		return "-"
	}
	return orDash(e.Applied.AppliedVersion)
}

// readEnvironments reads the organization's environments in promotion order,
// in the named project's pipeline when one is named.
func readEnvironments(ctx context.Context, client thunder.Client, project, endpoint string) ([]environment, error) {
	path := "/environments"
	if project != "" {
		path += "?" + url.Values{"project": {project}}.Encode()
	}
	var listing struct {
		Environments []environment `json:"environments"`
	}
	if err := client.Get(ctx, path, &listing); err != nil {
		return nil, callFailed(err, "read the environments", endpoint)
	}
	sort.SliceStable(listing.Environments, func(i, j int) bool {
		return listing.Environments[i].Rank < listing.Environments[j].Rank
	})
	return listing.Environments, nil
}

// chooseEnvironment is the environment named, or the first in promotion order.
func chooseEnvironment(environments []environment, id, retry string) (environment, error) {
	if len(environments) == 0 {
		return environment{}, moduleProblem("iam.no_environment",
			"the organization has no environment to work with",
			"Check the organization's deployment pipeline in the console, then retry.")
	}
	if id == "" {
		return environments[0], nil
	}
	ids := make([]string, len(environments))
	for i, candidate := range environments {
		if candidate.ID == id {
			return candidate, nil
		}
		ids[i] = candidate.ID
	}
	return environment{}, usageProblemWith("the organization has no environment "+id,
		retry+" with one of: "+strings.Join(ids, ", ")+".")
}

type environmentListFlags struct {
	project string
}

// environmentsList answers "choreo iam environment list".
func environmentsList(flags *environmentListFlags) module.Handler {
	return func(ctx context.Context, request module.Request) (result.Result, error) {
		client, err := clientFor(ctx, request)
		if err != nil {
			return result.Result{}, err
		}
		project := flags.project
		if project == "" {
			project = request.Context.Project
		}
		environments, err := readEnvironments(ctx, client, project, request.Context.Endpoint)
		if err != nil {
			return result.Result{}, err
		}
		report := result.New(EnvironmentsSchema).
			With("count", "Environments", strconv.Itoa(len(environments))).
			WithColumn("id", "ID").
			WithColumn("name", "Name").
			WithColumn("applied", "Applied").
			WithColumn("issuer", "Issuer")
		for _, e := range environments {
			issuer := e.issuer()
			if issuer == "" {
				issuer = "-"
			}
			report = report.WithRow(e.ID, e.Name, e.appliedVersion(), issuer)
		}
		return report.With(NextField, "Next",
			"Run choreo iam environment deploy <id> to apply the latest configuration to one."), nil
	}
}

type environmentDeployFlags struct {
	project       string
	includeShared bool
	shared        []string
	withDeps      bool
	dryRun        bool
}

// applyRequest is org-mgt-service's ApplyRequest, as much of it as this
// command sends.
type applyRequest struct {
	Version   string   `json:"version"`
	DryRun    bool     `json:"dryRun,omitempty"`
	Project   string   `json:"project"`
	Selection []string `json:"selection,omitempty"`
	// WithDependencies widens a selection to what it needs; sent only when
	// asked for, since a project's apply is otherwise never widened.
	WithDependencies *bool `json:"withDependencies,omitempty"`
}

type valueReference struct {
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	ResourceID   string `json:"resourceId"`
	ResourceType string `json:"resourceType"`
	ResourceName string `json:"resourceName"`
	Field        string `json:"field"`
}

// change is one resource of a project-scoped apply's diff. The control plane
// files it under a section: the project's own ("project"), one the project's
// changes need ("needed"), one that belongs to no project ("shared"), or
// another project's ("other").
type change struct {
	Key          string `json:"key"`
	ID           string `json:"id"`
	Name         string `json:"name"`
	ResourceType string `json:"resourceType"`
	Change       string `json:"change"`
	Section      string `json:"section"`
}

func (c change) pending() bool { return c.Change != "" && c.Change != "unchanged" }

func (c change) ofProject() bool {
	return c.pending() && (c.Section == "project" || c.Section == "own" || c.Section == "needed")
}

func (c change) shared() bool { return c.pending() && c.Section == "shared" }

type applyResult struct {
	GatewayID string `json:"gatewayId"`
	DryRun    bool   `json:"dryRun"`
	Recorded  bool   `json:"recorded"`
	Queued    bool   `json:"queued"`
	Diff      struct {
		ToVersion string   `json:"toVersion"`
		Changes   []change `json:"changes"`
	} `json:"diff"`
	Missing struct {
		Variables  []string         `json:"variables"`
		Secrets    []string         `json:"secrets"`
		References []valueReference `json:"references"`
	} `json:"missing"`
}

// environmentsDeploy answers "choreo iam environment deploy [<id>]": it applies
// the latest configuration version to the environment's identity provider, as
// the console's "Deploy to <environment>" does.
//
// The apply is always one project's, so another project's changes never ride
// along. By default only the project's own changes and what they need are
// sent; a shared change (one created outside any project) is sent only when
// --include-shared or --shared names it, because it is the whole
// organization's. A dry run comes first, so a value the environment lacks
// stops the deploy before anything is sent, naming the value.
func environmentsDeploy(command *cobra.Command, flags *environmentDeployFlags) module.Handler {
	return func(ctx context.Context, request module.Request) (result.Result, error) {
		started := time.Now()
		positional := command.Flags().Args()
		if len(positional) > 1 {
			return result.Result{}, deployUsageProblem("choreo iam environment deploy takes at most one " +
				"environment, and was given " + strconv.Itoa(len(positional)))
		}
		project := flags.project
		if project == "" {
			project = request.Context.Project
		}
		if project == "" {
			return result.Result{}, deployUsageProblem("choreo iam environment deploy needs the project " +
				"whose changes to deploy: pass --project or select a context with one")
		}
		client, err := clientFor(ctx, request)
		if err != nil {
			return result.Result{}, err
		}
		environments, err := readEnvironments(ctx, client, project, request.Context.Endpoint)
		if err != nil {
			return result.Result{}, err
		}
		requested := ""
		if len(positional) == 1 {
			requested = positional[0]
		}
		target, err := chooseEnvironment(environments, requested, "Run choreo iam environment deploy <id>")
		if err != nil {
			return result.Result{}, err
		}
		path := "/environments/" + url.PathEscape(target.ID) + "/apply"
		rerun := deployCommand(target.ID, project, flags, "")

		probe := &draftProbe{client: client, project: project, path: path,
			deadline: draftWaitDeadline(ctx, started)}
		dry, err := awaitSharedChanges(ctx, probe, flags.shared)
		if err != nil {
			return result.Result{}, callFailed(err, "check the deploy to "+target.ID, request.Context.Endpoint)
		}
		selected, err := selectChanges(dry, flags, func(without string) string {
			return deployCommand(target.ID, project, flags, without)
		})
		if err != nil {
			return result.Result{}, err
		}
		if len(selected) == 0 {
			names := sharedNames(dry)
			recovery := "Nothing is pending for " + project + " on " + target.ID + "."
			if len(names) > 0 {
				recovery = "A resource created outside a project is shared. Run " + rerun +
					" with --shared <name> to send one of them, or --include-shared to send all of them."
			}
			return result.Result{}, moduleProblem("iam.nothing_to_deploy",
				"the project "+project+" has no pending change of its own for "+target.ID+
					sharedClause(names), recovery)
		}
		if missing := missingValues(dry, selected); len(missing) > 0 {
			return result.Result{}, moduleProblem("iam.values_missing",
				"the environment "+target.ID+" needs values this deploy refers to and does not hold: "+
					strings.Join(missing, "; "),
				"Set each of them for "+target.ID+" in the console's environment values (this CLI does not set "+
					"them), then run "+rerun+" again.")
		}
		if flags.dryRun {
			return applyReport(target, project, dry.Recorded, true, false, dry.Diff.ToVersion, selected).
				With(NextField, "Next", "Apply it with "+rerun+"."), nil
		}

		// The selection pins the apply to what the dry run previewed, so a
		// change that reaches the draft in between is not sent unreported.
		apply := applyRequest{Version: "latest", Project: project}
		for _, c := range selected {
			if c.Key == "" {
				return result.Result{}, moduleProblem("iam.change_without_key",
					"the dry run lists "+c.ResourceType+" "+c.Name+" ("+c.Change+") with no key, so the deploy "+
						"cannot be held to what it previewed; nothing was applied",
					"Run "+rerun+" --dry-run to see the changes, then deploy from the console's \"Deploy to "+
						target.Name+"\".")
			}
			apply.Selection = append(apply.Selection, c.Key)
		}
		if flags.withDeps {
			widen := true
			apply.WithDependencies = &widen
		}
		var applied applyResult
		if err := client.Post(ctx, path, apply, &applied); err != nil {
			var refused thunder.Failure
			if errors.As(err, &refused) && refused.Code == "GTW-1032" && !flags.withDeps {
				return result.Result{}, moduleProblem("iam.dependency_not_deployed",
					"the environment "+target.ID+" lacks something this deploy needs: "+refused.Message,
					"Run "+rerun+" --with-dependencies to send what it needs as well, after checking it with --dry-run.")
			}
			if errors.As(err, &refused) && refused.Code == "GTW-1039" {
				return result.Result{}, moduleProblem("iam.owned_by_another_project",
					"the environment "+target.ID+" holds a resource this deploy sends under another project: "+
						refused.Message,
					"Run choreo iam environment deploy "+target.ID+" --project <owning-project> --dry-run to "+
						"see it from the project that owns it; if that project was deleted before its IAM deletions "+
						"were deployed, an organization admin must remove it, so deploy them before deleting a project.")
			}
			return result.Result{}, callFailed(err, "deploy to "+target.ID, request.Context.Endpoint)
		}
		next := "Applications deployed here mint tokens at " + target.issuer() + "/oauth2/token: run choreo iam " +
			"app token create <app> --resource <identifier> --client-secret-file <file> --env " + target.ID +
			" --project " + shellWord(project) + "."
		if onlyDeletions(selected) {
			next = "The deletions are deployed to " + target.ID + "; once every environment has them, " +
				"run choreo project delete " + shellWord(project) + " to remove the project."
		}
		if applied.Queued {
			next = "Another deploy was running; this one is applied when it finishes. " +
				"choreo iam environment list shows what the environment runs."
			if onlyDeletions(selected) {
				next = "Another deploy was running; these deletions are applied when it finishes. Wait until " +
					"choreo iam environment list shows " + target.ID + " running " + orDash(applied.Diff.ToVersion) +
					" before you run choreo project delete " + shellWord(project) + "."
			}
		}
		return applyReport(target, project, applied.Recorded, false, applied.Queued, applied.Diff.ToVersion, selected).
			With(NextField, "Next", next), nil
	}
}

// awaitSharedChanges dry-runs the deploy, again while a shared change --shared
// names is not in the draft yet, since a resource deleted moments ago only
// shows there a few seconds later.
func awaitSharedChanges(ctx context.Context, probe *draftProbe, names []string) (applyResult, error) {
	bounded, cancel := context.WithDeadline(ctx, probe.deadline)
	defer cancel()
	var last applyResult
	for read := 1; ; read++ {
		dry, err := probe.dryRun(bounded)
		if err != nil {
			if read > 1 && ctx.Err() == nil && bounded.Err() != nil {
				return last, nil
			}
			return dry, err
		}
		last = dry
		missing := absentShared(dry, names)
		if len(missing) == 0 || read == draftPolls || bounded.Err() != nil {
			return dry, nil
		}
		if read == 1 {
			fmt.Fprintln(os.Stderr, "Waiting for the IAM draft to show "+strings.Join(missing, ", ")+"...")
		}
		select {
		case <-ctx.Done():
			return dry, ctx.Err()
		case <-bounded.Done():
		case <-time.After(draftPollInterval):
		}
	}
}

func absentShared(dry applyResult, names []string) []string {
	var absent []string
	for _, name := range names {
		if !slices.ContainsFunc(dry.Diff.Changes, func(c change) bool {
			return c.shared() && (c.Name == name || c.Key == name)
		}) {
			absent = append(absent, name)
		}
	}
	return absent
}

func onlyDeletions(sent []change) bool {
	for _, c := range sent {
		if c.Change != "deleted" {
			return false
		}
	}
	return len(sent) > 0
}

// selectChanges is what this deploy sends: the project's pending changes, and
// the shared ones the flags name.
func selectChanges(dry applyResult, flags *environmentDeployFlags, rerun func(without string) string) (
	[]change, error) {
	wanted := map[string]bool{}
	for _, name := range flags.shared {
		wanted[name] = false
	}
	var selected []change
	for _, c := range dry.Diff.Changes {
		switch {
		case c.ofProject():
			selected = append(selected, c)
		case c.shared() && (flags.includeShared || hasKey(wanted, c.Name) || hasKey(wanted, c.Key)):
			wanted[c.Name], wanted[c.Key] = true, true
			selected = append(selected, c)
		}
	}
	for _, name := range flags.shared {
		if !wanted[name] {
			return nil, deployUsageProblem("--shared " + shellWord(name) + " names no pending shared " +
				"change" + sharedClause(sharedNames(dry)) + "; run " + rerun(name) + " --dry-run to see what is pending")
		}
	}
	return selected, nil
}

// deployCommand is the deploy as this one was asked for, leaving out the
// --shared name without, when one is given.
func deployCommand(environment, project string, flags *environmentDeployFlags, without string) string {
	command := "choreo iam environment deploy " + environment + " --project " + shellWord(project)
	for _, name := range flags.shared {
		if name != without {
			command += " --shared " + shellWord(name)
		}
	}
	if flags.includeShared {
		command += " --include-shared"
	}
	if flags.withDeps {
		command += " --with-dependencies"
	}
	return command
}

func hasKey(set map[string]bool, key string) bool {
	_, found := set[key]
	return found
}

func sharedNames(answer applyResult) []string {
	var names []string
	for _, c := range answer.Diff.Changes {
		if c.shared() {
			names = append(names, c.Name)
		}
	}
	return names
}

func sharedClause(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return "; the pending shared changes are " + strings.Join(names, ", ")
}

func applyReport(target environment, project string, recorded, dryRun, queued bool, version string,
	sent []change) result.Result {
	names := make([]string, len(sent))
	for i, c := range sent {
		names[i] = c.ResourceType + " " + c.Name + " (" + c.Change + ")"
	}
	return result.New(ApplySchema).
		With("environment", "Environment", target.ID).
		With("project", "Project", project).
		With("dryRun", "Dry run", strconv.FormatBool(dryRun)).
		With("recorded", "Recorded", strconv.FormatBool(recorded)).
		With("queued", "Queued", strconv.FormatBool(queued)).
		With("version", "Version", orDash(version)).
		With("changes", "Changes sent", strings.Join(names, "; "))
}

// missingValues states each value a dry run found missing for a change this
// deploy sends, with where it is used. The control plane lists every value the
// whole version lacks, other projects' included, so a value only other
// resources use is left out; one it names no user for is kept, since nothing
// says this deploy does not need it.
func missingValues(answer applyResult, sent []change) []string {
	ids := map[string]bool{}
	for _, c := range sent {
		ids[c.ID] = true
	}
	referenced := map[string]bool{}
	var missing []string
	for _, reference := range answer.Missing.References {
		referenced[reference.Name] = true
		if !ids[reference.ResourceID] {
			continue
		}
		entry := reference.Kind + " " + reference.Name + " (used by " + reference.ResourceType + " " +
			reference.ResourceName
		if reference.Field != "" {
			entry += ", field " + reference.Field
		}
		missing = append(missing, entry+")")
	}
	for kind, names := range map[string][]string{"variable": answer.Missing.Variables, "secret": answer.Missing.Secrets} {
		for _, name := range names {
			if !referenced[name] {
				missing = append(missing, kind+" "+name)
			}
		}
	}
	sort.Strings(missing)
	return missing
}

func orDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}

func deployUsageProblem(message string) error {
	return usageProblemWith(message, "Run choreo iam environment deploy [<id>] [--project <handle>] "+
		"[--shared <name>]... [--include-shared] [--with-dependencies] [--dry-run].")
}
