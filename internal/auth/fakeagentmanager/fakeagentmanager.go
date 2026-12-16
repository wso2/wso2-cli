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

// Package fakeagentmanager is an in-process stand-in for the token route
// Agent Manager is to serve for the basic login kind: HTTP Basic in, a JWT
// out. No released Agent Manager serves the route yet, so this fake is the
// only evidence the kind works; it follows the route the ADR assumes.
package fakeagentmanager

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// TokenPath is where the fake serves its token route unless told otherwise.
const TokenPath = "/api/v1/auth/token"

// Options describes the fake's account and how it answers.
type Options struct {
	Username, Password string
	// Now is the fake's clock; nil is time.Now.
	Now func() time.Time
	// Lifetime is the token's lifetime, stated in expires_in and exp. Zero
	// is an hour unless NoExpiry is set; negative is a token already expired.
	Lifetime time.Duration
	// NoExpiry states no lifetime at all.
	NoExpiry bool
	// TokenType overrides token_type, Bearer by default.
	TokenType string
	// EmptyToken answers 200 with no access token.
	EmptyToken bool
	// Status answers every request with this status instead.
	Status int
	// RedirectTo answers every request with a 307 to this URL.
	RedirectTo string
	// TokenPath is where the token route is served; empty is TokenPath.
	TokenPath string
}

// Server is one running fake.
type Server struct {
	URL string

	server  *httptest.Server
	options Options

	mu       sync.Mutex
	issued   map[string]bool
	requests int
	lastPath string
}

// New starts a fake, plain http on loopback, closed when the test ends.
func New(t *testing.T, options Options) *Server {
	t.Helper()
	if options.TokenPath == "" {
		options.TokenPath = TokenPath
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	if options.Lifetime == 0 && !options.NoExpiry {
		options.Lifetime = time.Hour
	}
	s := &Server{options: options, issued: map[string]bool{}}
	s.server = httptest.NewServer(http.HandlerFunc(s.serve))
	s.URL = s.server.URL
	t.Cleanup(s.server.Close)
	return s
}

// Client is an HTTP client for the fake.
func (s *Server) Client() *http.Client { return s.server.Client() }

// Issued reports whether the fake minted token.
func (s *Server) Issued(token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.issued[token]
}

// TokenRequests counts the requests that reached the token route.
func (s *Server) TokenRequests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests
}

// LastPath is the path the last request was sent to.
func (s *Server) LastPath() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastPath
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.lastPath = r.URL.Path
	if r.URL.Path == s.options.TokenPath {
		s.requests++
	}
	s.mu.Unlock()
	switch {
	case s.options.RedirectTo != "":
		http.Redirect(w, r, s.options.RedirectTo, http.StatusTemporaryRedirect)
		return
	case r.URL.Path != s.options.TokenPath || r.Method != http.MethodPost:
		http.NotFound(w, r)
		return
	}
	username, password, ok := r.BasicAuth()
	if !ok || username != s.options.Username || password != s.options.Password {
		w.Header().Set("WWW-Authenticate", `Basic realm="agent-manager"`)
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}
	if s.options.Status != 0 {
		http.Error(w, `{"error":"server_error"}`, s.options.Status)
		return
	}
	token := s.mint(username)
	answer := map[string]any{"access_token": token, "token_type": "Bearer"}
	if s.options.TokenType != "" {
		answer["token_type"] = s.options.TokenType
	}
	if s.options.EmptyToken {
		answer["access_token"] = ""
	}
	if !s.options.NoExpiry {
		answer["expires_in"] = int64(s.options.Lifetime / time.Second)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(answer)
}

// mint is an unsigned JWT-shaped token naming the user and, unless NoExpiry,
// its exp. Nothing in the shell verifies its signature; the module's own
// service does that.
func (s *Server) mint(username string) string {
	var nonce [8]byte
	_, _ = rand.Read(nonce[:])
	claims := map[string]any{"sub": username, "jti": hex.EncodeToString(nonce[:])}
	if !s.options.NoExpiry {
		claims["exp"] = s.options.Now().Add(s.options.Lifetime).Unix()
	}
	payload, _ := json.Marshal(claims)
	encode := base64.RawURLEncoding.EncodeToString
	token := fmt.Sprintf("%s.%s.%s", encode([]byte(`{"alg":"none","typ":"JWT"}`)), encode(payload), encode([]byte("sig")))
	s.mu.Lock()
	s.issued[token] = true
	s.mu.Unlock()
	return token
}
