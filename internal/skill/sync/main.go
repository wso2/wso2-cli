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

// Command sync fetches the choreo-cli skill from wso2/agent-skills into
// internal/skill/embedded/choreo-cli, a folder git ignores. Only
// internal/skill/embedded/source.json is committed: the pinned commit and the
// hash of the copy. See ADR 0031.
//
//	go run ./internal/skill/sync [-repository <url or path>]
//	go run ./internal/skill/sync -commit <commit> [-repository <url or path>]
//
// Without -commit it makes the folder match source.json: a folder that already
// hashes to the recorded hash is left alone and nothing is fetched, so a
// cached folder costs no network. Otherwise it fetches the recorded commit and
// fails when the copy does not hash to the recorded hash. make embedded-skill
// runs this form, and every make target that builds the shell runs that first.
//
// With -commit it moves the pin: it copies the skill at that commit and
// records the commit and the new hash in source.json. make sync-skill
// SKILL_COMMIT=<commit> runs this form. Pin only commits on agent-skills main:
// a commit on a branch that is later squash-merged can be garbage-collected,
// and a release pinned to it could then never be built again.
//
// It runs git to fetch exactly that commit, so what is copied is what the
// commit holds, not a working tree. The evals folder is left out: it tests
// the skill and is no part of what a coding agent reads.
//
// It imports skillfiles, not skill: skill embeds the folder this fetches, so
// it does not compile until the folder exists.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/wso2/wso2-cli/internal/skill/skillfiles"
)

const (
	defaultRepository = "https://github.com/wso2/agent-skills.git"
	skillPath         = "plugins/" + skillfiles.Name + "/skills/" + skillfiles.Name
	embeddedDir       = "internal/skill/embedded"
)

// leftOut are the folders under the skill that are not copied.
var leftOut = map[string]bool{"evals": true}

var fullCommit = regexp.MustCompile(`^[0-9a-f]{40}$`)

func main() {
	commit := flag.String("commit", "", "The full agent-skills commit to pin and copy the skill from. Without it, the commit source.json records is fetched when the folder does not match.")
	repository := flag.String("repository", "", "The agent-skills repository: a URL or a local clone. Defaults to the one source.json records.")
	flag.Parse()
	var err error
	if *commit == "" {
		err = ensure(*repository)
	} else {
		err = pin(*repository, *commit)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "sync-skill:", err)
		os.Exit(1)
	}
}

// ensure makes the folder hold the copy source.json records, fetching it only
// when the folder is missing or differs.
func ensure(repository string) error {
	if _, err := os.Stat(embeddedDir); err != nil {
		return fmt.Errorf("run this from the repository root: %w", err)
	}
	data, err := os.ReadFile(filepath.Join(embeddedDir, "source.json"))
	if err != nil {
		return err
	}
	var recorded skillfiles.Source
	if err := json.Unmarshal(data, &recorded); err != nil {
		return fmt.Errorf("%s/source.json: %w", embeddedDir, err)
	}
	if !fullCommit.MatchString(recorded.Commit) || recorded.Hash == "" {
		return fmt.Errorf("%s/source.json records no full commit and hash", embeddedDir)
	}
	target := filepath.Join(embeddedDir, skillfiles.Name)
	if current, err := skillfiles.Hash(os.DirFS(target)); err == nil && current == recorded.Hash {
		fmt.Printf("%s already holds the skill at %s.\n", target, recorded.ShortCommit())
		return nil
	}
	if repository == "" {
		repository = recorded.Repository
	}
	if repository == "" {
		repository = defaultRepository
	}
	hash, err := fetch(repository, recorded.Commit, target)
	if err != nil {
		return err
	}
	if hash != recorded.Hash {
		_ = os.RemoveAll(target)
		return fmt.Errorf("the skill at %s hashes to %s, but source.json records %s; it was not kept",
			recorded.ShortCommit(), hash, recorded.Hash)
	}
	fmt.Printf("Fetched %s at %s into %s (hash %s).\n", skillPath, recorded.ShortCommit(), target, hash[:12])
	return nil
}

// pin copies the skill at commit and records the commit and its hash.
func pin(repository, commit string) error {
	if !fullCommit.MatchString(commit) {
		return fmt.Errorf("-commit must be a full 40-character commit, got %q", commit)
	}
	if _, err := os.Stat(embeddedDir); err != nil {
		return fmt.Errorf("run this from the repository root: %w", err)
	}
	if repository == "" {
		repository = defaultRepository
	}
	target := filepath.Join(embeddedDir, skillfiles.Name)
	hash, err := fetch(repository, commit, target)
	if err != nil {
		return err
	}
	record, err := json.MarshalIndent(skillfiles.Source{
		Repository: strings.TrimSuffix(repositoryName(repository), ".git"),
		Commit:     commit, Path: skillPath, Hash: hash,
	}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(embeddedDir, "source.json"), append(record, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("Copied %s at %s into %s (hash %s).\n", skillPath, commit[:7], target, hash[:12])
	return nil
}

// fetch replaces target with the skill folder at commit and returns its hash.
func fetch(repository, commit, target string) (string, error) {
	checkout, err := os.MkdirTemp("", "choreo-skill-sync-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(checkout) }()
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"fetch", "--quiet", "--depth", "1", repository, commit},
		// The skill is hashed as committed, so the checkout must not convert
		// line endings, as a global core.autocrlf (Windows' default) would.
		{"-c", "advice.detachedHead=false", "-c", "core.autocrlf=false", "-c", "core.eol=lf",
			"checkout", "--quiet", "FETCH_HEAD"},
	} {
		run := exec.Command("git", args...)
		run.Dir = checkout
		run.Stderr = os.Stderr
		if err := run.Run(); err != nil {
			return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
		}
	}

	if err := os.RemoveAll(target); err != nil {
		return "", err
	}
	source := os.DirFS(filepath.Join(checkout, filepath.FromSlash(skillPath)))
	if _, err := fs.Stat(source, "SKILL.md"); errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%s at %s has no SKILL.md", skillPath, commit[:7])
	}
	err = fs.WalkDir(source, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && leftOut[name] {
			return fs.SkipDir
		}
		destination := filepath.Join(target, filepath.FromSlash(name))
		if entry.IsDir() {
			return os.MkdirAll(destination, 0o755)
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("%s/%s is not a regular file", skillPath, name)
		}
		data, err := fs.ReadFile(source, name)
		if err != nil {
			return err
		}
		return os.WriteFile(destination, data, 0o644)
	})
	if err != nil {
		return "", err
	}
	return skillfiles.Hash(os.DirFS(target))
}

// repositoryName records a GitHub URL as it is, and a local clone as the
// repository it stands for, so source.json never names a path on one machine.
func repositoryName(repository string) string {
	if strings.Contains(repository, "://") || strings.HasPrefix(repository, "git@") {
		return repository
	}
	return strings.TrimSuffix(defaultRepository, ".git")
}
