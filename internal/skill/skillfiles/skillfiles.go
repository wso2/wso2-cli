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

// Package skillfiles names the embedded choreo-cli skill, records where a copy
// of it came from, and hashes a copy. It has no embedded files of its own, so
// the sync command that fetches the skill into internal/skill/embedded can
// build before that folder exists. See ADR 0031.
package skillfiles

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
)

// Name is the skill's name: its folder in every coding agent's skills
// directory, and the name its SKILL.md declares.
const Name = "choreo-cli"

// Source is where the embedded copy came from, as embedded/source.json
// records it.
type Source struct {
	// Repository is the repository the skill was copied from.
	Repository string `json:"repository"`
	// Commit is the full commit the copy was taken at.
	Commit string `json:"commit"`
	// Path is the skill's folder in that repository.
	Path string `json:"path"`
	// Hash is Hash over the copied files.
	Hash string `json:"hash"`
}

// ShortCommit is the commit as a person reads it.
func (s Source) ShortCommit() string {
	if len(s.Commit) > 7 {
		return s.Commit[:7]
	}
	return s.Commit
}

// Hash is the SHA-256 of a manifest of the folder's regular files: one
// "<sha256>  <path>" line per file, sorted by slash-separated path, as
// sha256sum writes them. Anything other than a regular file or a directory,
// such as a link, makes the folder unhashable, so it never matches.
func Hash(folder fs.FS) (string, error) {
	var paths []string
	err := fs.WalkDir(folder, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		switch {
		case entry.IsDir():
			return nil
		case entry.Type().IsRegular():
			paths = append(paths, name)
			return nil
		default:
			return fmt.Errorf("skill: %s is not a regular file", path.Clean(name))
		}
	})
	if err != nil {
		return "", err
	}
	sort.Strings(paths)
	manifest := sha256.New()
	for _, name := range paths {
		file, err := folder.Open(name)
		if err != nil {
			return "", err
		}
		sum := sha256.New()
		_, err = io.Copy(sum, file)
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return "", err
		}
		_, _ = fmt.Fprintf(manifest, "%s  %s\n", hex.EncodeToString(sum.Sum(nil)), name)
	}
	return hex.EncodeToString(manifest.Sum(nil)), nil
}
