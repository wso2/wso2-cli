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

package session_test

import (
	"strings"
	"testing"

	keyring "github.com/zalando/go-keyring"

	"github.com/wso2/wso2-cli/internal/auth/session"
)

func TestAPasswordRoundTripsAndIsNeverReadAsASession(t *testing.T) {
	keyring.MockInit()
	store := session.Store{StateRoot: t.TempDir()}
	saved := session.Password{URL: "http://localhost:9000", Username: "admin", Password: "s3cret"}
	if err := store.SavePassword("local-am", saved); err != nil {
		t.Fatalf("SavePassword: %v", err)
	}
	loaded, err := store.LoadPassword("local-am")
	if err != nil || loaded != saved {
		t.Fatalf("LoadPassword = %+v, %v; want %+v", loaded, err, saved)
	}
	if _, err := store.Load("local-am"); err == nil {
		t.Fatal("a stored password was read as a login session")
	}
	if present, err := store.Stored("local-am"); err != nil || !present {
		t.Fatalf("Stored = %v, %v; want the password reported", present, err)
	}
	if removed, err := store.Delete("local-am"); err != nil || !removed {
		t.Fatalf("Delete = %v, %v", removed, err)
	}
	if _, err := store.LoadPassword("local-am"); err == nil {
		t.Fatal("the password survived Delete")
	}
}

func TestASessionIsNeverReadAsAPassword(t *testing.T) {
	keyring.MockInit()
	store := session.Store{StateRoot: t.TempDir()}
	if err := store.Save("ctx", session.Session{Issuer: "https://idp", RefreshToken: "rt"}); err != nil {
		t.Fatal(err)
	}
	_, err := store.LoadPassword("ctx")
	if err == nil {
		t.Fatal("a session was read as a password")
	}
	if strings.Contains(err.Error(), "rt") && strings.Contains(err.Error(), "refresh") {
		t.Errorf("the refusal carries session material: %v", err)
	}
}
