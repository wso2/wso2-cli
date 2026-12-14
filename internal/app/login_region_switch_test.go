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
	"testing"

	"github.com/wso2/wso2-cli/internal/contexts"
	"github.com/wso2/wso2-cli/internal/exit"
)

// TestCloudLoginAsksTheSignInPageToHideTheRegionSwitch proves every browser
// authorization a Choreo Cloud context sends carries hide_region_switch=true:
// the login's, the products' that chain after it without a prompt, and those
// at an organization's own endpoints. The region is chosen before the browser
// opens, so the sign-in page's region dropdown would take the login to an
// identity provider that cannot complete it.
func TestCloudLoginAsksTheSignInPageToHideTheRegionSwitch(t *testing.T) {
	login := newSignedInCloudOrgs(t)
	useProductSessions(t, login.shell, contexts.ProductSessionsBrowser)
	login.run(t, "login")
	login.run(t, "org", "use", betaUnit.ID)

	authorizations := login.issuer.Authorizations()
	paths := login.issuer.AuthorizationPaths()
	silent, organization := false, false
	for index, query := range authorizations {
		if got := query.Get("hide_region_switch"); got != "true" {
			t.Errorf("authorization %d at %q carries hide_region_switch=%q, want true", index, paths[index], got)
		}
		silent = silent || query.Get("prompt") == "none"
		organization = organization || paths[index] == "/ou/"+betaUnit.ID+"/authorize"
	}
	if !silent || !organization {
		t.Fatalf("the run did not cover a chained (prompt=none: %t) and an organization (%t) authorization: %v",
			silent, organization, paths)
	}
}

// TestLoginOffChoreoCloudSendsNoRegionSwitchParameter proves a login against
// any other issuer leaves the parameter out: it is Choreo Cloud's sign-in
// flow's to read, and nobody else's.
func TestLoginOffChoreoCloudSendsNoRegionSwitchParameter(t *testing.T) {
	shell, _, errOut, issuer := newCreatingLogin(t)

	code := shell.Run([]string{"login", "--url", issuer.URL, "--client-id", "wso2-cli", "--context", "customer"})
	if code != exit.OK {
		t.Fatalf("login failed: exit %d, stderr %s", code, errOut)
	}

	authorizations := issuer.Authorizations()
	if len(authorizations) == 0 {
		t.Fatal("the login sent no authorization request")
	}
	for index, query := range authorizations {
		if query.Has("hide_region_switch") {
			t.Errorf("authorization %d carries hide_region_switch=%q, want none", index, query.Get("hide_region_switch"))
		}
	}
}
