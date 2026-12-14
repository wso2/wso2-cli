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
	"bytes"
	"strings"
	"testing"
	"time"

	keyring "github.com/zalando/go-keyring"

	"github.com/wso2/wso2-cli/internal/auth/fakeissuer"
	"github.com/wso2/wso2-cli/internal/contexts"
	"github.com/wso2/wso2-cli/internal/contexts/fixture"
	"github.com/wso2/wso2-cli/internal/exit"
	"github.com/wso2/wso2-cli/internal/output"
)

// TestARegionLoginThatTimesOutSuggestsTheOtherRegion: a person whose
// organization is in the other region signs in and finds nothing to pick, so
// the sign-in never comes back.
func TestARegionLoginThatTimesOutSuggestsTheOtherRegion(t *testing.T) {
	for _, testCase := range []struct{ env, other string }{
		{"prod-us", "choreo login --region eu"},
		{"prod-eu", "choreo login --region us"},
	} {
		t.Run(testCase.env, func(t *testing.T) {
			keyring.MockInit()
			t.Setenv("CHOREO_CONTEXT", "")
			t.Setenv("CHOREO_NO_INPUT", "")
			t.Setenv(CloudEnvVar, "")
			previous := loginDeadline
			loginDeadline = 50 * time.Millisecond
			t.Cleanup(func() { loginDeadline = previous })

			issuer := fakeissuer.New(t, fakeissuer.Options{})
			root := t.TempDir()
			name := cloudContextName(testCase.env)
			if err := fixture.WriteV2(root, contexts.Document{
				SchemaVersion: contexts.SchemaVersion, DefaultContext: name,
				Contexts: []contexts.Context{{Name: name, Type: contexts.TypeCloud, CredentialRef: name + "-login",
					CloudEnvironment: testCase.env,
					Login: contexts.Login{Kind: contexts.KindOAuthBrowser, Issuer: issuer.URL, ClientID: "WSO2_CLI",
						Provider: contexts.ProviderThunder}}},
			}); err != nil {
				t.Fatal(err)
			}
			out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
			shell := Shell{StateRoot: root, Streams: output.Streams{Out: out, Err: errOut},
				OpenBrowser: func(string) error { return nil }}

			if code := shell.Run([]string{"login"}); code != exit.AuthPolicy {
				t.Fatalf("exit = %d, want auth policy; stderr %s", code, errOut)
			}
			if !strings.Contains(errOut.String(), testCase.other) {
				t.Errorf("a timed-out sign-in does not suggest %q:\n%s", testCase.other, errOut)
			}
		})
	}
}

func TestContextRegion(t *testing.T) {
	cloud := func(env, issuer string) contexts.Context {
		return contexts.Context{Type: contexts.TypeCloud, CloudEnvironment: env,
			Login: contexts.Login{Issuer: issuer, Provider: contexts.ProviderThunder}}
	}
	for _, testCase := range []struct {
		name    string
		context contexts.Context
		want    string
	}{
		{"prod-us", cloud("prod-us", ""), "us"},
		{"prod-eu", cloud("prod-eu", ""), "eu"},
		{"dev", cloud("dev", "https://accounts.cloud.choreolabs.com"), ""},
		{"no environment, US issuer", cloud("", "https://accounts.cloud.choreolabs.com"), "us"},
		{"no environment, EU issuer", cloud("", "https://accounts.eu.cloud.choreolabs.com"), "eu"},
		{"no environment, other issuer", cloud("", "https://idp.example"), ""},
		{"not on Choreo Cloud", contexts.Context{Type: "on-prem", CloudEnvironment: "prod-us"}, ""},
	} {
		if got := contextRegion(testCase.context); got != testCase.want {
			t.Errorf("%s: contextRegion = %q, want %q", testCase.name, got, testCase.want)
		}
	}
}
