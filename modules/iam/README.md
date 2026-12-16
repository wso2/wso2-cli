# The iam product module

This is a WSO2 CLI product module. It is a separate program: the `wso2` shell
resolves it from the managed module store and launches it, and the two speak the
module contract over the module's standard input and output.

It lives in this repository and is released by its own tag, independently of the
shell and of every other module:

```sh
git tag iam/v0.1.0-rc.1
git push origin iam/v0.1.0-rc.1
```

That tag builds the module for every supported platform, publishes the archives,
and regenerates the module catalog a user installs from. A release is refused if
no shell that exists can launch it.

## Working on it

```sh
# From the repository root.
make build-module NAMESPACE=iam
make test-module NAMESPACE=iam
make install-module NAMESPACE=iam   # then ./bin/choreo iam status
```

The workspace composes this module with the SDK from source, so a change to the
SDK reaches it without a release. The `go.mod` here requires the published SDK
at the version every other module in this repository requires, and carries no
`replace` directive.

## Commands

| Command | Does |
| --- | --- |
| `choreo iam status` | Reports this module's own status and what to run first. |
| `choreo iam user list` | Lists the users the deployment records. |
| `choreo iam app list` | Lists the applications the deployment records. |
| `choreo iam app create <name> [--project <handle> \| --ou <id-or-handle>] [--secret-file <file>] [--description <text>]` | Creates a backend application (`type: m2m`) that authenticates as itself with the client-credentials grant (`client_secret_basic`). It belongs to a project, by the `projectId` WSO2 Cloud gives the project (`--project`, else the context's project, by handle, name or id, from `/projects`); with neither, `--ou` places it in an organization unit, and a deployment of one unit uses that one. The result carries the client ID and the client secret, which the deployment hands out once; a note on standard error says so. `--secret-file` writes the secret to a new file (mode 0600) instead of showing it, and refuses a file that already exists before anything is created. The application reaches an environment with `environment deploy`. WSO2 Cloud records the application in the IAM draft a few seconds after answering, and a deploy in between leaves it out, so with a project the command dry-runs the project's first environment until the draft shows it (up to 30 reads a second apart), saying on standard error that it waits; it gives up with a note, not a failure. |
| `choreo iam app delete <app> [--project <handle>] [--yes]` | Asks `Delete the application <app>? This cannot be undone.` through the shell, then deletes it (`DELETE /applications/{id}`). The application is named by name, client ID or id. With a project (`--project`, else the context's), it waits as `app create` does until the draft shows the deletion. Deploy the deletion before deleting the project: an application still deployed when its project goes cannot be removed from the environment by any project's deploy. `--yes` deletes without asking. |
| `choreo iam app token create <app> --resource <identifier> --client-secret-file <file> [--env <id>] [--project <handle>]` | Mints an access token for a backend application with the client-credentials grant and an RFC 8707 `resource` indicator, at the token endpoint of the environment's own identity provider (`<gateway.baseUrl>/oauth2/token`, from `environment list`; `--env` defaults to the first environment). The application is named by name, client ID or id. The secret is read from a file so it is never typed on a command line. `invalid_client` is explained as an application that has not reached the environment yet, naming `environment deploy`. The token is shown once and stored nowhere; `-o json \| jq -r .token > token` feeds `choreo apim api invoke --token-file token`. |
| `choreo iam environment list [--project <handle>]` | Lists the organization's environments in promotion order (in the project's pipeline: `--project`, else the context's project), with the configuration version each runs and the issuer of its identity provider. Read from WSO2 Cloud's organization management service, which `/iam/v1` serves beside the identity provider's own routes. |
| `choreo iam environment deploy [<id>] [--project <handle>] [--shared <name>]... [--include-shared] [--with-dependencies] [--dry-run]` | Applies the latest configuration version to an environment (default the first), as the console's "Deploy to" does: `POST /environments/{id}/apply`, scoped to one project (`--project`, else the context's project). Only the project's own pending changes and what they need are sent, never another project's. A shared change (a resource created outside any project) is sent only when `--shared` names it or `--include-shared` is given, as the apply's `selection`. A dry run goes first: a variable or secret the environment lacks for a change being sent stops the deploy as `iam.values_missing`, naming each value and what uses it, and nothing is applied (this CLI does not set values). A `409 GTW-1032` (the environment lacks something a sent change needs) is reported as `iam.dependency_not_deployed`, naming it; `--with-dependencies` lets the control plane add it. A project with nothing pending is refused as `iam.nothing_to_deploy`, naming the pending shared changes. `--dry-run` stops after the check and reports what would be sent. A shared change `--shared` names that the draft does not show yet (one deleted moments ago) is waited for as `app create` waits. A `409 GTW-1039` (the environment holds a sent resource under another project, typically one deployed from a project deleted before its IAM deletions were deployed) is reported as `iam.owned_by_another_project`. The result's `queued` is `true` when another deploy was running and this one is applied after it. The apply carries the dry run's changes as its `selection`, so a change that reaches the draft between the two is not sent; a previewed change with no key is refused as `iam.change_without_key` before anything is applied; with `--with-dependencies` the control plane may add what they need. "Changes sent" is that selection, not a re-read of what the environment now runs. |
| `choreo iam resource-server list` | Lists the resource servers the deployment records. |
| `choreo iam resource-server create <name> --identifier <uri> [--description <text>] [--permission <handle>]... [--ou <id-or-handle>]` | Creates a resource server a product's access is bound to. `--identifier` is the absolute URI its tokens are bound to; it needs a scheme, not a host, so `urn:wso2:cloud` is accepted. `--ou` is required when the deployment records more than one organization unit. A permission refused after the resource server exists is `iam.permission_refused`, naming the resource server's id and the permissions already created. |
| `choreo iam resource-server delete <id-or-identifier> [--project <handle>] [--yes]` | Asks `Delete the resource server <id-or-identifier> and its permissions? This cannot be undone.` through the shell, then deletes the permissions and the resource server. With a project (`--project`, else the context's) it waits as `app create` does until the draft shows the deletion. `--yes` deletes without asking; a no is `shell.cancelled`, and where nothing may be asked (`--no-input`, `CHOREO_NO_INPUT`, no terminal) the shell refuses with `shell.non_interactive`, naming `--yes`, before anything is read. |

The module manages ThunderID, not Identity Server or Asgardeo. Create a context
that logs in through it with
`choreo context create <name> --login-product iam --url <url> --use`.

## What to change first

`cmd/choreo-module-iam/main.go` declares the command tree above in `commands()`
and binds each command to its handler. To call your product, a handler
needs access, and access is something the shell brokers rather than something a
module holds: declare an audience and a scope in `module.json` and in
`moduleOptions`, then ask for them with `request.Access.Acquire`. A module never
sees a credential and cannot obtain a second token.

`modules/example` is the worked example: a client on the product's REST
API, two read-only commands, and tests that drive the module through the
contract against a fake deployment. The guide at
`docs/guides/build-module-quickstart.md` walks through it.

## What this module must not do

It must not import anything under the shell's `internal` tree, and it must not
print to standard output: that stream carries protocol frames, and anything
written there directly corrupts them. Diagnostics go to standard error. Both
rules are asserted for every module under `modules/`, including this one, by the
tests in `internal/boundaries`.
