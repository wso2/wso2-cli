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

package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/wso2/wso2-cli/internal/contexts"
	"github.com/wso2/wso2-cli/sdk/problem"
)

// The prod values are spelled out here rather than read back from the table,
// so a change to a built-in host has to change this test too.
func TestBuiltInProdEnvironmentsNeedNoFile(t *testing.T) {
	for _, testCase := range []struct {
		env, issuer, gateway, console, agentObserver, integrationObserver string
	}{
		{"prod-us", "https://accounts.cloud.choreolabs.com",
			"https://prod-v2-wso2cloud.gateway.cloud.choreolabs.com", "https://console.cloud.choreolabs.com",
			"https://agent-manager-observer.obs.dp.us.cloud.choreolabs.io",
			"https://cloud-obs-proxy.obs.dp.us.cloud.choreolabs.io/wso2cloud-obs"},
		{"prod-eu", "https://accounts.eu.cloud.choreolabs.com",
			"https://prod-v2-eu-wso2cloud.gateway.eu.cloud.choreolabs.com", "https://console.eu.cloud.choreolabs.com",
			"https://agent-manager-observer.obs.dp.eu.cloud.choreolabs.io",
			"https://cloud-obs-proxy.obs.dp.eu.cloud.choreolabs.io/wso2cloud-obs"},
	} {
		t.Run(testCase.env, func(t *testing.T) {
			environment, err := readCloudEnvironment(t.TempDir(), testCase.env)
			if err != nil {
				t.Fatalf("read %s with no file: %v", testCase.env, err)
			}
			if got := cloudProductGateway(environment); got != testCase.gateway {
				t.Errorf("product gateway = %q, want %q", got, testCase.gateway)
			}
			if environment.Console != testCase.console {
				t.Errorf("console = %q, want %q", environment.Console, testCase.console)
			}
			if got := cloudAgentObserver(environment); got != testCase.agentObserver {
				t.Errorf("agent observer = %q, want %q", got, testCase.agentObserver)
			}
			if got := cloudIntegrationObserver(environment); got != testCase.integrationObserver {
				t.Errorf("integration observer = %q, want %q", got, testCase.integrationObserver)
			}
			context, err := environment.context(cloudContextName(testCase.env))
			if err != nil {
				t.Fatalf("context: %v", err)
			}
			if context.Type != contexts.TypeCloud || context.Login.Issuer != testCase.issuer ||
				context.Login.ClientID != "WSO2_CLI" || context.Login.Kind != contexts.KindOAuthBrowser ||
				context.Login.Provider != contexts.ProviderThunder {
				t.Errorf("context = %+v, want a browser Cloud login at %s as WSO2_CLI", context, testCase.issuer)
			}
		})
	}
}

// A file with a built-in name replaces the built-in environment whole: a
// member it leaves out is not taken from the built-in one.
func TestAnEnvironmentFileOverridesABuiltInOne(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "cloud"), 0o700); err != nil {
		t.Fatal(err)
	}
	body := "issuer: https://idp.example\nbaseDomain: prod.example\nenvironment: prod\n"
	if err := os.WriteFile(cloudEnvironmentPath(root, "prod-us"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	environment, err := readCloudEnvironment(root, "prod-us")
	if err != nil {
		t.Fatal(err)
	}
	want := cloudEnvironment{Issuer: "https://idp.example", BaseDomain: "prod.example", Environment: "prod"}
	if environment != want {
		t.Errorf("environment = %+v, want the file's alone %+v", environment, want)
	}
	if got := cloudAgentObserver(environment); got != "https://agent-manager-observer.obs.dp.prod.example" {
		t.Errorf("agent observer = %q, want it derived from the file's baseDomain", got)
	}
}

func TestOnlyProdEnvironmentsAreBuiltIn(t *testing.T) {
	for _, env := range []string{"dev", "stage", "prod-v2", "us"} {
		_, err := readCloudEnvironment(t.TempDir(), env)
		var refused problem.Problem
		if !errors.As(err, &refused) || refused.Code != "shell.cloud_environment_unknown" {
			t.Errorf("%s with no file: err = %v, want shell.cloud_environment_unknown", env, err)
		}
	}
}
