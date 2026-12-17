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

package rpc

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// assertProcessEnded fails unless the process has ended within a second.
//
// The process is not the test's child, so the test cannot wait for it. It has
// ended once signal 0 reports no such process, or, where /proc exists, once it
// is a zombie: a killed orphan stays one until its new parent reaps it, and a
// container's init may never do that.
func assertProcessEnded(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) || isZombie(pid) {
			return
		}
		if time.Now().After(deadline) {
			t.Errorf("the module's descendant %d is still running after the shell returned", pid)
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// isZombie reports whether /proc shows the process as exited but not reaped.
func isZombie(pid int) bool {
	stat, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return false
	}
	// The state follows the command name, which is in parentheses and may
	// itself contain spaces or parentheses.
	end := bytes.LastIndexByte(stat, ')')
	return end >= 0 && len(stat) > end+2 && stat[end+2] == 'Z'
}

// A descendant can leave the module's process group, so killing the group
// does not reach it. The shell still returns, because it stops reading a
// stream it no longer owns.
func TestADescendantThatLeftTheModulesGroupCannotHoldTheShell(t *testing.T) {
	launcher := install(t, script{linger: "forever", holder: "detached"})
	timeout := 200 * time.Millisecond

	_, err := invokeWithin(t, launcher, Invocation{
		Namespace: testNamespace, Command: []string{"status"}, Timeout: timeout,
	}, heldShellLimit(timeout))

	if code := problemCode(t, err); code != "rpc.timed_out" {
		t.Errorf("problem code is %q, want %q", code, "rpc.timed_out")
	}
	if _, ok := holderPID(t, filepath.Dir(launcher.Resolved.ExecutablePath)); !ok {
		t.Fatal("the module did not start its descendant")
	}
}
