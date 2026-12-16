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
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/wso2/wso2-cli/modules/iam/internal/thunder"
	"github.com/wso2/wso2-cli/sdk/module"
	"github.com/wso2/wso2-cli/sdk/result"
)

// AppSchema identifies the semantic shape of one created application.
const AppSchema = "iam.app/v1"

// appCreateFlags are what "choreo iam app create" was asked for.
type appCreateFlags struct {
	description string
	ou          string
	project     string
	secretFile  string
}

type createdApplication struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Type              string `json:"type"`
	InboundAuthConfig []struct {
		Config struct {
			ClientID     string `json:"clientId"`
			ClientSecret string `json:"clientSecret"`
		} `json:"config"`
	} `json:"inboundAuthConfig"`
}

// appSecretNote is said on standard error whenever a client secret is shown,
// because the deployment hands it out once.
const appSecretNote = "The client secret is shown this once and stored nowhere by this shell; " +
	"keep it where your service reads its secrets."

// appsCreate answers "choreo iam app create <name>": a backend application
// that authenticates as itself with the client-credentials grant.
func appsCreate(command *cobra.Command, flags *appCreateFlags) module.Handler {
	return func(ctx context.Context, request module.Request) (result.Result, error) {
		started := time.Now()
		positional := command.Flags().Args()
		if len(positional) != 1 {
			return result.Result{}, appUsageProblem("choreo iam app create takes one name, and was given " +
				strconv.Itoa(len(positional)))
		}
		name := positional[0]
		if flags.secretFile != "" {
			if _, err := os.Stat(flags.secretFile); err == nil {
				return result.Result{}, appUsageProblem("--secret-file " + flags.secretFile +
					" already exists; name a file that does not, so no secret is overwritten")
			}
		}
		client, err := clientFor(ctx, request)
		if err != nil {
			return result.Result{}, err
		}
		if flags.project != "" && flags.ou != "" {
			return result.Result{}, appUsageProblem("--project and --ou both place the application; give one")
		}
		project := flags.project
		if project == "" && flags.ou == "" {
			project = request.Context.Project
		}
		placementKey, placement := "ouId", ""
		if project != "" {
			placementKey = "projectId"
			placement, err = resolveProjectID(ctx, client, project, request.Context.Endpoint)
		} else {
			placement, err = resolveOrganizationUnitID(ctx, client, flags.ou, request.Context.Endpoint)
		}
		if err != nil {
			return result.Result{}, err
		}
		body := map[string]any{
			"name": name, "type": "m2m", placementKey: placement,
			"isRegistrationFlowEnabled": false, "isRecoveryFlowEnabled": false,
			"inboundAuthConfig": []map[string]any{{
				"type": "oauth2",
				"config": map[string]any{
					"grantTypes":              []string{"client_credentials"},
					"tokenEndpointAuthMethod": "client_secret_basic",
					"publicClient":            false,
				},
			}},
		}
		if flags.description != "" {
			body["description"] = flags.description
		}
		var created createdApplication
		if err := client.Post(ctx, "/applications", body, &created); err != nil {
			return result.Result{}, callFailed(err, "create the application", request.Context.Endpoint)
		}
		clientID, secret := "", ""
		if len(created.InboundAuthConfig) > 0 {
			clientID = created.InboundAuthConfig[0].Config.ClientID
			secret = created.InboundAuthConfig[0].Config.ClientSecret
		}
		report := result.New(AppSchema).
			With("id", "ID", created.ID).
			With("name", "Name", created.Name).
			With("type", "Type", created.Type).
			With("clientId", "Client ID", clientID)
		switch {
		case secret == "":
			report = report.With("clientSecret", "Client secret", "-")
		case flags.secretFile != "":
			if err := writeNewSecretFile(flags.secretFile, secret); err != nil {
				// The application exists and its secret is shown nowhere
				// else, so it is shown here rather than lost.
				fmt.Fprintln(os.Stderr, appSecretNote)
				return report.With("clientSecret", "Client secret", secret).
					With(NextField, "Next", "The secret could not be written to "+flags.secretFile+
						" ("+err.Error()+"), so it is shown above instead."), nil
			}
			report = report.With("secretFile", "Secret file", flags.secretFile)
		default:
			fmt.Fprintln(os.Stderr, appSecretNote)
			report = report.With("clientSecret", "Client secret", secret)
		}
		// After the secret is written, so a wait the shell cuts short loses no secret.
		newDraftProbe(ctx, client, project, request.Context.Endpoint, started).
			await(ctx, created.ID, "the application "+name, shown)
		deploy, scope := "choreo iam environment deploy", ""
		if project != "" {
			deploy += " --project " + shellWord(project)
			scope = " --project " + shellWord(project)
		}
		return report.With(NextField, "Next",
			"Deploy it with "+deploy+", then mint a token with choreo iam app token create "+
				shellWord(name)+" --resource <identifier> --client-secret-file <file>"+scope+"."), nil
	}
}

func appUsageProblem(message string) error {
	return usageProblemWith(message,
		"Run choreo iam app create <name> [--project <handle> | --ou <id-or-handle>] [--secret-file <file>].")
}

// resolveProjectID answers the id of a project named by handle, name or id.
// On WSO2 Cloud an application belongs to a project by its projectId; the
// project's organization unit is the identity provider's to choose.
func resolveProjectID(ctx context.Context, client thunder.Client, project, endpoint string) (string, error) {
	var listing struct {
		Projects []struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Handle string `json:"handle"`
		} `json:"projects"`
	}
	if err := client.Get(ctx, "/projects", &listing); err != nil {
		return "", callFailed(err, "read the projects", endpoint)
	}
	for _, candidate := range listing.Projects {
		if candidate.Handle == project || candidate.Name == project || candidate.ID == project {
			return candidate.ID, nil
		}
	}
	return "", appUsageProblem("the deployment records no project " + project)
}

// writeNewSecretFile creates the file, refusing one that appeared since the
// check before the application was created, so no secret is overwritten.
func writeNewSecretFile(path, secret string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := file.WriteString(secret + "\n"); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}
