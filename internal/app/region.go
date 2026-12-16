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

package app

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/wso2/wso2-cli/internal/auth/session"
	"github.com/wso2/wso2-cli/internal/contexts"
	"github.com/wso2/wso2-cli/internal/output"
	"github.com/wso2/wso2-cli/internal/wizard"
	"github.com/wso2/wso2-cli/sdk/problem"
)

// A region is one of Choreo Cloud prod's regions, each its own built-in
// environment with its own sign-in, and on this machine its own context:
// cloud-prod-us or cloud-prod-eu. Choosing a region selects that context
// (ticket 03 of the regions map); nothing else records it.

// defaultRegion is the region a login signs in to when nothing names one.
const defaultRegion = "us"

// regionEnvironments maps each region to its built-in environment.
var regionEnvironments = map[string]string{"us": "prod-us", "eu": "prod-eu"}

// regionsInOrder is the order regions are listed in.
var regionsInOrder = []string{"us", "eu"}

// regionUsage is the way back from a refused choreo region.
const regionUsage = "Run choreo region current to see the selected region, or choreo region use us|eu to select one."

// parseRegion reads a region a person typed, in either case.
func parseRegion(value string) (string, error) {
	region := strings.ToLower(strings.TrimSpace(value))
	if _, found := regionEnvironments[region]; found {
		return region, nil
	}
	return "", problem.New(problem.CategoryUsage, "shell.invalid_argument",
		fmt.Sprintf("%q is not a Choreo Cloud region", value)).
		WithRecovery("Name a region: us or eu.")
}

// regionLabel is a region as a person reads it: US or EU.
func regionLabel(region string) string { return strings.ToUpper(region) }

// environmentRegion is the region a built-in environment is, or empty for
// any other environment.
func environmentRegion(env string) string {
	for region, candidate := range regionEnvironments {
		if candidate == env {
			return region
		}
	}
	return ""
}

// contextRegion is the region a Choreo Cloud context signs in to: the one its
// recorded environment is, or, for a context that records none, the one whose
// built-in issuer it names. Empty for every other context.
func contextRegion(context contexts.Context) string {
	if !context.WSO2Cloud() {
		return ""
	}
	if context.CloudEnvironment != "" {
		return environmentRegion(context.CloudEnvironment)
	}
	for _, region := range regionsInOrder {
		if builtInCloudEnvironments[regionEnvironments[region]].Issuer == context.Login.Issuer {
			return region
		}
	}
	return ""
}

// regionFlagConflict refuses --region beside anything else that names the
// context a login is for. Checked before anything is read or written.
func regionFlagConflict(flags loginFlags) error {
	if flags.region == "" {
		return nil
	}
	conflict := ""
	switch {
	case os.Getenv(CloudEnvVar) != "":
		conflict = CloudEnvVar + " is set"
	case flags.issuer != "" || flags.clientID != "":
		conflict = "--url and --client-id name an issuer"
	case flags.contextName != "":
		conflict = "--context names a context"
	}
	if conflict == "" {
		return nil
	}
	recovery := "Pass --region alone to sign in to a Choreo Cloud prod region."
	if os.Getenv(CloudEnvVar) != "" {
		recovery = fmt.Sprintf("Unset %s to sign in to a Choreo Cloud prod region with --region, or run "+
			"choreo login without --region to sign in to the %s environment.", CloudEnvVar, CloudEnvVar)
	}
	return problem.New(problem.CategoryUsage, "shell.conflicting_arguments",
		"--region names the context this login is for, and "+conflict).WithRecovery(recovery)
}

// loginRegion returns the flags that log in to the region's context, written
// and selected as a CHOREO_CLOUD_ENV login writes and selects its own.
func (s Shell) loginRegion(flags loginFlags, region, root string, document contexts.Document) (loginFlags, error) {
	return s.loginCloudEnvironment(flags, regionEnvironments[region], root, document)
}

// announceRegion says which region a sign-in is for before the browser opens:
// the sign-in page shows no region of its own to a login from choreo.
func (s Shell) announceRegion(context contexts.Context) error {
	region := contextRegion(context)
	if region == "" {
		return nil
	}
	_, err := fmt.Fprintf(s.Streams.Err, "Signing in to Choreo Cloud %s.\n", regionLabel(region))
	return err
}

// withOtherRegionRecovery adds, to a browser sign-in to a region that did not
// come back in time, the login to the other region: a person whose
// organization is in the other region finds no organization in this one.
func withOtherRegionRecovery(err error, context contexts.Context) error {
	region := contextRegion(context)
	if region == "" {
		return err
	}
	var reported problem.Problem
	if !errors.As(err, &reported) {
		return err
	}
	other := "us"
	if region == "us" {
		other = "eu"
	}
	recovery := strings.TrimSpace(reported.Recovery + fmt.Sprintf(" If your organization is in Choreo Cloud %s, "+
		"run choreo login --region %s.", regionLabel(other), other))
	return withRecovery(err, reported, recovery)
}

// regionReport is what choreo region current and choreo region use report.
type regionReport struct {
	Context string `json:"context"`
	// Environment is the Choreo Cloud environment the context is for, empty
	// for a context that is not on Choreo Cloud or records none.
	Environment string `json:"environment,omitempty"`
	// Region is us or eu, empty for a context that is not in a prod region.
	Region string `json:"region,omitempty"`
	// Session is whether the context holds a session a command can use:
	// whoamiSessionNone, whoamiSessionPresent or whoamiSessionExpired.
	Session string `json:"session"`
	// Selected says choreo region use selected the context.
	Selected bool `json:"selected,omitempty"`
	// shadowedBy is the CHOREO_CONTEXT value that still selects another
	// context for commands run where it is set.
	shadowedBy string
	note       string
}

func (r regionReport) fields() [][2]string {
	return [][2]string{{"Context", r.Context}, {"Region", r.note}}
}

func (r regionReport) next() string {
	var steps []string
	if r.shadowedBy != "" {
		steps = append(steps, fmt.Sprintf("CHOREO_CONTEXT=%s still selects %q where it is set; unset it to use %q.",
			r.shadowedBy, r.shadowedBy, r.Context))
	}
	if r.Region != "" && r.Session != whoamiSessionPresent {
		steps = append(steps, "Run choreo login to sign in to Choreo Cloud "+regionLabel(r.Region)+".")
	}
	if r.Region == "" {
		steps = append(steps, "Run choreo region use us or choreo region use eu to select a Choreo Cloud prod region.")
	}
	return strings.Join(steps, "\n")
}

func (s Shell) regionCommand() *cobra.Command {
	command := &cobra.Command{
		Use:                   "region <subcommand>",
		Short:                 "Show and change the Choreo Cloud region commands run against: US or EU.",
		Long:                  regionUsage,
		DisableFlagsInUseLine: true,
		// Runnable so an unknown subcommand is refused rather than answered
		// with help and exit 0, as choreo org does.
		RunE: func(command *cobra.Command, args []string) error {
			if len(args) == 0 {
				return helpForBareFamily(command)
			}
			return problem.New(problem.CategoryUsage, "shell.unknown_command",
				fmt.Sprintf("%q is not a choreo region subcommand", args[0])).WithRecovery(regionUsage)
		},
	}
	command.AddCommand(s.regionCurrentCommand(), s.regionUseCommand())
	return command
}

func (s Shell) regionCurrentCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "current",
		Short: "Show the region of the selected context.",
		Args:  noArguments(regionUsage),
		RunE: func(command *cobra.Command, args []string) error {
			mode, err := s.shellOutputMode(command)
			if err != nil {
				return err
			}
			return s.showRegion(mode)
		},
	}
}

func (s Shell) regionUseCommand() *cobra.Command {
	var noInput bool
	command := &cobra.Command{
		Use:   "use [us|eu]",
		Short: "Select a region's context, without signing in.",
		Long: "Select a region's context, without signing in.\n\n" +
			"Each region keeps its own context, cloud-prod-us or cloud-prod-eu, with its own sign-in and " +
			"selected project. With no argument a terminal offers US and EU. A region with no session " +
			"needs choreo login.",
		Args: atMostOneArgument(regionUsage),
		RunE: func(command *cobra.Command, args []string) error {
			mode, err := s.shellOutputMode(command)
			if err != nil {
				return err
			}
			value := ""
			if len(args) == 1 {
				value = args[0]
			} else if value, err = s.chooseRegion(noInput); err != nil {
				return err
			}
			return s.useRegion(value, mode)
		},
	}
	command.Flags().BoolVar(&noInput, "no-input", false, "Refuse rather than ask which region.")
	return command
}

// chooseRegion asks which region to select, when something may ask.
func (s Shell) chooseRegion(noInput bool) (string, error) {
	if may, _ := s.mayPrompt(noInput); !may {
		return "", problem.New(problem.CategoryUsage, "shell.missing_argument",
			"choreo region use needs a region, and nothing may ask for one").
			WithRecovery("Run choreo region use us or choreo region use eu.")
	}
	options := make([]wizard.Option, len(regionsInOrder))
	for index, region := range regionsInOrder {
		options[index] = wizard.Option{Label: regionLabel(region)}
	}
	picked, err := s.choose("Region:", options, 0)
	if err != nil {
		return "", err
	}
	return regionsInOrder[picked], nil
}

// showRegion reports the selected context's region.
func (s Shell) showRegion(mode output.Mode) error {
	selected, err := s.selection("")
	if err != nil {
		return err
	}
	root, err := s.stateRoot()
	if err != nil {
		return err
	}
	report, err := regionReportFor(root, selected)
	if err != nil {
		return err
	}
	return renderContext(s.Streams.Out, mode, report)
}

// useRegion selects the region's context, writing it first when this machine
// has none, and signs nothing in: the next login does, and records the
// installed Cloud products on it as every login of a Cloud context does.
func (s Shell) useRegion(value string, mode output.Mode) error {
	region, err := parseRegion(value)
	if err != nil {
		return err
	}
	if os.Getenv(CloudEnvVar) != "" {
		return problem.New(problem.CategoryUsage, "shell.conflicting_arguments",
			fmt.Sprintf("choreo region use selects a Choreo Cloud prod region, and %s names an environment",
				CloudEnvVar)).
			WithRecovery(fmt.Sprintf("Unset %s, then run choreo region use %s.", CloudEnvVar, region))
	}
	root, err := s.stateRoot()
	if err != nil {
		return err
	}
	document, err := contexts.Load(root)
	if err != nil {
		return err
	}
	env := regionEnvironments[region]
	name := cloudContextName(env)
	var written *contexts.Context
	if _, found := document.Find(name); !found {
		environment, err := readCloudEnvironment(root, env)
		if err != nil {
			return err
		}
		context, err := environment.context(name)
		if err != nil {
			return err
		}
		context.CloudEnvironment = env
		written = &context
	}
	if written != nil || document.DefaultContext != name {
		if err := s.selectContext(root, name, written); err != nil {
			return err
		}
	}
	document, err = contexts.Load(root)
	if err != nil {
		return err
	}
	selected, err := document.Select(name)
	if err != nil {
		return err
	}
	report, err := regionReportFor(root, selected)
	if err != nil {
		return err
	}
	report.Selected = true
	if shadow := os.Getenv("CHOREO_CONTEXT"); shadow != "" && shadow != name {
		report.shadowedBy = shadow
	}
	return renderContext(s.Streams.Out, mode, report)
}

// regionReportFor reads a context's region and whether it holds a session.
func regionReportFor(root string, selected contexts.Selection) (regionReport, error) {
	context := selected.Context
	report := regionReport{Context: context.Name, Environment: context.CloudEnvironment,
		Region: contextRegion(context), Session: whoamiSessionNone}
	switch {
	case report.Region != "":
		report.Environment = regionEnvironments[report.Region]
		report.note = regionLabel(report.Region)
	case context.WSO2Cloud() && context.CloudEnvironment != "":
		report.note = fmt.Sprintf("none: the %s environment has one region", context.CloudEnvironment)
	case context.WSO2Cloud():
		report.note = "none: the context records no Choreo Cloud environment"
	default:
		report.note = "none: the context is not on Choreo Cloud"
	}
	if selected.Identity.Auth.Kind == contexts.KindClientCredentials {
		report.Session = whoamiSessionInline
		return report, nil
	}
	stored, err := session.Store{StateRoot: root}.Load(selected.Identity.Auth.CredentialRef)
	switch {
	case err != nil && isNoSession(err):
	case err != nil:
		return report, err
	case sessionServes(stored, selected.Identity.Auth.Issuer):
		report.Session, _, _ = sessionExpiryState(stored, time.Now())
	}
	return report, nil
}
