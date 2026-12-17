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

//go:build windows

package rpc

import (
	"os/exec"

	"golang.org/x/sys/windows"
)

// processTree is a module and the processes it started, gathered in a job
// object. A process in a job cannot leave it, and its children join it, unless
// the job allows breakaway, which this one does not.
type processTree struct {
	job windows.Handle
}

// prepareProcessTree has nothing to set before the module starts on Windows.
func prepareProcessTree(*exec.Cmd) {}

// startedProcessTree places the started module in a new job object.
//
// The module runs briefly before it is assigned, so a child it starts in that
// moment is outside the job. A module starts children only after its runtime
// has initialised, well after the assignment returns, so this window is not
// one a module reaches in practice; closing it would need the module to be
// started suspended, which os/exec does not offer.
func startedProcessTree(command *exec.Cmd) (processTree, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return processTree{}, err
	}
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE,
		false, uint32(command.Process.Pid))
	if err != nil {
		_ = windows.CloseHandle(job)
		return processTree{}, err
	}
	defer func() { _ = windows.CloseHandle(process) }()
	if err := windows.AssignProcessToJobObject(job, process); err != nil {
		_ = windows.CloseHandle(job)
		return processTree{}, err
	}
	return processTree{job: job}, nil
}

// kill ends every process in the module's job.
func (tree processTree) kill() {
	_ = windows.TerminateJobObject(tree.job, 1)
}

// release closes the job's handle. The job has no kill-on-close limit, so a
// module that finished normally keeps the same behaviour as on Unix.
func (tree processTree) release() {
	_ = windows.CloseHandle(tree.job)
}
