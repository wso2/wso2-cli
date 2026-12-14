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
	"strings"
	"testing"

	"github.com/wso2/wso2-cli/internal/contexts"
	"github.com/wso2/wso2-cli/internal/modules"
)

// A password variable under the module's own prefix would otherwise be
// passed through to the module, which is handed every CHOREO_AM_ variable.
func TestAPasswordVariableIsWithheldFromTheModuleEvenUnderItsPrefix(t *testing.T) {
	const variable = "CHOREO_AM_PASSWORD"
	t.Setenv(variable, "canary-am-password-0e7a")
	t.Setenv("CHOREO_AM_REGION", "local")
	identity := contexts.Context{
		Name: "ci-am", Type: contexts.TypeOnprem,
		Login: contexts.Login{Kind: contexts.KindBasic, Username: "admin", PasswordVariable: variable,
			Product: contexts.BasicProduct},
		Products: map[string]contexts.Product{contexts.BasicProduct: {Endpoint: "https://am.example"}},
	}.Account()
	environment := strings.Join(modules.SanitizedEnvironment(contexts.BasicProduct,
		credentialVariables(identity)...), "\n")
	if strings.Contains(environment, variable) || strings.Contains(environment, "canary-am-password") {
		t.Fatalf("the module environment carries the password:\n%s", environment)
	}
	if !strings.Contains(environment, "CHOREO_AM_REGION=local") {
		t.Fatalf("the module's own variables were withheld too:\n%s", environment)
	}
}
