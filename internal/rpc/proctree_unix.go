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
	"os/exec"
	"syscall"
)

// processTree is a module and the processes it started, gathered in a process
// group of the module's own.
type processTree struct {
	group int
}

// prepareProcessTree makes the module the leader of a new process group, which
// every process it starts joins unless it deliberately leaves.
//
// The module is then outside the shell's foreground group, so a terminal's
// interrupt no longer reaches it directly. That is intended: the shell owns the
// module's lifetime and stops it through the invocation context.
func prepareProcessTree(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// startedProcessTree records the module's group once it has started.
func startedProcessTree(command *exec.Cmd) (processTree, error) {
	return processTree{group: command.Process.Pid}, nil
}

// kill ends every process in the module's group.
//
// It must be called before the module is reaped: until then the module's
// process ID, which is also the group's ID, cannot be reused, so the signal
// cannot reach an unrelated group.
func (tree processTree) kill() {
	_ = syscall.Kill(-tree.group, syscall.SIGKILL)
}

// release has nothing to free on Unix.
func (processTree) release() {}
