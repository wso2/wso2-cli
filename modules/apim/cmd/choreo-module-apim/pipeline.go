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
	"strings"
	"time"

	"github.com/wso2/wso2-cli/modules/apim/internal/platform"
	"github.com/wso2/wso2-cli/sdk/module"
	"github.com/wso2/wso2-cli/sdk/result"
)

// PipelineDeploymentSchema is the shape of a deploy through a project's
// deployment pipeline: one row per gateway the build was put on.
const PipelineDeploymentSchema = "apim.pipelineDeployment/v1"

// The pipeline route exists only behind WSO2 Cloud's upstream, not in
// platform-api's own OpenAPI document; the console's deploy page calls it.
func pipelinePath(projectID, apiID string) string {
	return controlPlanePath + "/projects/" + url.PathEscape(projectID) + "/apis/" + url.PathEscape(apiID)
}

const pipelineKind = "kind=RestApi"

// deployedAPI is the part of platform-api's RESTAPI record a deploy reads.
type deployedAPI struct {
	ID        string `json:"id"`
	ProjectID string `json:"projectId"`
	Upstream  struct {
		Main struct {
			URL string `json:"url"`
		} `json:"main"`
	} `json:"upstream"`
}

type pipelineGateway struct {
	GatewayID    string `json:"gatewayId"`
	DeploymentID string `json:"deploymentId"`
	Status       string `json:"status"`
	StatusReason string `json:"statusReason"`
	BuildID      string `json:"buildId"`
	EndpointURL  string `json:"endpointUrl"`
	IsDefault    bool   `json:"isDefault"`
}

type pipelineStage struct {
	Environment string            `json:"environment"`
	Gateways    []pipelineGateway `json:"gateways"`
}

// readPipeline reads the API's environments in promotion order, each with its
// gateways. found is false when the deployment serves no pipeline route, which
// is a self-hosted platform-api.
func readPipeline(ctx context.Context, client platform.Client, projectID, apiID string) (
	stages []pipelineStage, found bool, err error) {
	var listing struct {
		List []pipelineStage `json:"list"`
	}
	err = client.Get(ctx, pipelinePath(projectID, apiID)+"/deployments?"+pipelineKind, &listing)
	var refusal platform.Failure
	if errors.As(err, &refusal) && refusal.Status == 404 {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return listing.List, true, nil
}

// deployThroughPipeline puts a build of the API on gateways of one environment
// of its project's pipeline, as the console's Deploy page does. With no build
// named the deployment prepares one from the API as it stands.
func deployThroughPipeline(ctx context.Context, client platform.Client, request module.Request,
	api deployedAPI, stages []pipelineStage, flags apisDeployFlags) (result.Result, error) {
	if flags.wait && (flags.waitTimeout <= 0 || flags.waitTimeout > maxWaitTimeout) {
		return result.Result{}, usageProblem("--wait-timeout must be longer than zero and at most "+
			maxWaitTimeout.String(), "Run choreo apim api deploy "+api.ID+" --wait --wait-timeout 3m.")
	}
	stage, err := chooseStage(stages, flags.environment, api.ID)
	if err != nil {
		return result.Result{}, err
	}
	target, err := chooseGateway(stage, flags.gatewayID, api.ID)
	if err != nil {
		return result.Result{}, err
	}
	endpoint := flags.endpoint
	if endpoint == "" {
		endpoint = api.Upstream.Main.URL
	}
	// The deployment refuses a deploy that leaves out a gateway the API
	// already runs on in that environment, since one environment runs one
	// build: those gateways are carried along with the one named.
	gatewayIDs := []string{target}
	for _, gateway := range stage.Gateways {
		if gateway.GatewayID != target && serving(gateway.Status) {
			gatewayIDs = append(gatewayIDs, gateway.GatewayID)
		}
	}
	gateways := make([]map[string]any, 0, len(gatewayIDs))
	for _, id := range gatewayIDs {
		gateway := map[string]any{"gatewayId": id}
		if endpoint != "" {
			gateway["parameters"] = map[string]any{"productionEndpoint": endpoint}
		}
		gateways = append(gateways, gateway)
	}
	body := map[string]any{"environment": stage.Environment, "gateways": gateways}
	if flags.buildID != "" {
		body["buildId"] = flags.buildID
	}
	var created struct {
		List []pipelineGateway `json:"list"`
	}
	path := pipelinePath(api.ProjectID, api.ID) + "/deployments?" + pipelineKind
	if err := client.Post(ctx, path, body, &created); err != nil {
		return result.Result{}, callFailed(err, "deploy the API", request.Context.Endpoint)
	}
	deployed := created.List
	if flags.wait {
		deployed, err = waitForPipeline(ctx, client, request, api, stage.Environment, gatewayIDs, flags.waitTimeout)
		if err != nil {
			return result.Result{}, err
		}
	}
	report := result.New(PipelineDeploymentSchema).
		With("apiId", "API", api.ID).
		With("environment", "Environment", stage.Environment).
		WithColumn("gatewayId", "Gateway").
		WithColumn("deploymentId", "Deployment ID").
		WithColumn("buildId", "Build").
		WithColumn("status", "Status").
		WithColumn("endpointUrl", "Endpoint")
	for _, gateway := range deployed {
		report = report.WithRow(gateway.GatewayID, gateway.DeploymentID, gateway.BuildID, gateway.Status,
			gateway.EndpointURL)
	}
	next := "Run choreo apim api invoke " + api.ID + " <path> once the gateway reports it DEPLOYED."
	if flags.wait {
		next = "Run choreo apim api invoke " + api.ID + " <path> to call it."
	}
	return report.With(NextField, "Next", next), nil
}

// serving reports whether a gateway runs a deployment of the API, or is
// putting one in place.
func serving(status string) bool {
	return status != "" && status != "NOT_DEPLOYED" && status != "UNDEPLOYED"
}

func chooseStage(stages []pipelineStage, environment, apiID string) (pipelineStage, error) {
	if len(stages) == 0 {
		return pipelineStage{}, moduleProblem("apim.no_environment",
			"the project of the API "+apiID+" has no environment to deploy to",
			"Check the project's deployment pipeline in the console, then retry.")
	}
	if environment == "" {
		return stages[0], nil
	}
	names := make([]string, 0, len(stages))
	for _, stage := range stages {
		if stage.Environment == environment {
			return stage, nil
		}
		names = append(names, stage.Environment)
	}
	return pipelineStage{}, usageProblem(
		"the project of the API "+apiID+" has no environment "+environment,
		"Run choreo apim api deploy "+apiID+" --env <environment>, one of: "+strings.Join(names, ", ")+".")
}

// chooseGateway names the gateway to deploy to: the one asked for, else the
// environment's default, else its only gateway.
func chooseGateway(stage pipelineStage, gatewayID, apiID string) (string, error) {
	ids := make([]string, 0, len(stage.Gateways))
	for _, gateway := range stage.Gateways {
		ids = append(ids, gateway.GatewayID)
	}
	if gatewayID != "" {
		if slices.Contains(ids, gatewayID) {
			return gatewayID, nil
		}
		return "", usageProblem(
			"the environment "+stage.Environment+" has no gateway "+gatewayID,
			"Run choreo apim api deploy "+apiID+" --env "+stage.Environment+" --gateway-id <gateway-id>, one of: "+
				strings.Join(ids, ", ")+".")
	}
	for _, gateway := range stage.Gateways {
		if gateway.IsDefault {
			return gateway.GatewayID, nil
		}
	}
	switch len(ids) {
	case 0:
		return "", moduleProblem("apim.no_gateway",
			"the environment "+stage.Environment+" has no gateway to deploy the API "+apiID+" to",
			"Add a gateway to the environment in the console, then retry.")
	case 1:
		return ids[0], nil
	}
	return "", usageProblem(
		"the environment "+stage.Environment+" has more than one gateway and none is its default",
		"Run choreo apim api deploy "+apiID+" --env "+stage.Environment+" --gateway-id <gateway-id>, one of: "+
			strings.Join(ids, ", ")+".")
}

// deployDeadline is what api deploy declares to the shell in place of its
// 30-second default, which --wait outlasts; it is the shell's ceiling.
// maxWaitTimeout leaves room inside it for the deploy's own calls.
const (
	deployDeadline = 30 * time.Minute
	maxWaitTimeout = 25 * time.Minute
)

// waitPollInterval is how often --wait reads the deployments again.
var waitPollInterval = 3 * time.Second

// waitForPipeline reads the environment's deployments until every gateway
// deployed to reports DEPLOYED, one reports FAILED, or timeout passes.
func waitForPipeline(ctx context.Context, client platform.Client, request module.Request, api deployedAPI,
	environment string, gatewayIDs []string, timeout time.Duration) ([]pipelineGateway, error) {
	deadline := time.Now().Add(timeout)
	bounded, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	timedOut := func() error {
		return moduleProblem("apim.deploy_timeout",
			fmt.Sprintf("the API %s was not deployed on %s within %s", api.ID,
				strings.Join(gatewayIDs, ", "), timeout),
			"Run choreo apim api list --project "+api.ProjectID+" later to see where it stands.")
	}
	for {
		stages, found, err := readPipeline(bounded, client, api.ProjectID, api.ID)
		if err != nil {
			if ctx.Err() == nil && bounded.Err() != nil {
				return nil, timedOut()
			}
			return nil, callFailed(err, "read the deployments of the API "+api.ID, request.Context.Endpoint)
		}
		if !found {
			return nil, moduleProblem("apim.deploy_failed",
				"the deployments of the API "+api.ID+" stopped being readable while waiting",
				"Run choreo apim api deploy "+api.ID+" --wait again.")
		}
		var current []pipelineGateway
		done := true
		for _, stage := range stages {
			if stage.Environment != environment {
				continue
			}
			for _, gateway := range stage.Gateways {
				if !slices.Contains(gatewayIDs, gateway.GatewayID) {
					continue
				}
				current = append(current, gateway)
				switch gateway.Status {
				case "FAILED":
					reason := gateway.StatusReason
					if reason == "" {
						reason = "no reason given"
					}
					return nil, moduleProblem("apim.deploy_failed",
						"the gateway "+gateway.GatewayID+" could not deploy the API "+api.ID+": "+reason,
						"Check the API's Deploy page in the console, then retry.")
				case "DEPLOYED", "ACTIVE":
				default:
					done = false
				}
			}
		}
		if done && len(current) == len(gatewayIDs) {
			return current, nil
		}
		if time.Now().After(deadline) {
			return nil, timedOut()
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(min(waitPollInterval, time.Until(deadline)+time.Millisecond)):
		}
	}
}

// announceLegacyDeploy says once that the deployment has no project pipeline,
// so the deploy goes through platform-api's own route.
func announceLegacyDeploy() {
	fmt.Fprintln(os.Stderr, "This deployment has no project pipeline; deploying through platform-api's /rest-apis route.")
}
