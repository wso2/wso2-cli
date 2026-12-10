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

// Package skill holds the choreo-cli skill this binary installs into a
// coding agent, and the record of where that copy came from.
//
// The skill is edited only in wso2/agent-skills. Only embedded/source.json is
// committed: the pinned commit and the copy's hash. make embedded-skill fetches
// the skill at that commit into embedded/choreo-cli, which git ignores, and
// every make build target runs it first. A test fails when the files and the
// hash disagree. See ADR 0031.
package skill

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"sync"

	"github.com/wso2/wso2-cli/internal/skill/skillfiles"
)

// Name is the skill's name: its folder in every coding agent's skills
// directory, and the name its SKILL.md declares.
const Name = skillfiles.Name

//go:embed all:embedded/choreo-cli embedded/source.json
var embedded embed.FS

// Source is where the embedded copy came from, as embedded/source.json
// records it.
type Source = skillfiles.Source

// Files is the skill folder's contents, rooted at the folder itself.
func Files() fs.FS {
	files, err := fs.Sub(embedded, "embedded/"+Name)
	if err != nil {
		// fs.Sub fails only on an invalid path, and this one is a constant.
		panic(err)
	}
	return files
}

// Embedded reports where the embedded copy came from.
func Embedded() (Source, error) {
	data, err := embedded.ReadFile("embedded/source.json")
	if err != nil {
		return Source{}, err
	}
	var source Source
	if err := json.Unmarshal(data, &source); err != nil {
		return Source{}, fmt.Errorf("skill: embedded/source.json: %w", err)
	}
	return source, nil
}

var embeddedHash = sync.OnceValues(func() (string, error) { return Hash(Files()) })

// EmbeddedHash is Hash over the files this binary carries: what every folder
// it writes holds. It equals Source.Hash, which a test checks; the files
// themselves are what a written folder is compared with.
func EmbeddedHash() (string, error) {
	return embeddedHash()
}

// Hash is the SHA-256 of a manifest of the folder's regular files. See
// skillfiles.Hash.
func Hash(folder fs.FS) (string, error) {
	return skillfiles.Hash(folder)
}
