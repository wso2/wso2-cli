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

package oauthflow

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"github.com/wso2/wso2-cli/internal/output"
	"github.com/wso2/wso2-cli/sdk/problem"
)

// GitHub's authorization is relayed by the Choreo Cloud console, which holds
// the GitHub App's client id and is the App's registered callback. The shell
// opens the console's /ghapp page as a loopback editor:
//
//	/ghapp?editor=loopback&port=<N>&nonce=<n>&start=<leg>&challenge=<c>
//
// The console goes on to GitHub and sends GitHub's return to
// http://127.0.0.1:<N>/ghapp?state=<n>&…. Only the port is named, so the code
// never leaves this machine; and the code is bound only with this run's PKCE
// verifier, so another program that took the port cannot use it.
const (
	// gitHubConsolePath is the console page that relays GitHub's authorize
	// and install pages to an editor, and this listener's path.
	gitHubConsolePath = "/ghapp"
	// gitHubEditor is what the shell names itself to the console as.
	gitHubEditor = "loopback"
)

// The legs the console starts at GitHub.
const (
	// GitHubAuthorize asks GitHub to authorize the App for the person,
	// returning a code.
	GitHubAuthorize = "authorize"
	// GitHubInstall sends the person to install the App on an account. The
	// install page returns no code the shell can use: it authorizes again.
	GitHubInstall = "install"
)

// GitHubReturn is what one leg came back with.
type GitHubReturn struct {
	// Code and Verifier bind the authorization: GitHub issued Code for the
	// challenge of Verifier. Both are empty after an install leg.
	Code     string
	Verifier string
}

// GitHubTab is the browser tab, and the loopback listener behind it, that one
// GitHub connect runs its legs in. Each return is held open, so the next leg
// continues in the same tab and the last ends on a page that says how it went.
type GitHubTab struct {
	// Console is the cloud console's origin.
	Console string
	// OpenBrowser opens the first leg. It defaults to the OS opener; failing
	// to open is not failing: the URL is always printed.
	OpenBrowser func(url string) error
	// Out receives the progress lines and the printed URL.
	Out io.Writer
	// Ports overrides the ports tried, in order. The console accepts any
	// unprivileged port, so the default is one the system picks.
	Ports []int

	mutex    sync.Mutex
	listener net.Listener
	server   *http.Server
	waiting  *gitHubLeg
	held     *heldPage
	// connected says which page the held tab ends on.
	connected bool
}

// gitHubLeg is the one leg the tab waits for.
type gitHubLeg struct {
	nonce   string
	leg     string
	results chan gitHubResult
}

type gitHubResult struct {
	code string
	err  error
}

// Run starts one leg at the console and waits for its return. The first leg
// opens the browser; a later one continues in the tab the last return holds,
// or opens the browser again when that tab stopped waiting.
func (t *GitHubTab) Run(ctx context.Context, leg string) (GitHubReturn, error) {
	if err := t.bind(); err != nil {
		return GitHubReturn{}, err
	}
	nonce, err := gitHubNonce()
	if err != nil {
		return GitHubReturn{}, gitHubNotConnected("the shell could not generate the values that bind this "+
			"authorization to this terminal", "Retry the command. Report the failure if it persists.")
	}
	query := url.Values{
		"editor": {gitHubEditor},
		"port":   {strconv.Itoa(t.listener.Addr().(*net.TCPAddr).Port)},
		"nonce":  {nonce},
		"start":  {leg},
	}
	var verifier string
	if leg != GitHubInstall {
		verifier = oauth2.GenerateVerifier()
		query.Set("challenge", oauth2.S256ChallengeFromVerifier(verifier))
	}
	target := t.Console + gitHubConsolePath + "?" + query.Encode()

	waiting := &gitHubLeg{nonce: nonce, leg: leg, results: make(chan gitHubResult, 1)}
	t.mutex.Lock()
	t.waiting = waiting
	page := t.held
	t.held = nil
	t.mutex.Unlock()
	defer t.forget(waiting)

	if page != nil {
		page.next <- target
	} else if err := t.open(target, leg); err != nil {
		return GitHubReturn{}, err
	}
	select {
	case result := <-waiting.results:
		if result.err != nil {
			return GitHubReturn{}, result.err
		}
		return GitHubReturn{Code: result.code, Verifier: verifier}, nil
	case <-ctx.Done():
		return GitHubReturn{}, gitHubNotConnected("the browser did not come back from GitHub in time",
			"Run the command again and finish the steps GitHub shows in the browser.")
	}
}

// Close ends the held tab on the page for how the connect went, and stops
// the listener.
func (t *GitHubTab) Close(connected bool) {
	t.mutex.Lock()
	page := t.held
	t.held = nil
	server := t.server
	t.connected = connected
	t.mutex.Unlock()
	if page != nil {
		page.next <- ""
		select {
		case <-page.done:
		case <-time.After(5 * time.Second):
		}
	}
	if server != nil {
		_ = server.Close()
	}
}

// bind takes a loopback port, the first time a leg runs.
func (t *GitHubTab) bind() error {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	if t.listener != nil {
		return nil
	}
	ports := t.Ports
	if len(ports) == 0 {
		ports = []int{0}
	}
	var listener net.Listener
	for _, port := range ports {
		bound, err := net.Listen("tcp4", net.JoinHostPort(callbackHost, strconv.Itoa(port)))
		if err == nil {
			listener = bound
			break
		}
	}
	if listener == nil {
		return gitHubNotConnected("no loopback port on 127.0.0.1 is free for GitHub to return to",
			"Free a port on 127.0.0.1, then retry.")
	}
	mux := http.NewServeMux()
	mux.HandleFunc(gitHubConsolePath, t.handle)
	t.listener = listener
	t.server = &http.Server{Handler: mux, ReadHeaderTimeout: callbackReadHeaderTimeout}
	go func() { _ = t.server.Serve(listener) }()
	return nil
}

func (t *GitHubTab) forget(done *gitHubLeg) {
	t.mutex.Lock()
	defer t.mutex.Unlock()
	if t.waiting == done {
		t.waiting = nil
	}
}

// handle answers one return. A return carrying another nonce is not this
// run's: it is answered and discarded while the tab keeps waiting.
func (t *GitHubTab) handle(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	t.mutex.Lock()
	waiting := t.waiting
	t.mutex.Unlock()
	if waiting == nil || subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(waiting.nonce)) != 1 {
		respond(w, pageGitHubStray)
		return
	}
	switch {
	case query.Get("error") != "":
		// GitHub's error text is not echoed: the way on is the same.
		respond(w, pageGitHubNotConnected)
		waiting.finish(gitHubResult{err: gitHubNotConnected("GitHub did not authorize the Choreo Cloud app",
			"Run the command again and authorize the app in the browser.")})
	case waiting.leg == GitHubInstall:
		t.hold(w, r, func() { waiting.finish(gitHubResult{}) })
	case query.Get("code") == "":
		respond(w, pageGitHubNotConnected)
		waiting.finish(gitHubResult{err: gitHubNotConnected("GitHub returned no authorization code",
			"Run the command again and authorize the app in the browser.")})
	default:
		code := query.Get("code")
		t.hold(w, r, func() { waiting.finish(gitHubResult{code: code}) })
	}
}

// hold keeps the response open for the next leg's URL or the closing page.
func (t *GitHubTab) hold(w http.ResponseWriter, r *http.Request, deliver func()) {
	page := &heldPage{next: make(chan string, 1), done: make(chan struct{})}
	defer close(page.done)
	t.mutex.Lock()
	previous := t.held
	t.held = page
	t.mutex.Unlock()
	if previous != nil {
		previous.next <- ""
	}
	deliver()

	timer := time.NewTimer(holdLimit)
	defer timer.Stop()
	var next string
	select {
	case next = <-page.next:
	case <-timer.C:
		next = t.release(page)
	case <-r.Context().Done():
		next = t.release(page)
	}
	if next != "" {
		http.Redirect(w, r, next, http.StatusFound)
		return
	}
	t.mutex.Lock()
	connected := t.connected
	t.mutex.Unlock()
	if connected {
		respond(w, pageGitHubConnected)
		return
	}
	respond(w, pageGitHubNotConnected)
}

func (t *GitHubTab) release(page *heldPage) string {
	t.mutex.Lock()
	if t.held == page {
		t.held = nil
		t.mutex.Unlock()
		return ""
	}
	t.mutex.Unlock()
	return <-page.next
}

func (c *gitHubLeg) finish(result gitHubResult) {
	select {
	case c.results <- result:
	default:
	}
}

// open opens the browser at target and prints it, whether or not the opener
// said it worked: over SSH an opener exits cleanly and shows nothing.
func (t *GitHubTab) open(target, leg string) error {
	opened := "Opened the browser to authorize the Choreo Cloud app on GitHub."
	prompt := "Open this URL in a browser to authorize the Choreo Cloud app on GitHub:"
	if leg == GitHubInstall {
		opened = "Opened the browser to install the Choreo Cloud app on GitHub."
		prompt = "Open this URL in a browser to install the Choreo Cloud app on GitHub:"
	}
	var printed string
	if err := t.openBrowser(target); err == nil {
		printed = fmt.Sprintf("%s\nIf the browser does not open, visit: %s\n", opened, output.Subtle(t.out(), target))
	} else {
		printed = fmt.Sprintf("%s\n%s\n", prompt, output.Subtle(t.out(), target))
	}
	if _, err := io.WriteString(t.out(), printed); err != nil {
		return gitHubNotConnected("the shell could not print the URL this step needs",
			"Run the command with standard error attached to your terminal.")
	}
	return nil
}

func (t *GitHubTab) openBrowser(target string) error {
	if t.OpenBrowser != nil {
		return t.OpenBrowser(target)
	}
	return Open(target)
}

func (t *GitHubTab) out() io.Writer {
	if t.Out != nil {
		return t.Out
	}
	return os.Stderr
}

// gitHubNonce is 32 lowercase hex digits, the only nonce the console takes.
func gitHubNonce() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// gitHubNotConnected reports a connect that bound nothing.
func gitHubNotConnected(message, recovery string) problem.Problem {
	return problem.New(problem.CategoryAuthPolicy, "shell.github_not_connected", message).WithRecovery(recovery)
}

// The pages a GitHub connect's tab ends on. As with a login's, nothing from
// the query reaches them, and the stray page never reads like a success.
var (
	pageGitHubConnected = callbackPage{
		status: http.StatusOK,
		icon:   iconCheck,
		light:  "#1E7A3C",
		dark:   "#4FB871",
		title:  "GitHub is connected",
		body:   "Choreo Cloud can now build from the repositories the app is installed on.",
		hint:   "You can close this tab and return to the terminal.",
	}
	pageGitHubNotConnected = callbackPage{
		status: http.StatusOK,
		icon:   iconCross,
		light:  "#C0261A",
		dark:   "#E08A80",
		title:  "GitHub was not connected",
		body:   "Nothing was connected to Choreo Cloud.",
		hint:   "Return to the terminal to see why.",
	}
	pageGitHubStray = callbackPage{
		status: http.StatusBadRequest,
		icon:   iconAlert,
		light:  "#8A6A20",
		dark:   "#D6B15C",
		title:  "This tab is not part of a GitHub connect",
		body:   "It did not come from a connect started in this terminal, so nothing was connected.",
		hint:   "You can close this tab.",
	}
)
