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
	"net/url"
	"sort"
	"strconv"
	"strings"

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
	dryRun        bool
}

// applyRequest is org-mgt-service's ApplyRequest, as much of it as this
// command sends.
type applyRequest struct {
	Version string `json:"version"`
	DryRun  bool   `json:"dryRun,omitempty"`
	Project string `json:"project,omitempty"`
}

type valueReference struct {
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	ResourceType string `json:"resourceType"`
	ResourceName string `json:"resourceName"`
	Field        string `json:"field"`
}

type applyResult struct {
	GatewayID string `json:"gatewayId"`
	DryRun    bool   `json:"dryRun"`
	Recorded  bool   `json:"recorded"`
	Queued    bool   `json:"queued"`
	Diff      struct {
		FromVersion string `json:"fromVersion"`
		ToVersion   string `json:"toVersion"`
		Summary     struct {
			Added     int `json:"added"`
			Updated   int `json:"updated"`
			Deleted   int `json:"deleted"`
			Unchanged int `json:"unchanged"`
		} `json:"summary"`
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
// The apply is a project's by default, so only that project's own changes and
// what they need reach the environment, never another team's pending shared
// changes; --include-shared applies the whole organization's. A dry run comes
// first, so a value the environment lacks stops the deploy before anything is
// sent, naming the value, rather than at the identity provider's refusal.
func environmentsDeploy(command *cobra.Command, flags *environmentDeployFlags) module.Handler {
	return func(ctx context.Context, request module.Request) (result.Result, error) {
		positional := command.Flags().Args()
		if len(positional) > 1 {
			return result.Result{}, deployUsageProblem("choreo iam environment deploy takes at most one " +
				"environment, and was given " + strconv.Itoa(len(positional)))
		}
		project := flags.project
		if project == "" {
			project = request.Context.Project
		}
		if flags.includeShared {
			project = ""
		} else if project == "" {
			return result.Result{}, deployUsageProblem("choreo iam environment deploy needs the project " +
				"whose changes to deploy, or --include-shared to deploy every pending change of the organization")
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

		var dry applyResult
		if err := client.Post(ctx, path, applyRequest{Version: "latest", DryRun: true, Project: project}, &dry); err != nil {
			return result.Result{}, callFailed(err, "check the deploy to "+target.ID, request.Context.Endpoint)
		}
		if missing := missingValues(dry); len(missing) > 0 {
			return result.Result{}, moduleProblem("iam.values_missing",
				"the environment "+target.ID+" needs values this deploy refers to and does not hold: "+
					strings.Join(missing, "; "),
				"Set each of them for "+target.ID+" in the console's environment values (this CLI does not set "+
					"them), then run choreo iam environment deploy "+target.ID+" again.")
		}
		if flags.dryRun {
			return applyReport(target, project, dry).With(NextField, "Next",
				"Run choreo iam environment deploy "+target.ID+" without --dry-run to apply it."), nil
		}

		var applied applyResult
		if err := client.Post(ctx, path, applyRequest{Version: "latest", Project: project}, &applied); err != nil {
			return result.Result{}, callFailed(err, "deploy to "+target.ID, request.Context.Endpoint)
		}
		next := "Applications deployed here mint tokens at " + target.issuer() + "/oauth2/token: run choreo iam " +
			"app token create <app> --resource <identifier> --client-secret-file <file>."
		if applied.Queued {
			next = "Another deploy was running; this one is applied when it finishes. " +
				"choreo iam environment list shows what the environment runs."
		}
		return applyReport(target, project, applied).With(NextField, "Next", next), nil
	}
}

func applyReport(target environment, project string, answer applyResult) result.Result {
	scope := project
	if scope == "" {
		scope = "every pending change"
	}
	summary := answer.Diff.Summary
	return result.New(ApplySchema).
		With("environment", "Environment", target.ID).
		With("scope", "Scope", scope).
		With("dryRun", "Dry run", strconv.FormatBool(answer.DryRun)).
		With("recorded", "Recorded", strconv.FormatBool(answer.Recorded)).
		With("version", "Version", orDash(answer.Diff.ToVersion)).
		With("changes", "Changes", "added "+strconv.Itoa(summary.Added)+", updated "+strconv.Itoa(summary.Updated)+
			", deleted "+strconv.Itoa(summary.Deleted)+", unchanged "+strconv.Itoa(summary.Unchanged))
}

// missingValues states each value a dry run found missing, with where the
// version refers to it when the answer says.
func missingValues(answer applyResult) []string {
	where := map[string]string{}
	for _, reference := range answer.Missing.References {
		place := strings.TrimSpace(reference.ResourceType + " " + reference.ResourceName)
		if reference.Field != "" {
			place += ", field " + reference.Field
		}
		if place != "" && where[reference.Name] == "" {
			where[reference.Name] = place
		}
	}
	var missing []string
	add := func(kind string, names []string) {
		for _, name := range names {
			entry := kind + " " + name
			if place := where[name]; place != "" {
				entry += " (used by " + place + ")"
			}
			missing = append(missing, entry)
		}
	}
	add("variable", answer.Missing.Variables)
	add("secret", answer.Missing.Secrets)
	return missing
}

func orDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}

func deployUsageProblem(message string) error {
	return usageProblemWith(message,
		"Run choreo iam environment deploy [<id>] [--project <handle> | --include-shared] [--dry-run].")
}
