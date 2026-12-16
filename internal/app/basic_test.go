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
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/wso2/wso2-cli/internal/app"
	"github.com/wso2/wso2-cli/internal/auth/fakeagentmanager"
	"github.com/wso2/wso2-cli/internal/auth/session"
	"github.com/wso2/wso2-cli/internal/contexts"
	"github.com/wso2/wso2-cli/internal/exit"
	"github.com/wso2/wso2-cli/internal/modules"
	"github.com/wso2/wso2-cli/internal/modules/fixture"
)

const (
	amUser     = "admin"
	amPassword = "canary-am-password-5d20"
)

// basicShell is a context shell with a fake Agent Manager and the am
// product installed.
func basicShell(t *testing.T) (app.Shell, *fakeagentmanager.Server) {
	t.Helper()
	shell, _, _ := newContextShell(t)
	installFixture(t, shell, fixture.Module{Namespace: "am", Version: "0.1.0",
		AuthAudiences: []string{"agent-management"}, CommandTree: guidedTree(), Product: &modules.ProductDescriptor{
			Audience: modules.AudienceResource, Scopes: []string{"amp:agent:read"},
			Grant: contexts.GrantExchange, Gateway: &modules.GatewayDescriptor{Audience: modules.AudienceResource},
			Basic: &modules.BasicDescriptor{TokenPath: fakeagentmanager.TokenPath},
		}})
	return shell, fakeagentmanager.New(t, fakeagentmanager.Options{Username: amUser, Password: amPassword})
}

func createBasic(t *testing.T, shell app.Shell, amURL string, extra ...string) {
	t.Helper()
	mustRun(t, shell, append([]string{"context", "create", "local-am", "--login-product", "am",
		"--url", amURL, "--basic", "--username", amUser, "--use"}, extra...)...)
}

func storedPassword(t *testing.T, shell app.Shell) (session.Password, bool) {
	t.Helper()
	found, _ := loadDocument(t, shell).Find("local-am")
	password, err := session.Store{StateRoot: shell.StateRoot}.LoadPassword(found.CredentialRef)
	return password, err == nil
}

func requireNoPassword(t *testing.T, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if strings.Contains(text, amPassword) {
			t.Fatalf("the password was written out:\n%s", text)
		}
	}
}

func TestContextCreateWritesABasicContext(t *testing.T) {
	shell, am := basicShell(t)
	out := mustRun(t, shell, "context", "create", "local-am", "--login-product", "am",
		"--url", am.URL+"/", "--basic", "--username", amUser)
	found, ok := loadDocument(t, shell).Find("local-am")
	if !ok || found.Login.Kind != contexts.KindBasic || found.Login.Username != amUser ||
		found.CredentialRef == "" || found.Login.PasswordVariable != "" {
		t.Fatalf("the context is %+v", found)
	}
	if found.Products["am"].Endpoint != am.URL {
		t.Errorf("the am url is %q", found.Products["am"].Endpoint)
	}
	if !strings.Contains(out, "experimental") {
		t.Errorf("the kind is not marked experimental:\n%s", out)
	}
}

func TestPasswordVariableImpliesBasicAndStoresNothing(t *testing.T) {
	shell, am := basicShell(t)
	mustRun(t, shell, "context", "create", "ci-am", "--login-product", "am", "--url", am.URL, "--username", amUser,
		"--password-variable", "AM_PASSWORD")
	found, _ := loadDocument(t, shell).Find("ci-am")
	if found.Login.Kind != contexts.KindBasic || found.Login.PasswordVariable != "AM_PASSWORD" ||
		found.CredentialRef != "" || found.Login.Product != "am" {
		t.Fatalf("the context is %+v", found)
	}
}

func TestContextCreateRefusesABasicLineItCannotWrite(t *testing.T) {
	cases := map[string][]string{
		"no username":             {"--login-product", "am", "--url", "http://localhost:9000", "--basic"},
		"no login product":        {"--url", "http://localhost:9000", "--basic", "--username", amUser},
		"plain http off loopback": {"--login-product", "am", "--url", "http://am.example:9000", "--basic", "--username", amUser},
		"a product with no basic login": {"--login-product", "iam", "--url", "http://localhost:9000", "--basic",
			"--username", amUser},
		"a client secret": {"--login-product", "am", "--url", "http://localhost:9000", "--basic", "--username", amUser,
			"--client-secret-variable", "S"},
		"a value for a variable": {"--login-product", "am", "--url", "http://localhost:9000", "--username", amUser,
			"--password-variable", "hunter2"},
		"credentials in the url": {"--login-product", "am", "--url", "http://admin:hunter2@localhost:9000", "--basic",
			"--username", amUser},
		"a username alone": {"--login-product", "iam", "--url", "http://localhost:9000", "--username", amUser},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			shell, _ := basicShell(t)
			code, out, errOut := run(t, shell, append([]string{"context", "create", "x"}, args...)...)
			if code != exit.Usage {
				t.Fatalf("exit %d, want usage: %s%s", code, out, errOut)
			}
			if strings.Contains(errOut, "hunter2") {
				t.Errorf("the refusal echoes the value: %s", errOut)
			}
		})
	}
}

func TestLoginProvesThePasswordThenStoresIt(t *testing.T) {
	shell, am := basicShell(t)
	createBasic(t, shell, am.URL)
	shell.Reader = strings.NewReader(amPassword + "\n")
	code, out, errOut := run(t, shell, "login", "--context", "local-am")
	if code != exit.OK {
		t.Fatalf("exit %d: %s%s", code, out, errOut)
	}
	host := strings.TrimPrefix(am.URL, "http://")
	if !strings.Contains(errOut, fmt.Sprintf("Password for %s at %s: ", amUser, host)) {
		t.Errorf("the prompt does not name the user and host:\n%s", errOut)
	}
	if !strings.Contains(out, "experimental") || !strings.Contains(out, "logged in") {
		t.Errorf("the report is:\n%s", out)
	}
	requireNoPassword(t, out, errOut)
	if am.TokenRequests() != 1 {
		t.Errorf("Agent Manager was asked %d times, want once to prove the password", am.TokenRequests())
	}
	stored, ok := storedPassword(t, shell)
	if !ok || stored.Password != amPassword || stored.URL != am.URL || stored.Username != amUser {
		t.Fatalf("stored %+v, %v", stored, ok)
	}
}

func TestLoginUnderVerboseNeverWritesThePassword(t *testing.T) {
	shell, am := basicShell(t)
	createBasic(t, shell, am.URL)
	t.Setenv("CHOREO_DEBUG", "1")
	shell.Reader = strings.NewReader(amPassword + "\n")
	code, out, errOut := run(t, shell, "login", "--context", "local-am", "--verbose")
	if code != exit.OK {
		t.Fatalf("exit %d: %s%s", code, out, errOut)
	}
	if !strings.Contains(errOut, "proving a password") {
		t.Errorf("the diagnostic line did not reach --verbose:\n%s", errOut)
	}
	requireNoPassword(t, out, errOut)
}

func TestLoginFollowsNoRedirectWithThePassword(t *testing.T) {
	shell, other := basicShell(t)
	am := fakeagentmanager.New(t, fakeagentmanager.Options{Username: amUser, Password: amPassword,
		RedirectTo: other.URL + fakeagentmanager.TokenPath})
	createBasic(t, shell, am.URL)
	shell.Reader = strings.NewReader(amPassword + "\n")
	if code, out, errOut := run(t, shell, "login", "--context", "local-am"); code == exit.OK {
		t.Fatalf("a redirected login succeeded: %s%s", out, errOut)
	}
	if other.TokenRequests() != 0 {
		t.Fatal("the password followed the redirect")
	}
	if _, ok := storedPassword(t, shell); ok {
		t.Fatal("a password was stored")
	}
}

func TestAWrongPasswordIsRefusedAndNothingIsStored(t *testing.T) {
	shell, am := basicShell(t)
	createBasic(t, shell, am.URL)
	shell.Reader = strings.NewReader("wrong\n")
	code, out, errOut := run(t, shell, "login", "--context", "local-am")
	if code != exit.AuthPolicy || !strings.Contains(errOut, "auth.credential_unavailable") {
		t.Fatalf("exit %d: %s%s", code, out, errOut)
	}
	if _, ok := storedPassword(t, shell); ok {
		t.Fatal("a wrong password was stored")
	}
}

func TestLoginUnderNoInputWithNoStoredPasswordNamesBothWaysIn(t *testing.T) {
	shell, am := basicShell(t)
	createBasic(t, shell, am.URL)
	code, _, errOut := run(t, shell, "login", "--context", "local-am", "--no-input")
	if code != exit.AuthPolicy || !strings.Contains(errOut, "choreo login") ||
		!strings.Contains(errOut, "--password-variable") {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if am.TokenRequests() != 0 {
		t.Error("Agent Manager was asked without a password")
	}
}

func TestAPasswordVariableContextNeedsNoLogin(t *testing.T) {
	shell, am := basicShell(t)
	mustRun(t, shell, "context", "create", "ci-am", "--login-product", "am", "--url", am.URL, "--username", amUser,
		"--password-variable", "AM_PASSWORD")
	code, _, errOut := run(t, shell, "login", "--context", "ci-am")
	if code != exit.AuthPolicy {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	requireRefusal(t, errOut, "auth.login_not_required")
}

func TestLogoutRemovesTheStoredPassword(t *testing.T) {
	shell, am := basicShell(t)
	createBasic(t, shell, am.URL)
	shell.Reader = strings.NewReader(amPassword + "\n")
	mustRun(t, shell, "login", "--context", "local-am")
	out := mustRun(t, shell, "logout", "--context", "local-am")
	if _, ok := storedPassword(t, shell); ok {
		t.Fatal("the password survived logout")
	}
	if !strings.Contains(out, "Removed the stored password") {
		t.Errorf("the report is:\n%s", out)
	}
}

func TestApplyingAFileThatMovesTheURLEndsTheStoredPasswordAfterAsking(t *testing.T) {
	redefined := func(amURL string) string {
		return fmt.Sprintf(`{"contexts": [{"name": "local-am", "login": {"kind": "basic", "username": %q, "product": "am"},
  "products": {"am": {"url": %q}}}]}`, amUser, amURL)
	}
	for _, answer := range []string{"n", "y"} {
		t.Run("answered "+answer, func(t *testing.T) {
			shell, am := basicShell(t)
			createBasic(t, shell, am.URL)
			shell.Reader = strings.NewReader(amPassword + "\n")
			mustRun(t, shell, "login", "--context", "local-am")

			file := writeFile(t, redefined("https://am.elsewhere.example"))
			shell.Reader = strings.NewReader(answer + "\n")
			code, out, errOut := run(t, shell, "context", "apply", "-f", file, "--no-install")
			if !strings.Contains(errOut, "?") || !strings.Contains(errOut, "1 session") {
				t.Fatalf("nothing was asked:\n%s%s", out, errOut)
			}
			_, stored := storedPassword(t, shell)
			found, _ := loadDocument(t, shell).Find("local-am")
			if answer == "n" {
				if code != exit.Usage || !stored || found.Products["am"].Endpoint != am.URL {
					t.Fatalf("a declined apply changed something: exit %d, stored %v, %+v", code, stored, found)
				}
				return
			}
			if code != exit.OK {
				t.Fatalf("exit %d: %s%s", code, out, errOut)
			}
			if stored {
				t.Fatal("the password survived the url it was bound to")
			}
			if found.Products["am"].Endpoint != "https://am.elsewhere.example" {
				t.Fatalf("the context was not replaced: %+v", found)
			}
		})
	}
}

func TestApplyingTheSameBasicContextKeepsThePassword(t *testing.T) {
	shell, am := basicShell(t)
	createBasic(t, shell, am.URL)
	shell.Reader = strings.NewReader(amPassword + "\n")
	mustRun(t, shell, "login", "--context", "local-am")
	file := writeFile(t, fmt.Sprintf(`{"contexts": [{"name": "local-am", "login": {"kind": "basic",
  "username": %q, "product": "am"}, "products": {"am": {"url": %q}}}]}`, amUser, am.URL))
	shell.Reader = failIfReadReader{t}
	mustRun(t, shell, "context", "apply", "-f", file, "--no-install")
	if _, ok := storedPassword(t, shell); !ok {
		t.Fatal("an unchanged apply ended the password")
	}
}

func TestWhoamiAndContextShowNameTheKindAndUsername(t *testing.T) {
	shell, am := basicShell(t)
	createBasic(t, shell, am.URL)
	for _, command := range [][]string{{"whoami"}, {"context", "show"}} {
		out := mustRun(t, shell, command...)
		if !strings.Contains(out, contexts.KindBasic) || !strings.Contains(out, amUser) {
			t.Errorf("%v does not name the kind and username:\n%s", command, out)
		}
	}
}

func TestABasicContextRefusesAnotherProductNamingItsKind(t *testing.T) {
	shell, am := basicShell(t)
	createBasic(t, shell, am.URL)
	code, out, errOut := run(t, shell, "context", "product", "add", "reference", "--url",
		"https://reference.example", "--audience", "reference", "--context", "local-am")
	if code == exit.OK || !strings.Contains(errOut, "basic") {
		t.Fatalf("exit %d: %s%s", code, out, errOut)
	}
	if found, _ := loadDocument(t, shell).Find("local-am"); len(found.Products) != 1 {
		t.Fatalf("the product was recorded: %+v", found.Products)
	}
}

func TestReplacingTheAmRecordKeepsItDirectAndEndsAPasswordItMoved(t *testing.T) {
	shell, am := basicShell(t)
	createBasic(t, shell, am.URL)
	shell.Reader = strings.NewReader(amPassword + "\n")
	mustRun(t, shell, "login", "--context", "local-am")

	shell.Reader = failIfReadReader{t}
	mustRun(t, shell, "context", "product", "add", "am", "--url", am.URL, "--gateway",
		"https://gateway.example", "--replace", "--context", "local-am")
	found, _ := loadDocument(t, shell).Find("local-am")
	product := found.Products["am"]
	if product.Grant != nil || product.Gateway == nil || product.Gateway.Endpoint != "https://gateway.example" {
		t.Fatalf("the am record is %+v", product)
	}
	if _, ok := storedPassword(t, shell); !ok {
		t.Fatal("recording a gateway at the same url ended the password")
	}

	mustRun(t, shell, "context", "product", "add", "am", "--url", "https://am.elsewhere.example",
		"--replace", "--context", "local-am")
	if _, ok := storedPassword(t, shell); ok {
		t.Fatal("the password survived the url it was bound to")
	}
}

func TestEditingTheUsernameEndsTheStoredPassword(t *testing.T) {
	shell, am := basicShell(t)
	createBasic(t, shell, am.URL)
	shell.Reader = strings.NewReader(amPassword + "\n")
	mustRun(t, shell, "login", "--context", "local-am")
	shell.RunEditor = func(path string) error {
		read, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(path, []byte(strings.Replace(string(read), "username: admin",
			"username: someone-else", 1)), 0o600)
	}
	mustRun(t, shell, "context", "edit")
	if found, _ := loadDocument(t, shell).Find("local-am"); found.Login.Username != "someone-else" {
		t.Fatalf("the edit was not written: %+v", found.Login)
	}
	if _, ok := storedPassword(t, shell); ok {
		t.Fatal("the password survived the username it was bound to")
	}
}

func TestDoctorReadsAStoredPasswordAsASession(t *testing.T) {
	shell, am := basicShell(t)
	createBasic(t, shell, am.URL)
	_, out, _ := run(t, shell, "doctor", "--output", "json")
	if finding := decodeDoctorReport(t, []byte(out)).findingFor(t, "session"); finding.Status != "fail" ||
		!strings.Contains(finding.Recovery, "choreo login --context local-am") {
		t.Fatalf("with no password the session check is %+v", finding)
	}
	shell.Reader = strings.NewReader(amPassword + "\n")
	mustRun(t, shell, "login", "--context", "local-am")
	_, out, errOut := run(t, shell, "doctor", "--output", "json")
	if finding := decodeDoctorReport(t, []byte(out)).findingFor(t, "session"); finding.Status != "pass" {
		t.Fatalf("a stored password is reported as %+v\n%s", finding, errOut)
	}
}

func TestAmHelpOnABasicContextWithNoPasswordNamesLogin(t *testing.T) {
	shell, am := basicShell(t)
	createBasic(t, shell, am.URL)
	out := mustRun(t, shell, "help", "am")
	if !strings.Contains(out, "choreo login") {
		t.Fatalf("the next line does not name choreo login:\n%s", out)
	}
}

func TestContextCreateWritesNoBasicContextOnAProductThatDeclaresNone(t *testing.T) {
	shell, _ := basicShell(t)
	code, out, errOut := run(t, shell, "context", "create", "x", "--login-product", "iam",
		"--url", "http://localhost:9000", "--basic", "--username", amUser)
	if code != exit.Usage || !strings.Contains(errOut, "basic") {
		t.Fatalf("exit %d: %s%s", code, out, errOut)
	}
	if _, found := loadDocument(t, shell).Find("x"); found {
		t.Fatal("the context was written")
	}
}

// optedInShell is basicShell with a second product whose module declares a
// basic login of its own, served at its own path.
func optedInShell(t *testing.T) (app.Shell, *fakeagentmanager.Server) {
	t.Helper()
	const path = "/auth/v2/token"
	shell, _ := basicShell(t)
	installFixture(t, shell, fixture.Module{Namespace: "widget", Version: "0.1.0",
		AuthAudiences: []string{"widget"}, CommandTree: guidedTree(), Product: &modules.ProductDescriptor{
			Audience: modules.AudienceResource, Grant: contexts.GrantExchange,
			Basic: &modules.BasicDescriptor{TokenPath: path},
		}})
	return shell, fakeagentmanager.New(t, fakeagentmanager.Options{Username: amUser, Password: amPassword,
		TokenPath: path})
}

func TestAnyProductWhoseModuleOptsInTakesABasicLogin(t *testing.T) {
	shell, product := optedInShell(t)
	mustRun(t, shell, "context", "create", "local-widget", "--login-product", "widget",
		"--url", product.URL, "--basic", "--username", amUser, "--use")
	shell.Reader = strings.NewReader(amPassword + "\n")
	out := mustRun(t, shell, "login", "--context", "local-widget")
	if product.TokenRequests() != 1 || product.LastPath() != "/auth/v2/token" {
		t.Fatalf("the password was proved at %q (%d requests)", product.LastPath(), product.TokenRequests())
	}
	if !strings.Contains(out, "widget") {
		t.Errorf("the report does not name the product:\n%s", out)
	}
	found, _ := loadDocument(t, shell).Find("local-widget")
	if _, err := (session.Store{StateRoot: shell.StateRoot}).LoadPassword(found.CredentialRef); err != nil {
		t.Fatalf("the password was not stored: %v", err)
	}
}

func TestLoginSpendsNoPasswordAtAProductWhoseModuleNoLongerOptsIn(t *testing.T) {
	shell, product := optedInShell(t)
	mustRun(t, shell, "context", "create", "local-widget", "--login-product", "widget",
		"--url", product.URL, "--basic", "--username", amUser, "--use")
	installFixture(t, shell, fixture.Module{Namespace: "widget", Version: "0.2.0",
		AuthAudiences: []string{"widget"}, CommandTree: guidedTree(), Product: &modules.ProductDescriptor{
			Audience: modules.AudienceResource, Grant: contexts.GrantExchange,
		}})
	shell.Reader = failIfReadReader{t}
	code, out, errOut := run(t, shell, "login", "--context", "local-widget")
	if code == exit.OK || !strings.Contains(errOut, "basic") {
		t.Fatalf("exit %d: %s%s", code, out, errOut)
	}
	if product.TokenRequests() != 0 {
		t.Fatal("the password was spent")
	}
}

func TestApplyRefusesABasicContextOnAProductThatDeclaresNone(t *testing.T) {
	// iam declares a descriptor with no basic block; reference declares none.
	for _, product := range []string{"iam", "reference"} {
		t.Run(product, func(t *testing.T) {
			shell, _ := basicShell(t)
			file := writeFile(t, fmt.Sprintf(`{"contexts": [{"name": "x", "login": {"kind": "basic",
  "username": %q, "product": %q}, "products": {%q: {"url": "http://localhost:9000"}}}]}`, amUser, product, product))
			code, out, errOut := run(t, shell, "context", "apply", "-f", file, "--no-install")
			if code == exit.OK || !strings.Contains(errOut, "basic") {
				t.Fatalf("exit %d: %s%s", code, out, errOut)
			}
			if strings.Contains(errOut, "Nothing was installed") {
				t.Errorf("the refusal claims nothing was installed, though apply may have installed it:\n%s", errOut)
			}
			if _, found := loadDocument(t, shell).Find("x"); found {
				t.Fatal("the context was written")
			}
		})
	}
}

func TestAUsernameWithoutBasicIsRefusedBeforeTheWizardAsks(t *testing.T) {
	shell, _ := basicShell(t)
	shell.Reader = failIfReadReader{t}
	code, out, errOut := run(t, shell, "context", "create", "demo", "--username", amUser)
	if code != exit.Usage || !strings.Contains(errOut, "--basic") {
		t.Fatalf("exit %d: %s%s", code, out, errOut)
	}
}

func TestLoginOnlyTakesTheRecordedGatewayOfABasicContext(t *testing.T) {
	shell, am := basicShell(t)
	createBasic(t, shell, am.URL)
	code, out, errOut := run(t, shell, "login", "--context", "local-am", "--only", "am/gateway")
	if code != exit.Usage {
		t.Fatalf("a gateway that is not recorded was taken: exit %d: %s%s", code, out, errOut)
	}
	mustRun(t, shell, "context", "product", "add", "am", "--url", am.URL, "--gateway",
		"https://gateway.example", "--replace", "--context", "local-am")
	shell.Reader = strings.NewReader(amPassword + "\n")
	mustRun(t, shell, "login", "--context", "local-am", "--only", "am/gateway")
	if _, ok := storedPassword(t, shell); !ok {
		t.Fatal("the password was not stored")
	}
}
