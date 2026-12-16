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
	"strings"

	"github.com/spf13/cobra"

	"github.com/wso2/wso2-cli/sdk/module"
	"github.com/wso2/wso2-cli/sdk/result"
)

// AgentDeletedSchema identifies the agent a delete removed.
const AgentDeletedSchema = "am.agentDeleted/v1"

// agentDeletedFields are the fields agent delete reports.
var agentDeletedFields = []string{"agent", "project", "state", "warnings", NextField}

// agentDeleteFlags are agent delete's flags.
type agentDeleteFlags struct {
	projectFlag
	yes bool
}

func (f *agentDeleteFlags) bind(command *cobra.Command) {
	f.projectFlag.bind(command)
	command.Flags().BoolVar(&f.yes, "yes", false, "Delete without asking first.")
}

// deleteWarning is one warning Agent Manager answers a delete with: a part
// of the agent it could not clean up and what to do about it
// (spec.AgentDeleteWarning).
type deleteWarning struct {
	Code         string   `json:"code"`
	Message      string   `json:"message"`
	Environments []string `json:"environments"`
}

// agentDelete answers "choreo am agent delete <agent>", asking first unless
// --yes is given.
//
// The agent is read first, so a name the project has no agent by is refused
// before anything is asked. Agent Manager answers 204 once the agent is gone
// from its own records, or 200 with warnings for parts it could not clean
// up; the platform's own resources go in the background after that, which is
// why a project delete right after may still be refused for a while.
func agentDelete(command *cobra.Command, flags *agentDeleteFlags) module.Handler {
	return func(ctx context.Context, request module.Request) (result.Result, error) {
		name, err := exactlyOneArgument(command.Flags().Args(), "name the agent to delete", "choreo am agent list",
			"Run choreo am agent delete <agent>.")
		if err != nil {
			return result.Result{}, err
		}
		project, err := flags.resolve(request)
		if err != nil {
			return result.Result{}, err
		}
		client, err := clientFor(ctx, request)
		if err != nil {
			return result.Result{}, err
		}
		if _, err := readAgent(ctx, client, request, project, name); err != nil {
			return result.Result{}, err
		}
		if !flags.yes {
			// The shell draws the question, and refuses it under --no-input
			// with a recovery naming --yes; that refusal is returned unchanged.
			if err := request.Prompt.Confirm(ctx, module.ConfirmRequest{Question: "Delete the agent " + name +
				" in the " + project + " project, with its deployments, bindings and API keys? This cannot be " +
				"undone."}); err != nil {
				return result.Result{}, err
			}
		}
		var answer struct {
			Warnings []deleteWarning `json:"warnings"`
		}
		if err := client.DeleteReading(ctx, agentPath(request, project, name), &answer); err != nil {
			return result.Result{}, callFailed(err, "delete the agent "+name+" in the "+project+" project",
				request.Context.Endpoint, agentListRecovery(project))
		}
		warnings := make([]string, 0, len(answer.Warnings))
		for _, w := range answer.Warnings {
			warning := w.Message
			if len(w.Environments) > 0 {
				warning += " (" + strings.Join(w.Environments, ", ") + ")"
			}
			warnings = append(warnings, warning)
		}
		return result.New(AgentDeletedSchema).
			With("agent", "Agent", name).
			With("project", "Project", project).
			With("state", "State", "deleting").
			With("warnings", "Warnings", orDash(strings.Join(warnings, "; "))).
			With(NextField, "Next", "Deletion continues in the background. Run choreo am agent list --project "+
				project+" until the agent no longer appears."), nil
	}
}
