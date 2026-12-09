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
	"fmt"
	"net/url"
	"os"
	"time"

	"github.com/wso2/wso2-cli/modules/iam/internal/thunder"
)

// WSO2 Cloud records an IAM write in the configuration draft a few seconds
// after answering it, and a deploy in between silently leaves the write out.
// The wait is counted in reads, not time, so a test runs the same every time.
var (
	draftPollInterval = time.Second
	draftPolls        = 30
)

// draftDeadline is what a command that waits for the draft declares to the
// shell in place of its 30-second default: the reads, each a dry run, can
// outlast that.
const draftDeadline = 3 * time.Minute

// draftWaitLimit keeps the reads well inside draftDeadline however slow each
// dry run is.
var draftWaitLimit = 90 * time.Second

// draftProbe reads what the latest configuration version would change for one
// resource, through a dry run of the project's first environment.
type draftProbe struct {
	client  thunder.Client
	project string
	path    string
}

// newDraftProbe is nil when there is no project to dry-run, as on a
// deployment without environments, or when the project's environments cannot
// be read, which it says; the write it guards then goes unwatched.
func newDraftProbe(ctx context.Context, client thunder.Client, project, endpoint string) *draftProbe {
	if project == "" {
		return nil
	}
	environments, err := readEnvironments(ctx, client, project, endpoint)
	if err != nil || len(environments) == 0 {
		fmt.Fprintln(os.Stderr, "Not waiting for the IAM draft: the environments of "+project+
			" could not be read; check with choreo iam environment deploy --dry-run before deploying.")
		return nil
	}
	return &draftProbe{client: client, project: project,
		path: "/environments/" + url.PathEscape(environments[0].ID) + "/apply"}
}

func (p *draftProbe) dryRun(ctx context.Context) (applyResult, error) {
	var answer applyResult
	err := p.client.Post(ctx, p.path, applyRequest{Version: "latest", DryRun: true, Project: p.project}, &answer)
	return answer, err
}

func (p *draftProbe) state(ctx context.Context, id string) (string, error) {
	if p == nil {
		return "", nil
	}
	answer, err := p.dryRun(ctx)
	if err != nil {
		return "", err
	}
	for _, c := range answer.Diff.Changes {
		if c.ID == id {
			return c.Change, nil
		}
	}
	return "", nil
}

func shown(change string) bool { return change != "" }

// removedFrom says the draft lists a deleted resource's removal, given the
// change it listed before the deletion: one never deployed just drops out.
func removedFrom(before string) func(string) bool {
	return func(change string) bool {
		return change == "deleted" || (before == "added" && change == "")
	}
}

// await waits until the draft's change for the resource satisfies done,
// saying on standard error that it waits and when it gives up. The write it
// follows has already succeeded, so giving up is not a failure.
func (p *draftProbe) await(ctx context.Context, id, what string, done func(string) bool) {
	if p == nil {
		return
	}
	start := time.Now()
	for read := 1; ; read++ {
		now, err := p.state(ctx, id)
		if err == nil && done(now) {
			return
		}
		if read == draftPolls || time.Since(start) > draftWaitLimit {
			fmt.Fprintln(os.Stderr, "The IAM draft does not show "+what+" yet; check with choreo iam "+
				"environment deploy --dry-run --project "+p.project+" before deploying.")
			return
		}
		if read == 1 {
			fmt.Fprintln(os.Stderr, "Waiting for the IAM draft to show "+what+"...")
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(draftPollInterval):
		}
	}
}
