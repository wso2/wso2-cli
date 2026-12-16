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

package app_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/wso2/wso2-cli/internal/app"
	"github.com/wso2/wso2-cli/internal/exit"
)

func TestLoginRegionWritesSelectsAndSignsInToTheRegion(t *testing.T) {
	for _, value := range []string{"eu", "EU", "Eu"} {
		t.Run(value, func(t *testing.T) {
			shell, out, errOut, issuer := newCreatingLogin(t)
			t.Setenv(app.CloudEnvVar, "")
			t.Setenv("CHOREO_CONTEXT", "")
			writeCloudEnvironment(t, shell.StateRoot, "prod-eu", cloudEnvironmentBody(issuer.URL))
			shell.Reader = failIfReadReader{t}

			if code := shell.Run([]string{"login", "--region", value}); code != exit.OK {
				t.Fatalf("login failed: exit %d, stderr %s", code, errOut)
			}
			document := loadDocument(t, shell)
			written, found := document.Find("cloud-prod-eu")
			if !found || document.DefaultContext != "cloud-prod-eu" || written.CloudEnvironment != "prod-eu" {
				t.Fatalf("document = %+v, want cloud-prod-eu written for prod-eu and selected", document)
			}
			if !strings.Contains(errOut.String(), "Signing in to Choreo Cloud EU.") {
				t.Errorf("stderr does not say which region before the browser:\n%s", errOut)
			}
			if !regexpLine(out.String(), "Region", "EU") {
				t.Errorf("the login report does not show the region:\n%s", out)
			}
		})
	}
}

func TestLoginRegionSelectsAnExistingRegionBesideAnother(t *testing.T) {
	shell, _, errOut, issuer := newCreatingLogin(t)
	t.Setenv(app.CloudEnvVar, "")
	t.Setenv("CHOREO_CONTEXT", "")
	writeCloudEnvironment(t, shell.StateRoot, "prod-us", cloudEnvironmentBody(issuer.URL))
	writeCloudEnvironment(t, shell.StateRoot, "prod-eu", cloudEnvironmentBody(issuer.URL))
	shell.Reader = failIfReadReader{t}

	for _, region := range []string{"us", "eu", "us"} {
		if code := shell.Run([]string{"login", "--region", region}); code != exit.OK {
			t.Fatalf("login --region %s failed: exit %d, stderr %s", region, code, errOut)
		}
	}
	document := loadDocument(t, shell)
	if len(document.Contexts) != 2 || document.DefaultContext != "cloud-prod-us" {
		t.Fatalf("document = %+v, want both regions' contexts, US selected", document)
	}
}

func TestLoginWithNothingNamedSignsInToUS(t *testing.T) {
	shell, out, errOut, issuer := newCreatingLogin(t)
	t.Setenv(app.CloudEnvVar, "")
	t.Setenv("CHOREO_CONTEXT", "")
	writeCloudEnvironment(t, shell.StateRoot, "prod-us", cloudEnvironmentBody(issuer.URL))
	shell.Reader = failIfReadReader{t}

	if code := shell.Run([]string{"login"}); code != exit.OK {
		t.Fatalf("login failed: exit %d, stderr %s", code, errOut)
	}
	document := loadDocument(t, shell)
	if len(document.Contexts) != 1 || document.DefaultContext != "cloud-prod-us" {
		t.Fatalf("document = %+v, want cloud-prod-us alone and selected", document)
	}
	if !strings.Contains(errOut.String(), "Signing in to Choreo Cloud US.") {
		t.Errorf("stderr does not say which region before the browser:\n%s", errOut)
	}
	if strings.Contains(errOut.String(), "Let's create one") {
		t.Errorf("a first login ran the context wizard:\n%s", errOut)
	}
	if !regexpLine(out.String(), "Region", "US") {
		t.Errorf("the login report does not show the region:\n%s", out)
	}
}

func TestLoginRegionRefusals(t *testing.T) {
	for _, testCase := range []struct {
		name     string
		args     []string
		cloudEnv string
		code     string
	}{
		{"unknown region", []string{"login", "--region", "asia"}, "", "shell.invalid_argument"},
		{"with CHOREO_CLOUD_ENV", []string{"login", "--region", "eu"}, "dev", "shell.conflicting_arguments"},
		{"with --context", []string{"login", "--region", "eu", "--context", "other"}, "", "shell.conflicting_arguments"},
		{"with --url", []string{"login", "--region", "eu", "--url", "https://idp.example", "--client-id", "x"}, "",
			"shell.conflicting_arguments"},
		{"with --device", []string{"login", "--region", "eu", "--device"}, "", "shell.invalid_argument"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			shell, _, errOut, _ := newCreatingLogin(t)
			t.Setenv(app.CloudEnvVar, testCase.cloudEnv)
			t.Setenv("CHOREO_CONTEXT", "")
			shell.OpenBrowser = func(string) error { t.Error("a refused login opened a browser"); return nil }

			if code := shell.Run(testCase.args); code != exit.Usage {
				t.Fatalf("exit = %d, want usage; stderr %s", code, errOut)
			}
			if !strings.Contains(errOut.String(), "("+testCase.code+")") {
				t.Errorf("stderr does not name %s:\n%s", testCase.code, errOut)
			}
			if len(loadDocument(t, shell).Contexts) != 0 {
				t.Errorf("a refused login wrote a context")
			}
		})
	}
}

func TestRegionSelectsTheRegionWithoutSigningIn(t *testing.T) {
	shell, out, errOut, _ := newCreatingLogin(t)
	t.Setenv(app.CloudEnvVar, "")
	t.Setenv("CHOREO_CONTEXT", "")
	shell.OpenBrowser = func(string) error { t.Error("choreo region use opened a browser"); return nil }

	if code := shell.Run([]string{"region", "use", "EU"}); code != exit.OK {
		t.Fatalf("region eu failed: exit %d, stderr %s", code, errOut)
	}
	document := loadDocument(t, shell)
	written, found := document.Find("cloud-prod-eu")
	if !found || document.DefaultContext != "cloud-prod-eu" || written.CloudEnvironment != "prod-eu" ||
		written.Login.Issuer != "https://accounts.eu.cloud.choreolabs.com" {
		t.Fatalf("document = %+v, want the built-in cloud-prod-eu written and selected", document)
	}
	if !regexpLine(out.String(), "Region", "EU") || !strings.Contains(out.String(), "choreo login") {
		t.Errorf("choreo region use eu does not show the region and say to log in:\n%s", out)
	}

	out.Reset()
	if code := shell.Run([]string{"region", "current", "-o", "json"}); code != exit.OK {
		t.Fatalf("region failed: exit %d, stderr %s", code, errOut)
	}
	var report struct {
		Context, Environment, Region, Session string
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("region -o json is not JSON: %v\n%s", err, out)
	}
	if report.Context != "cloud-prod-eu" || report.Region != "eu" || report.Environment != "prod-eu" ||
		report.Session != "none" {
		t.Errorf("report = %+v, want cloud-prod-eu in eu with no session", report)
	}
}

func TestRegionAfterALoginSaysNothingMoreToRun(t *testing.T) {
	shell, out, errOut, issuer := newCreatingLogin(t)
	t.Setenv(app.CloudEnvVar, "")
	t.Setenv("CHOREO_CONTEXT", "")
	writeCloudEnvironment(t, shell.StateRoot, "prod-us", cloudEnvironmentBody(issuer.URL))
	if code := shell.Run([]string{"login", "--region", "us"}); code != exit.OK {
		t.Fatalf("login failed: exit %d, stderr %s", code, errOut)
	}
	out.Reset()
	if code := shell.Run([]string{"region", "use", "us"}); code != exit.OK {
		t.Fatalf("region us failed: exit %d, stderr %s", code, errOut)
	}
	if strings.Contains(out.String(), "choreo login") {
		t.Errorf("choreo region us asked for a login the context already holds:\n%s", out)
	}

	out.Reset()
	if code := shell.Run([]string{"whoami"}); code != exit.OK {
		t.Fatalf("whoami failed: exit %d, stderr %s", code, errOut)
	}
	if !regexpLine(out.String(), "Region", "US") {
		t.Errorf("whoami does not show the region:\n%s", out)
	}
}

func TestRegionOnAnEnvironmentWithOneRegion(t *testing.T) {
	shell, out, errOut, issuer := newCreatingLogin(t)
	t.Setenv(app.CloudEnvVar, "dev")
	t.Setenv("CHOREO_CONTEXT", "")
	writeCloudEnvironment(t, shell.StateRoot, "dev", cloudEnvironmentBody(issuer.URL))
	if code := shell.Run([]string{"login"}); code != exit.OK {
		t.Fatalf("login failed: exit %d, stderr %s", code, errOut)
	}
	if strings.Contains(errOut.String(), "Signing in to Choreo Cloud") {
		t.Errorf("a dev login named a region:\n%s", errOut)
	}
	out.Reset()
	if code := shell.Run([]string{"region", "current"}); code != exit.OK {
		t.Fatalf("region failed: exit %d, stderr %s", code, errOut)
	}
	if !strings.Contains(out.String(), "the dev environment has one region") {
		t.Errorf("choreo region on dev does not say it has one region:\n%s", out)
	}

	if code := shell.Run([]string{"region", "use", "eu"}); code != exit.Usage ||
		!strings.Contains(errOut.String(), "(shell.conflicting_arguments)") {
		t.Errorf("choreo region eu with CHOREO_CLOUD_ENV set: exit %d, stderr %s", code, errOut)
	}
}

func TestRegionRefusesAnUnknownRegion(t *testing.T) {
	shell, _, errOut, _ := newCreatingLogin(t)
	t.Setenv(app.CloudEnvVar, "")
	if code := shell.Run([]string{"region", "use", "asia"}); code != exit.Usage ||
		!strings.Contains(errOut.String(), "(shell.invalid_argument)") {
		t.Errorf("choreo region asia: exit %d, stderr %s", code, errOut)
	}
	if code := shell.Run([]string{"region", "eu"}); code != exit.Usage ||
		!strings.Contains(errOut.String(), "(shell.unknown_command)") {
		t.Errorf("choreo region eu: exit %d, stderr %s", code, errOut)
	}
	if code := shell.Run([]string{"region", "use", "--no-input"}); code != exit.Usage ||
		!strings.Contains(errOut.String(), "(shell.missing_argument)") {
		t.Errorf("choreo region use --no-input: exit %d, stderr %s", code, errOut)
	}
}

// regexpLine reports whether a fields table has a row with the label and
// the value.
func regexpLine(text, label, value string) bool {
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.TrimSuffix(fields[0], ":") == label && fields[1] == value {
			return true
		}
	}
	return false
}
