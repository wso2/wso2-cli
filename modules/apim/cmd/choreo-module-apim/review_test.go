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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2/wso2-cli/sdk/module"
	"github.com/wso2/wso2-cli/sdk/problem"
	"github.com/wso2/wso2-cli/sdk/testkit"
)

func TestCreatingAnAPIRefusesAFileOfMoreThanOneDocument(t *testing.T) {
	_, err := createRESTAPIRequest([]byte(helloAPIDocument+"---\n"+helloAPIDocument), "shop")
	var refusal problem.Problem
	if !errors.As(err, &refusal) || !strings.Contains(refusal.Message, "more than one YAML document") {
		t.Fatalf("err = %v", err)
	}
}

func TestCreatingAnAPIRefusesAnUpstreamWithNeitherURLNorRef(t *testing.T) {
	doc := strings.Replace(helloAPIDocument, "url: http://mockapi-c1:8080", `url: ""`, 1)
	_, err := createRESTAPIRequest([]byte(doc), "shop")
	var refusal problem.Problem
	if !errors.As(err, &refusal) || !strings.Contains(refusal.Message, "url or ref") {
		t.Fatalf("err = %v", err)
	}
}

func TestAnAnswerThatIsNotJSONIsReportedAsSuchNotAsUnreachable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`<html>proxy</html>`))
	}))
	t.Cleanup(server.Close)
	outcome := testkit.Run(context.Background(), moduleOptions(), commands().Commands(), testkit.Invocation{
		Command: []string{"project", "list"},
		Context: module.Context{Name: "c1", Endpoint: server.URL},
		Access:  &testkit.Access{Token: "control-plane-token"},
	})
	if outcome.Problem == nil || outcome.Problem.Code != "apim.unexpected_answer" ||
		outcome.Problem.Category != problem.CategoryProductService {
		t.Fatalf("problem %+v", outcome.Problem)
	}
}

func TestAPIListRefusesAPositionalArgument(t *testing.T) {
	outcome := testkit.Run(context.Background(), moduleOptions(), commands().Commands(), testkit.Invocation{
		Command:   []string{"api", "list"},
		Arguments: []string{"shop"},
		Context:   module.Context{Name: "c1", Endpoint: "http://127.0.0.1:1"},
		Access:    &testkit.Access{Token: "control-plane-token"},
	})
	if outcome.Problem == nil || outcome.Problem.Code != "apim.invalid_argument" {
		t.Fatalf("problem %+v", outcome.Problem)
	}
}

func TestAnIndentedBodyPastTheLimitIsReturnedAsSent(t *testing.T) {
	body := []byte("[" + strings.Repeat("1,", invocationBodyLimit/2-1) + "1]")
	if got, _ := readableBody(body, false); got != string(body) {
		t.Fatalf("a body whose indented form passes the limit was indented to %d bytes", len(got))
	}
}

func TestADeeplyNestedBodyIsNotIndented(t *testing.T) {
	body := []byte(strings.Repeat("[", 10000) + strings.Repeat("]", 10000))
	if got, _ := readableBody(body, false); got != string(body) {
		t.Fatalf("a deeply nested body was indented to %d bytes", len(got))
	}
}

func TestABodyCutInsideACharacterLosesOnlyThatCharacter(t *testing.T) {
	body := []byte("héllo")
	got, encoding := readableBody(body[:2], true)
	if got != "h" || encoding != "" {
		t.Fatalf("got %q (%s)", got, encoding)
	}
}

func TestABodyThatIsNotTextIsReturnedInBase64(t *testing.T) {
	got, encoding := readableBody([]byte{0xff, 0xfe, 0x00, 0x80, 'a'}, false)
	if encoding != "base64" || got != "//4AgGE=" {
		t.Fatalf("got %q (%s)", got, encoding)
	}
}

func TestAnUntruncatedBodyEndingMidCharacterIsReturnedInBase64(t *testing.T) {
	got, encoding := readableBody([]byte{0xc3}, false)
	if encoding != "base64" || got != "ww==" {
		t.Fatalf("got %q (%s)", got, encoding)
	}
}

func TestAnAudienceThatIsNotOneShellWordIsQuotedInTheRecovery(t *testing.T) {
	if got := shellWord("https://api.example.test/hello?tenant=a&b"); got != "'https://api.example.test/hello?tenant=a&b'" {
		t.Fatalf("got %s", got)
	}
	if got := shellWord("https://api.example.test/hello"); got != "https://api.example.test/hello" {
		t.Fatalf("got %s", got)
	}
}
