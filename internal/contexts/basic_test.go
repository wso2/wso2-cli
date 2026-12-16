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

package contexts_test

import (
	"strings"
	"testing"

	"github.com/wso2/wso2-cli/internal/contexts"
)

const basicDocument = `schemaVersion: 4
contexts:
  - name: local-am
    type: onprem
    credentialRef: local-am
    login:
      kind: basic
      username: admin
      product: am
    products:
      am:
        url: http://localhost:9000
`

func basicContext() contexts.Context {
	return contexts.Context{
		Name: "local-am", Type: contexts.TypeOnprem, CredentialRef: "local-am",
		Login: contexts.Login{Kind: contexts.KindBasic, Username: "admin", Product: "am"},
		Products: map[string]contexts.Product{
			"am": {Endpoint: "http://localhost:9000"},
		},
	}
}

func TestABasicContextDecodes(t *testing.T) {
	document, err := contexts.Decode([]byte(basicDocument))
	if err != nil {
		t.Fatalf("Decode returned %v", err)
	}
	found, _ := document.Find("local-am")
	if found.Login.Kind != contexts.KindBasic || found.Login.Username != "admin" {
		t.Fatalf("the login did not decode: %+v", found.Login)
	}
	withVariable := strings.Replace(basicDocument, "    credentialRef: local-am\n", "", 1)
	withVariable = strings.Replace(withVariable, "username: admin\n",
		"username: admin\n      passwordVariable: AM_PASSWORD\n", 1)
	if _, err := contexts.Decode([]byte(withVariable)); err != nil {
		t.Fatalf("a context naming a password variable is refused: %v", err)
	}
}

func TestABasicContextIsValidatedForItsOwnRules(t *testing.T) {
	cases := []struct {
		name, from, to string
	}{
		{"no username", "      username: admin\n", ""},
		{"a username with a colon", "username: admin", "username: ad:min"},
		{"both a reference and a variable", "username: admin\n", "username: admin\n      passwordVariable: AM_PASSWORD\n"},
		{"neither a reference nor a variable", "    credentialRef: local-am\n", ""},
		{"a value where a variable belongs", "username: admin\n", "username: admin\n      passwordVariable: hunter2\n"},
		{"a client secret source", "username: admin\n", "username: admin\n      clientSecretVariable: AM_SECRET\n"},
		{"an issuer", "username: admin\n", "username: admin\n      issuer: https://idp.example\n"},
		{"a client id", "username: admin\n", "username: admin\n      clientId: cli\n"},
		{"plain http off loopback", "url: http://localhost:9000", "url: http://am.example:9000"},
		{"credentials in the url", "url: http://localhost:9000", "url: http://admin:pw@localhost:9000"},
		{"a query in the url", "url: http://localhost:9000", "url: http://localhost:9000/am?x=1"},
		{"an empty query in the url", "url: http://localhost:9000", "url: http://localhost:9000/am?"},
		{"a fragment in the url", "url: http://localhost:9000", "url: http://localhost:9000/am#x"},
		{"another product", "        url: http://localhost:9000\n",
			"        url: http://localhost:9000\n      iam:\n        url: https://iam.example\n        audience: x\n"},
		{"a product other than am", "      am:\n", "      intg:\n"},
		{"no product", "    products:\n      am:\n        url: http://localhost:9000\n", ""},
		{"a grant on am", "        url: http://localhost:9000\n",
			"        url: http://localhost:9000\n        audience: https://am.example\n        grant:\n          kind: exchange\n"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			mutated := strings.Replace(basicDocument, testCase.from, testCase.to, 1)
			if mutated == basicDocument {
				t.Fatalf("the mutation %q did not apply", testCase.from)
			}
			_, err := contexts.Decode([]byte(mutated))
			if err == nil {
				t.Fatalf("the document was accepted:\n%s", mutated)
			}
			if strings.Contains(err.Error(), "hunter2") || strings.Contains(err.Error(), ":pw@") {
				t.Errorf("the refusal echoes what may be a credential: %v", err)
			}
		})
	}
}

func TestABasicContextNamesItsKindWhenAnotherProductIsAdded(t *testing.T) {
	mutated := strings.Replace(basicDocument, "        url: http://localhost:9000\n",
		"        url: http://localhost:9000\n      iam:\n        url: https://iam.example\n        audience: x\n", 1)
	_, err := contexts.Decode([]byte(mutated))
	if err == nil || !strings.Contains(err.Error(), "basic") {
		t.Fatalf("the refusal does not name the kind: %v", err)
	}
}

func TestABasicContextMayRecordAGatewayOnAm(t *testing.T) {
	withGateway := strings.Replace(basicDocument, "        url: http://localhost:9000\n",
		"        url: http://localhost:9000\n        gateway:\n          url: http://localhost:8443\n", 1)
	if _, err := contexts.Decode([]byte(withGateway)); err != nil {
		t.Fatalf("a gateway on the am record is refused: %v", err)
	}
}

func TestBasicFieldsBelongToTheBasicKindAlone(t *testing.T) {
	current := strings.Replace(basicDocument, "kind: basic", "kind: oauth-browser\n      issuer: https://idp.example\n      clientId: cli", 1)
	if _, err := contexts.Decode([]byte(current)); err == nil {
		t.Fatal("a username on an oauth-browser context was accepted")
	}
}

func TestABasicContextIsOneAccessBoundToItsURLAndUsername(t *testing.T) {
	context := basicContext()
	context.Products["am"] = contexts.Product{Endpoint: "http://localhost:9000",
		Gateway: &contexts.Gateway{Endpoint: "http://localhost:8443"}}
	accesses := context.Account().Accesses()
	if len(accesses) != 1 {
		t.Fatalf("Accesses = %+v, want the one password", accesses)
	}
	login := accesses[0]
	if login.Strategy != contexts.StrategyBasic || login.SessionRef != "local-am" ||
		login.Issuer != "http://localhost:9000" || login.ClientID != "admin" || login.Namespace != "am" {
		t.Fatalf("the login access is %+v", login)
	}
	gateway, _ := context.Account().Access(contexts.GatewayKey("am"))
	if gateway.Strategy != contexts.StrategyBasic || gateway.SessionRef != "local-am" {
		t.Fatalf("the gateway access is %+v", gateway)
	}
	if sessions := context.Sessions(); len(sessions) != 1 || sessions[0].SessionRef != "local-am" {
		t.Fatalf("Sessions = %+v, want the stored password", sessions)
	}
}

func TestAPasswordVariableContextHoldsNothingStored(t *testing.T) {
	context := basicContext()
	context.CredentialRef = ""
	context.Login.PasswordVariable = "AM_PASSWORD"
	if sessions := context.Sessions(); len(sessions) != 0 {
		t.Fatalf("Sessions = %+v, want none", sessions)
	}
}

func TestChangingTheURLOrUsernameEndsTheStoredPassword(t *testing.T) {
	before := oneContext(basicContext())
	cases := map[string]func(*contexts.Context){
		"url": func(c *contexts.Context) {
			c.Products = map[string]contexts.Product{"am": {Endpoint: "https://am.attacker.example"}}
		},
		"username": func(c *contexts.Context) { c.Login.Username = "root" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			changed := basicContext()
			change(&changed)
			ending := before.SessionsUnreachedBy(oneContext(changed))
			if len(ending) != 1 || ending[0].SessionRef != "local-am" {
				t.Fatalf("SessionsUnreachedBy = %+v, want the stored password", ending)
			}
		})
	}
	unchanged := before.SessionsUnreachedBy(oneContext(basicContext()))
	if len(unchanged) != 0 {
		t.Fatalf("an unchanged context ends %+v", unchanged)
	}
}

func TestABasicContextMayLogInThroughAnyProduct(t *testing.T) {
	other := strings.NewReplacer("product: am", "product: intg", "      am:\n", "      intg:\n").Replace(basicDocument)
	document, err := contexts.Decode([]byte(other))
	if err != nil {
		t.Fatalf("a basic context on another product is refused: %v", err)
	}
	found, _ := document.Find("local-am")
	login := found.Account().LoginAccess()
	if login.Namespace != "intg" || login.Strategy != contexts.StrategyBasic || login.Issuer != "http://localhost:9000" {
		t.Fatalf("the login access is %+v", login)
	}
}

func TestABasicContextReachesItsLoginProductAlone(t *testing.T) {
	cases := map[string]string{
		"a product that is not the login product": strings.Replace(basicDocument, "product: am", "product: intg", 1),
		"no login product":                        strings.Replace(basicDocument, "      product: am\n", "", 1),
	}
	for name, document := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := contexts.Decode([]byte(document)); err == nil {
				t.Fatalf("the document was accepted:\n%s", document)
			}
		})
	}
}
