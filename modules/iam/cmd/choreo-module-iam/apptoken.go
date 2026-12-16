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
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/wso2/wso2-cli/sdk/module"
	"github.com/wso2/wso2-cli/sdk/result"
)

// AppTokenSchema identifies the shape of a token minted for an application.
const AppTokenSchema = "iam.appToken/v1"

const appTokenNote = "The token is shown this once and stored nowhere by this shell. " +
	"It lives as long as the identity provider says and cannot be revoked from here."

type appTokenFlags struct {
	resource         string
	environment      string
	project          string
	clientSecretFile string
}

// appsToken answers "choreo iam app token create <app>": it mints an access
// token with the client-credentials grant at the environment's identity
// provider, bound to a resource server by RFC 8707's resource indicator. The
// shell's own login never holds this token: it is the application's, the
// way a backend service calling the API would hold one.
func appsToken(command *cobra.Command, flags *appTokenFlags) module.Handler {
	return func(ctx context.Context, request module.Request) (result.Result, error) {
		positional := command.Flags().Args()
		if len(positional) != 1 {
			return result.Result{}, tokenUsageProblem("choreo iam app token create takes one application, " +
				"and was given " + strconv.Itoa(len(positional)))
		}
		if !absoluteURI(flags.resource) {
			return result.Result{}, tokenUsageProblem("--resource must be the absolute URI of a resource " +
				"server, as choreo iam resource-server list shows it")
		}
		secret, err := readSecretFile(flags.clientSecretFile)
		if err != nil {
			return result.Result{}, err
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
				"the deployment records no application "+positional[0],
				"Run choreo iam app list to see the applications, by name or client ID.")
		}
		if app.ClientID == "" {
			return result.Result{}, moduleProblem("iam.no_client",
				"the application "+app.Name+" has no client ID to authenticate with",
				"Create a backend application with choreo iam app create <name>.")
		}
		project := flags.project
		if project == "" {
			project = request.Context.Project
		}
		environments, err := readEnvironments(ctx, client, project, request.Context.Endpoint)
		if err != nil {
			return result.Result{}, err
		}
		target, err := chooseEnvironment(environments, flags.environment,
			"Run choreo iam app token create "+shellWord(positional[0])+" --env <id>")
		if err != nil {
			return result.Result{}, err
		}
		issuer := target.issuer()
		if issuer == "" {
			return result.Result{}, moduleProblem("iam.no_identity_provider",
				"the environment "+target.ID+" has no identity provider to mint a token at yet",
				"Run choreo iam environment deploy "+target.ID+", then retry.")
		}
		minted, err := clientCredentialsToken(ctx, issuer+"/oauth2/token", app.ClientID, secret, flags.resource)
		if err != nil {
			return result.Result{}, tokenRefused(err, app.Name, target.ID)
		}
		fmt.Fprintln(os.Stderr, appTokenNote)
		report := result.New(AppTokenSchema).
			With("app", "Application", app.Name).
			With("environment", "Environment", target.ID).
			With("issuer", "Issuer", issuer).
			With("resource", "Resource", flags.resource)
		if minted.ExpiresIn > 0 {
			report = report.With("expiresAt", "Expires",
				time.Now().Add(time.Duration(minted.ExpiresIn)*time.Second).UTC().Format(time.RFC3339))
		}
		if minted.Scope != "" {
			report = report.With("scope", "Scope", minted.Scope)
		}
		return report.
			With("token", "Token", minted.AccessToken).
			With(NextField, "Next", "Send it as Authorization: Bearer <token> to the API, or write it to a file "+
				"with -o json | jq -r .token and pass that to choreo apim api invoke --token-file."), nil
	}
}

func findApplication(applications []application, name string) (application, bool) {
	for _, app := range applications {
		if app.Name == name || app.ClientID == name || app.ID == name {
			return app, true
		}
	}
	return application{}, false
}

// readSecretFile reads a client secret from a file, so it is never typed on a
// command line where a shell history or a process listing would keep it.
func readSecretFile(path string) (string, error) {
	if path == "" {
		return "", tokenUsageProblem("choreo iam app token create needs --client-secret-file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", tokenUsageProblem("the client secret file " + path + " could not be read: " + err.Error())
	}
	secret := strings.TrimSpace(string(data))
	if secret == "" || strings.ContainsAny(secret, " \t\r\n") {
		return "", tokenUsageProblem("the client secret file " + path + " does not hold one secret")
	}
	return secret, nil
}

type mintedToken struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int    `json:"expires_in"`
	Scope       string `json:"scope"`
}

// tokenFailure is an OAuth 2.0 token endpoint's refusal (RFC 6749 §5.2).
type tokenFailure struct {
	Status      int
	Code        string `json:"error"`
	Description string `json:"error_description"`
}

func (f tokenFailure) Error() string {
	if f.Code == "" {
		return "the token endpoint answered " + strconv.Itoa(f.Status)
	}
	if f.Description == "" {
		return f.Code
	}
	return f.Code + ": " + f.Description
}

var tokenHTTP = &http.Client{Timeout: 30 * time.Second}

func clientCredentialsToken(ctx context.Context, endpoint, clientID, secret, resource string) (mintedToken, error) {
	form := url.Values{"grant_type": {"client_credentials"}, "resource": {resource}}
	call, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return mintedToken{}, err
	}
	call.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	call.Header.Set("Accept", "application/json")
	call.SetBasicAuth(url.QueryEscape(clientID), url.QueryEscape(secret))
	answer, err := tokenHTTP.Do(call)
	if err != nil {
		return mintedToken{}, err
	}
	defer func() { _ = answer.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(answer.Body, 1<<20))
	if err != nil {
		return mintedToken{}, err
	}
	if answer.StatusCode != http.StatusOK {
		refusal := tokenFailure{Status: answer.StatusCode}
		_ = json.Unmarshal(body, &refusal)
		return mintedToken{}, refusal
	}
	var minted mintedToken
	if err := json.Unmarshal(body, &minted); err != nil || minted.AccessToken == "" {
		return mintedToken{}, tokenFailure{Status: answer.StatusCode, Description: "the answer carried no access_token"}
	}
	return minted, nil
}

func tokenRefused(err error, app, environment string) error {
	var refusal tokenFailure
	if !errors.As(err, &refusal) {
		return moduleProblem("iam.deployment_unreachable",
			"the shell could not reach the identity provider of "+environment+" to mint a token",
			"Check that this machine can reach it, then retry.")
	}
	recovery := "Check the application's secret and the resource identifier, then retry."
	switch refusal.Code {
	case "invalid_client":
		recovery = "The identity provider of " + environment + " does not know " + app + " with that secret. " +
			"If the application is new, run choreo iam environment deploy " + environment +
			" so it reaches the environment; otherwise check --client-secret-file."
	case "invalid_target":
		recovery = "The identity provider of " + environment + " has no resource server with that identifier. " +
			"Deploy the resource server with choreo iam environment deploy " + environment + ", or check --resource."
	}
	return moduleProblem("iam.token_refused",
		"the identity provider of "+environment+" would not mint a token for "+app+": "+refusal.Error(), recovery)
}

func tokenUsageProblem(message string) error {
	return usageProblemWith(message,
		"Run choreo iam app token create <app> --resource <identifier> --client-secret-file <file> [--env <id>].")
}
