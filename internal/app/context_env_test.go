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
	"strings"
	"testing"

	keyring "github.com/zalando/go-keyring"

	"github.com/wso2/wso2-cli/internal/app"
	"github.com/wso2/wso2-cli/internal/contexts"
	"github.com/wso2/wso2-cli/internal/exit"
)

// cloudEnvDocument holds acme (selected unless default says otherwise), beta,
// and the two prod region contexts a CHOREO_CLOUD_ENV login writes.
func cloudEnvDocument(defaultContext string) contexts.Document {
	seeded := identityOnlyDocument()
	seeded.DefaultContext = defaultContext
	seeded.Contexts = []contexts.Context{
		acmeCloud("acme"), acmeCloud("beta"), acmeCloud("cloud-prod-us"), acmeCloud("cloud-prod-eu"),
	}
	return seeded
}

// TestCloudEnvSelectsItsContextOnEveryCommand pins the selection order every
// command applies: --context, then CHOREO_CONTEXT, then CHOREO_CLOUD_ENV's
// cloud-<env> context, then the selected one. whoami reports which context it
// resolved.
func TestCloudEnvSelectsItsContextOnEveryCommand(t *testing.T) {
	for name, tc := range map[string]struct {
		defaultContext string
		args           []string
		choreoContext  string
		cloudEnv       string
		want           string
	}{
		"the selected context, with nothing set": {
			defaultContext: "acme", want: "acme",
		},
		"CHOREO_CLOUD_ENV over the selected context": {
			defaultContext: "acme", cloudEnv: "prod-us", want: "cloud-prod-us",
		},
		"CHOREO_CLOUD_ENV over another region selected by a login": {
			defaultContext: "cloud-prod-eu", cloudEnv: "prod-us", want: "cloud-prod-us",
		},
		"CHOREO_CLOUD_ENV=prod as prod-us": {
			defaultContext: "acme", cloudEnv: "prod", want: "cloud-prod-us",
		},
		"CHOREO_CONTEXT over CHOREO_CLOUD_ENV": {
			defaultContext: "acme", choreoContext: "beta", cloudEnv: "prod-us", want: "beta",
		},
		"--context over CHOREO_CONTEXT and CHOREO_CLOUD_ENV": {
			defaultContext: "cloud-prod-eu", args: []string{"--context", "acme"},
			choreoContext: "beta", cloudEnv: "prod-us", want: "acme",
		},
	} {
		t.Run(name, func(t *testing.T) {
			keyring.MockInit()
			shell, out, errOut := newShell(t)
			installLogin(t, shell, cloudEnvDocument(tc.defaultContext))
			t.Setenv("CHOREO_CONTEXT", tc.choreoContext)
			t.Setenv(app.CloudEnvVar, tc.cloudEnv)

			args := append([]string{"whoami", "--output", "json"}, tc.args...)
			if code := shell.Run(args); code != exit.OK {
				t.Fatalf("exit code = %d, want %d; stderr: %s", code, exit.OK, errOut)
			}
			if report := decodeWhoamiReport(t, out.Bytes()); report.Context != tc.want {
				t.Errorf("context = %q, want %q", report.Context, tc.want)
			}
		})
	}
}

// TestCloudEnvWithoutItsContextNamesLogin proves a CHOREO_CLOUD_ENV whose
// cloud-<env> context this machine does not have is refused, on commands that
// resolve the selection each of their own ways, with the login that writes it
// rather than acting on the selected context.
func TestCloudEnvWithoutItsContextNamesLogin(t *testing.T) {
	for _, args := range [][]string{{"whoami"}, {"doctor"}, {"logout"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			keyring.MockInit()
			shell, _, errOut := newShell(t)
			seeded := identityOnlyDocument()
			seeded.DefaultContext = "cloud-prod-us"
			seeded.Contexts = []contexts.Context{acmeCloud("cloud-prod-us")}
			installLogin(t, shell, seeded)
			t.Setenv("CHOREO_CONTEXT", "")
			t.Setenv(app.CloudEnvVar, "prod-eu")

			if code := shell.Run(args); code != exit.NotFound {
				t.Fatalf("exit code = %d, want %d (not found); stderr: %s", code, exit.NotFound, errOut)
			}
			requireRefusal(t, errOut.String(), "contexts.unknown_context")
			for _, want := range []string{`"cloud-prod-eu"`, "choreo login"} {
				if !strings.Contains(errOut.String(), want) {
					t.Errorf("the refusal does not name %s:\n%s", want, errOut)
				}
			}
		})
	}
}

// TestCloudEnvThatIsNotAnEnvironmentNameIsRefused proves a malformed
// CHOREO_CLOUD_ENV is refused on a command other than login too, rather than
// ignored in favour of the selected context.
func TestCloudEnvThatIsNotAnEnvironmentNameIsRefused(t *testing.T) {
	keyring.MockInit()
	shell, _, errOut := newShell(t)
	installLogin(t, shell, cloudEnvDocument("acme"))
	t.Setenv("CHOREO_CONTEXT", "")
	t.Setenv(app.CloudEnvVar, "Prod US")

	if code := shell.Run([]string{"whoami"}); code != exit.Usage {
		t.Fatalf("exit code = %d, want %d (usage); stderr: %s", code, exit.Usage, errOut)
	}
	requireRefusal(t, errOut.String(), "shell.invalid_argument")
}
