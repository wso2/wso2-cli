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
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/wso2/wso2-cli/internal/auth"
	"github.com/wso2/wso2-cli/internal/auth/session"
	"github.com/wso2/wso2-cli/internal/auth/trustedhttp"
	"github.com/wso2/wso2-cli/internal/contexts"
	"github.com/wso2/wso2-cli/internal/output"
	"github.com/wso2/wso2-cli/internal/wizard"
	"github.com/wso2/wso2-cli/sdk/problem"
)

// basicExperimental is said wherever the basic kind is reported, until a
// released product serves the token route it relies on.
const basicExperimental = "The basic login kind is experimental: no released product serves the token " +
	"route it relies on yet."

// loginBasic asks for a basic context's password, proves it by minting one
// token, and only then stores it, bound to the url and username it was proved
// at. Under --no-input a password already stored is proved again instead.
func (s Shell) loginBasic(selected contexts.Selection, flags loginFlags) error {
	if err := loginKindGate.check(selected); err != nil {
		return err
	}
	name := selected.Context.Name
	loginProduct := selected.Identity.LoginProduct
	if flags.only != "" && flags.only != loginProduct && !basicGatewayKey(selected.Identity, flags.only) {
		return problem.New(problem.CategoryUsage, "shell.invalid_argument",
			fmt.Sprintf("--only %s names a product the %q context does not reach; its %s login reaches %s alone",
				flags.only, name, contexts.KindBasic, loginProduct)).
			WithRecovery(fmt.Sprintf("Run choreo login --context %s.", name))
	}
	descriptor := s.installedDescriptors()(loginProduct)
	if !descriptor.AcceptsBasic() {
		return problem.New(problem.CategoryAuthPolicy, "auth.product_not_configured",
			fmt.Sprintf("the %q context uses the %s login kind, and the %s module that would mint its token "+
				"is not installed or does not accept one, so no password was asked for", name, contexts.KindBasic,
				loginProduct)).
			WithRecovery(fmt.Sprintf("Run choreo product install %s, or install a version of it that declares a "+
				"basic login, then retry.", loginProduct))
	}
	root, err := s.stateRoot()
	if err != nil {
		return err
	}
	store := session.Store{StateRoot: root}
	product := selected.Identity.Products[loginProduct]
	binding := session.Password{URL: product.Endpoint, Username: selected.Identity.Auth.Username}
	ref := selected.Identity.Auth.CredentialRef

	password, err := s.basicPassword(store, ref, binding, name, loginProduct, flags.noInput)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), basicLoginDeadline)
	defer cancel()
	s.log.Debug("proving a password", "context", name, "product", loginProduct, "url", binding.URL,
		"username", binding.Username)
	if _, err := auth.MintBasic(ctx, trustedhttp.Client(nil), auth.BasicTokenURL(binding.URL,
		descriptor.Basic.TokenPath), binding.Username, password, time.Now); err != nil {
		if errors.Is(err, auth.ErrBasicRejected) {
			return problem.New(problem.CategoryAuthPolicy, "auth.credential_unavailable",
				fmt.Sprintf("the %s product did not accept the password for %s, so nothing was stored",
					loginProduct, binding.Username)).
				WithRecovery(fmt.Sprintf("Run choreo login --context %s again with the right password.", name))
		}
		var denied auth.Denial
		if errors.As(err, &denied) {
			return denied.Reported()
		}
		return err
	}
	binding.Password = password
	if err := store.WithLock(ref, func() error { return store.SavePassword(ref, binding) }); err != nil {
		return err
	}
	if err := s.reportBasicLogin(selected, binding); err != nil {
		return err
	}
	return output.NextStep(s.Streams.Out,
		"Run choreo "+loginProduct+" status"+s.contextFlag(name)+" to see what to run first.")
}

// basicGatewayKey reports whether key names the login product's recorded
// gateway, which the same password reaches.
func basicGatewayKey(identity contexts.Account, key string) bool {
	product := identity.Products[identity.LoginProduct]
	return product.Gateway != nil && key == contexts.GatewayKey(identity.LoginProduct)
}

var basicLoginDeadline = 30 * time.Second

// basicPassword is the password to prove: asked for with a masked prompt
// naming the user and host, or, where nothing may be asked, the one already
// stored for this url and username.
func (s Shell) basicPassword(store session.Store, ref string, binding session.Password, name, loginProduct string,
	noInput bool) (string, error) {
	if may, reason := s.mayPrompt(noInput); !may {
		stored, err := store.LoadPassword(ref)
		if err == nil && stored.BoundTo(binding.URL, binding.Username) {
			return stored.Password, nil
		}
		if err != nil && !isNoSession(err) {
			return "", err
		}
		return "", problem.New(problem.CategoryAuthPolicy, "auth.non_interactive",
			fmt.Sprintf("the %q context has no stored password and none can be asked for: %s", name, reason)).
			WithRecovery(fmt.Sprintf("Run choreo login --context %s where it can ask for the password, or "+
				"create a context that reads it from the environment with choreo context create <name> "+
				"--login-product %s --url <url> --username <user> --password-variable <VARIABLE>.",
				name, loginProduct))
	}
	host := binding.URL
	if parsed, err := url.Parse(binding.URL); err == nil && parsed.Host != "" {
		host = parsed.Host
	}
	password, err := s.prompter().Password(fmt.Sprintf("Password for %s at %s", binding.Username, host))
	if errors.Is(err, wizard.ErrNoAnswer) {
		return "", problem.New(problem.CategoryUsage, "shell.cancelled", "no password was given").
			WithRecovery("Nothing was stored. Run choreo login again and type the password.")
	}
	return password, cancelled(err)
}

// reportBasicLogin states what the login proved and stored. The password is
// never part of it.
func (s Shell) reportBasicLogin(selected contexts.Selection, stored session.Password) error {
	if _, err := fmt.Fprintln(s.Streams.Out); err != nil {
		return err
	}
	err := output.Fields(s.Streams.Out, [][2]string{
		{"Context", selected.Context.Name},
		{"Login", contexts.KindBasic + " (experimental)"},
		{"Username", stored.Username},
		{"URL", stored.URL},
		{"Products", selected.Identity.LoginProduct},
		{"Status", "logged in"},
	})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(s.Streams.Out, "\n%s\n", basicExperimental)
	return err
}
