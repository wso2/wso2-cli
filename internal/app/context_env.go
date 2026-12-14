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
	"fmt"
	"os"

	"github.com/wso2/wso2-cli/internal/contexts"
	"github.com/wso2/wso2-cli/sdk/problem"
)

// namedContext is the context a command names ahead of the document's
// selected one: flagName (the --context flag), else CHOREO_CONTEXT, else
// cloud-<env> for the Choreo Cloud environment CHOREO_CLOUD_ENV names, else
// the empty string. Every command applies this order, so CHOREO_CLOUD_ENV
// reaches the same region on every command and not only on choreo login.
//
// cloudEnv is that environment when CHOREO_CLOUD_ENV is what named the
// context, so a missing one can be refused with the login that creates it. A
// CHOREO_CLOUD_ENV that is not an environment name is refused.
func namedContext(flagName string) (name, cloudEnv string, err error) {
	if flagName != "" {
		return flagName, "", nil
	}
	if name := os.Getenv("CHOREO_CONTEXT"); name != "" {
		return name, "", nil
	}
	if os.Getenv(CloudEnvVar) == "" {
		return "", "", nil
	}
	env, err := cloudEnvironmentName()
	if err != nil {
		return "", "", err
	}
	return cloudContextName(env), env, nil
}

// selectNamed selects name from document. When CHOREO_CLOUD_ENV named a
// context the document does not declare, the refusal says that choreo login
// writes it, rather than pointing at the contexts the document does declare.
func selectNamed(document contexts.Document, name, cloudEnv string) (contexts.Selection, error) {
	selected, err := document.Select(name)
	if err == nil || cloudEnv == "" {
		return selected, err
	}
	if _, found := document.Find(name); found {
		return selected, err
	}
	return selected, missingCloudContext(name, cloudEnv)
}

// missingCloudContext refuses a command whose CHOREO_CLOUD_ENV names an
// environment this machine has not signed in to. The code is the one any
// unknown context name is refused with.
func missingCloudContext(name, env string) problem.Problem {
	return problem.New(problem.CategoryNotFound, "contexts.unknown_context",
		fmt.Sprintf("%s=%s selects context %q, which is not configured", CloudEnvVar, env, name)).
		WithRecovery(fmt.Sprintf("Run choreo login with %s=%s to create it and sign in, or unset %s.",
			CloudEnvVar, env, CloudEnvVar))
}
