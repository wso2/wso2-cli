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

//go:build unix

package app

import (
	"os"
	"syscall"
	"testing"
	"time"
)

// A closed terminal sends SIGHUP. The session must end through its context, as
// on Ctrl-C, so the deferred cleanup removes the files it wrote.
func TestRemoteSessionContextEndsOnEachTerminatingSignal(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM} {
		ctx, stop := remoteSessionContext()
		if err := syscall.Kill(os.Getpid(), sig); err != nil {
			stop()
			t.Fatalf("send %v: %v", sig, err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
			t.Errorf("the session context did not end on %v", sig)
		}
		stop()
	}
}
