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
	"fmt"

	"github.com/wso2/wso2-cli/internal/contexts"
	"github.com/wso2/wso2-cli/internal/output"
	"github.com/wso2/wso2-cli/sdk/problem"
)

// contextCreateBasicUsage is the way back from every refusal of a --basic line.
const contextCreateBasicUsage = "Run choreo context create <name> --login-product am --url <url> --basic " +
	"--username <user> [--password-variable <VARIABLE>]."

// checkBasicFlags refuses a --basic line that names anything an OAuth login
// would, or leaves out the user. --password-variable has already set --basic.
func checkBasicFlags(flags contextCreateFlags) error {
	if !flags.basic {
		if flags.username != "" {
			return problem.New(problem.CategoryUsage, "shell.missing_required_flag",
				"--username names the user of a --basic login, and --basic is not given").
				WithRecovery(contextCreateBasicUsage)
		}
		return nil
	}
	conflicting := ""
	switch {
	case flags.issuer != "" || flags.issuerIDSet:
		conflicting = "--issuer"
	case flags.clientID != "":
		conflicting = "--client-id"
	case flags.provider != "":
		conflicting = "--provider"
	case flags.device:
		conflicting = "--device"
	case flags.clientSecretVariable != "":
		conflicting = "--client-secret-variable"
	case flags.audience != "" || flags.scopesSet:
		conflicting = "--audience and --scopes"
	}
	if conflicting != "" {
		return problem.New(problem.CategoryUsage, "shell.conflicting_arguments",
			fmt.Sprintf("%s describes an OAuth login, and --basic logs in to Agent Manager with a password", conflicting)).
			WithRecovery(contextCreateBasicUsage)
	}
	switch {
	case flags.loginProduct != "" && flags.loginProduct != contexts.BasicProduct:
		return problem.New(problem.CategoryUsage, "shell.invalid_argument",
			fmt.Sprintf("--basic logs in to the %s product, and --login-product names %s",
				contexts.BasicProduct, flags.loginProduct)).
			WithRecovery(contextCreateBasicUsage)
	case flags.url == "":
		return problem.New(problem.CategoryUsage, "shell.missing_required_flag",
			"--basic needs --url with Agent Manager's URL").
			WithRecovery(contextCreateBasicUsage)
	case flags.username == "":
		return problem.New(problem.CategoryUsage, "shell.missing_required_flag",
			"--basic needs --username with the user to sign in as").
			WithRecovery(contextCreateBasicUsage)
	case !contexts.ValidUsername(flags.username):
		return problem.New(problem.CategoryUsage, "shell.invalid_argument",
			"--username is not a user name HTTP Basic can send: it has a colon, a space or a control character").
			WithRecovery("Pass the Agent Manager user name. The value is not repeated here, in case it holds " +
				"a password.")
	case flags.passwordVariable != "" && !contexts.ValidVariable(flags.passwordVariable):
		return problem.New(problem.CategoryUsage, "shell.invalid_argument",
			"--password-variable does not name an environment variable").
			WithRecovery("Pass the name of the variable holding the password, not the password: a variable " +
				"name is upper-case letters, digits and underscores. The value is not repeated here.")
	}
	return nil
}

// contextCreateBasic writes a basic context: Agent Manager at its URL, the
// user it signs in as, and where the password comes from. It installs
// nothing and makes no network call.
func (s Shell) contextCreateBasic(mode output.Mode, root, name string, flags contextCreateFlags) error {
	endpoint, err := productURL("--url", flags.url)
	if err != nil {
		return err
	}
	created := contexts.Context{
		Name: name, Type: contexts.TypeOnprem,
		Login: contexts.Login{Kind: contexts.KindBasic, Username: flags.username,
			PasswordVariable: flags.passwordVariable, Product: contexts.BasicProduct},
		Organization: flags.organization, Project: flags.project,
		Products: map[string]contexts.Product{contexts.BasicProduct: {Endpoint: endpoint}},
	}
	s.log.Debug("creating a context", "context", name, "login_product", contexts.BasicProduct,
		"kind", contexts.KindBasic, "username", flags.username, "document", contexts.Path(root))
	selected := false
	err = contexts.Update(root, func(document contexts.Document) (contexts.Document, error) {
		if declaresContext(document, name) {
			return document, contextExists(name)
		}
		if flags.passwordVariable == "" {
			created.CredentialRef = document.NewCredentialRef(name)
		}
		document = document.Put(created)
		if flags.use {
			document.DefaultContext = name
			selected = true
		}
		return document, nil
	})
	if err != nil {
		return explainChangeRefusal(s.explainWriteRefusal(root, err))
	}
	report := contextCreated{
		Context: name, Type: created.Type, Kind: contexts.KindBasic, Username: flags.username,
		LoginProduct: contexts.BasicProduct, Products: productList(created),
		Organization: created.Organization, Project: created.Project, Selected: selected,
		PasswordVariable: flags.passwordVariable,
	}
	if mode == output.ModeJSON {
		return renderContext(s.Streams.Out, mode, report)
	}
	if _, err := fmt.Fprintf(s.Streams.Out, "\nCreated the %q context. %s\n\n", name, basicExperimental); err != nil {
		return err
	}
	return renderContext(s.Streams.Out, mode, report)
}
