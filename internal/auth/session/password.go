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

package session

import (
	"encoding/json"
	"errors"

	keyring "github.com/zalando/go-keyring"
)

// Password is a basic login's stored password, with the URL and username it
// was proved at. They are its binding: the broker spends it only where both
// still match the context, so a context that was redefined cannot send it
// somewhere else.
type Password struct {
	URL      string `json:"url"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// BoundTo reports whether the password was proved at url as username.
func (p Password) BoundTo(url, username string) bool {
	return p.URL == url && p.Username == username
}

// passwordEntry marks the entry, so it is never taken for a session (which
// Load already refuses, for carrying no refresh token) and a session is
// never taken for it.
type passwordEntry struct {
	Kind string `json:"kind"`
	Password
}

const passwordKind = "basic-password"

// SavePassword writes a basic login's password under ref, replacing whatever
// the reference held, a session's side entries included. Delete removes it
// like a session.
func (s Store) SavePassword(ref string, value Password) error {
	name := s.EntryName(ref)
	current, err := s.generationOf(name)
	if err != nil {
		return err
	}
	if err := s.retireAbandoned(name, current); err != nil {
		return err
	}
	data, err := json.Marshal(passwordEntry{Kind: passwordKind, Password: value})
	if err != nil {
		return keyringUnavailable(err)
	}
	// The entry is replaced in one write, so a failed save keeps what was
	// there; a session it replaces leaves side entries, retired after.
	if err := secureStore.Set(Service, name, string(data)); err != nil {
		return keyringUnavailable(err)
	}
	discard(append(s.sideKeysOf(name, current), name+pendingSuffix))
	retireLegacyEntry(ref)
	return nil
}

// LoadPassword reads the password stored under ref. A missing or unreadable
// entry is auth.login_required, as for a session.
func (s Store) LoadPassword(ref string) (Password, error) {
	value, err := secureStore.Get(Service, s.EntryName(ref))
	switch {
	case errors.Is(err, keyring.ErrNotFound):
		return Password{}, loginRequired("no password is stored for the selected context",
			"Run choreo login to store one for this context.")
	case err != nil:
		return Password{}, keyringUnavailable(err)
	}
	var stored passwordEntry
	if json.Unmarshal([]byte(value), &stored) != nil || stored.Kind != passwordKind || stored.Password.Password == "" {
		return Password{}, loginRequired("the password stored for the selected context cannot be read",
			"Run choreo login to store it again.")
	}
	return stored.Password, nil
}
