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
	"time"

	"github.com/spf13/cobra"

	"github.com/wso2/wso2-cli/sdk/module"
	"github.com/wso2/wso2-cli/sdk/result"
)

// AppRemovalSchema identifies the semantic shape of a deleted application.
const AppRemovalSchema = "iam.appRemoval/v1"

type appDeleteFlags struct {
	project string
	yes     bool
}

// appsDelete answers "choreo iam app delete <app> [--project <handle>] [--yes]".
// The application is named as app token create names it: by name, client ID
// or id.
func appsDelete(command *cobra.Command, flags *appDeleteFlags) module.Handler {
	return func(ctx context.Context, request module.Request) (result.Result, error) {
		started := time.Now()
		const usage = "Run choreo iam app delete <app> [--project <handle>] [--yes]. " +
			"choreo iam app list shows the applications."
		positional := command.Flags().Args()
		if len(positional) != 1 {
			return result.Result{}, deleteUsageProblem("choreo iam app delete needs the one application to delete", usage)
		}
		if !flags.yes {
			if err := request.Prompt.Confirm(ctx, module.ConfirmRequest{
				Question: "Delete the application " + positional[0] + "? This cannot be undone.",
			}); err != nil {
				return result.Result{}, err
			}
		}
		client, err := clientFor(ctx, request)
		if err != nil {
			return result.Result{}, err
		}
		var listing applicationListing
		if err := client.Get(ctx, "/applications", &listing); err != nil {
			return result.Result{}, callFailed(err, "read the applications", request.Context.Endpoint)
		}
		app, found := findApplication(listing.Applications, positional[0])
		if !found {
			return result.Result{}, moduleProblem("iam.not_found",
				"the deployment records no application with the name, client ID or id "+positional[0],
				"Run choreo iam app list to see what it records.")
		}
		project := flags.project
		if project == "" {
			project = request.Context.Project
		}
		probe := newDraftProbe(ctx, client, project, request.Context.Endpoint, started)
		before, err := probe.state(ctx, app.ID)
		if err != nil {
			probe = nil
		}
		if err := client.Delete(ctx, "/applications/"+url.PathEscape(app.ID)); err != nil {
			return result.Result{}, callFailed(err, "delete the application", request.Context.Endpoint)
		}
		probe.await(ctx, app.ID, "the deletion of "+app.Name, removedFrom(before.Change))
		next := "Deploy the deletion with choreo iam environment deploy before deleting its project: " +
			"an application still deployed when its project goes cannot be removed from the environment."
		if project != "" {
			next = "Deploy the deletion with choreo iam environment deploy --project " + shellWord(project) +
				" before deleting the project: an application still deployed when its project goes " +
				"cannot be removed from the environment."
		}
		return result.New(AppRemovalSchema).
			With("id", "Deleted", app.ID).
			With("name", "Name", app.Name).
			With("clientId", "Client ID", app.ClientID).
			With(NextField, "Next", next), nil
	}
}
