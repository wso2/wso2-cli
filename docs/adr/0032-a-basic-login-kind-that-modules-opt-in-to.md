# A basic login kind that modules opt in to

**Status:** Proposed
**Date:** 2026-12-16

## Context and Problem Statement

A product run locally by one developer often has an admin username and
password that developer knows. Logging in to it through OAuth needs an
identity provider, a registered client and a browser or device-code round
trip, which is more ceremony than a local install warrants. Some products
serve, or will serve, a token route of their own: HTTP Basic in, a Bearer
token for the product's own API out. Their APIs stay Bearer-only.

Every login kind so far is OAuth. Contexts hold no credential (ADR 0012),
and a module only ever receives a token the shell minted for it. Login stays
OAuth by default; a password login is the exception a product asks for, not
a choice the shell offers every product.

## Decision

Add a `basic` login kind. A password is spent only at the login product's
own token route; the module receives the token it returns, exactly as it
receives a token under any other kind.

### A module opts in

A module declares the route in its product descriptor, as it opts in to a
machine client with `machine`:

    "product": {
      ...
      "basic": {"tokenPath": "/api/v1/auth/token"}
    }

A product whose installed module declares no `basic` block cannot be the
product of a basic context. The token is minted at the context's `url`
followed by `tokenPath`; a `url` with a path keeps it, so a deployment
behind a path prefix needs no setting of its own. The user cannot override
the path. `tokenPath` is a path and nothing else: it starts with `/` and
carries no `//`, `..`, query or fragment. A receipt that breaks this is
refused whenever it is read.

### What the user does

Local development, password kept in the OS secure store, for a product
whose module opts in (`am` here):

    choreo context create local-am --login-product am \
      --url http://localhost:9000 --basic --username admin
    choreo login --context local-am   # asks for the password
    choreo am agents list --context local-am
    choreo logout --context local-am  # removes the stored password

Login names the context. A bare `choreo login` logs in to the WSO2 Cloud
context when `CHOREO_CLOUD_ENV` is set, and otherwise asks which context or
takes the selected one, so it reaches `local-am` only when that is the one
context or the selected one.

CI, password read from a named environment variable, no login step:

    choreo context create ci-am --login-product am \
      --url https://am.internal --username admin \
      --password-variable AM_PASSWORD --use

`--password-variable` implies `--basic`; `--login-product` is required with
either. What the context records:

    credentialRef: local-am          # or, under login,
    login:                           #   passwordVariable: AM_PASSWORD
      kind: basic
      username: admin
      product: am

### Rules

- **One product.** A basic context reaches its login product, directly, at
  its `url` and nothing else. Adding another product to it, or running
  another product's command under it, is refused naming the kind. The
  record may name a gateway, which receives the minted token and never the
  password.
- **Transport.** `https://` anywhere; `http://` only for a loopback host.
  The `url` carries no query, fragment or user information. The password
  never crosses an unencrypted link off the machine, and the token request
  follows no redirect: Go keeps the `Authorization` header on a redirect to
  the same host on another port, so the password would follow one.
- **No credential in the file.** The username is recorded; the password is
  named, by secure-store reference or by environment variable, never held.
- **The password is bound to where it is spent.** The stored password's
  binding is the `url` and the username, as an OAuth session's is its
  issuer and client. Any write that changes either one ends the stored
  password, as it ends a session whose binding changed: `choreo context
  apply` asks first, as it does for a session; `choreo context edit` and
  `choreo context product add --replace` end it without asking. Without
  this, a shared context file that redefines `local-am` with another URL
  would send the stored password there on the next command.
- **The password never reaches the module.** A `passwordVariable` is
  withheld from the module's environment like a `clientSecretVariable`,
  whatever its name, including one under the module's own prefix.
- **Login proves the password.** `choreo login` asks for it with a masked
  prompt naming the host (`Password for admin at localhost:9000:`) and
  mints one token before it stores anything, so a wrong password fails at
  login, not at the next command. Under `--no-input` with no stored
  password, login and every command are refused naming `choreo login` and
  `--password-variable`.
- **Token per invocation.** Each command mints a fresh token, as the
  client-credentials kind does. Nothing but the password is stored.
- **What is verified.** The response must be a 200 carrying a Bearer
  `access_token` that states its lifetime and has not expired by the time
  it arrives. Audience and scopes are not checked: the shell has no
  declaration to check them against. This is a weaker guarantee than the
  OAuth kinds give, accepted because the token is minted by the service it
  is spent at, and reaches only that service and its recorded gateway.

### Where the opt-in is checked

The context document is validated without receipts, so it holds a basic
context to one direct login product and no more. The descriptor is read
where a module is at hand:

- `choreo context create --basic` installs the login product, as an OAuth
  `context create` does, and refuses it when it declares no `basic` block.
- `choreo context apply` refuses a basic context whose login product is
  installed and declares none, or no product descriptor at all. One left
  uninstalled under `--no-install` is taken as written, as every other
  product is.
- `choreo login` and the broker read the path from the installed module
  and refuse a product that declares none, so a context written by hand,
  or one whose module was upgraded to a version without the block, is
  caught before a password is spent.

### The trust point

Installing a module is already an act of trust: its binary runs with the
user's access. The `basic` block adds one thing a module decides: that a
password may be spent for its product, and at which path. It cannot name a
host. The password goes only to the `url` the user put in the context,
over the transport rules above, and never to the module. A module that
declared the block for a product that serves no such route gets a refused
login, not a password.

## Considered Options

- **Send Basic on every API request, handing the module the header.** The
  products' APIs do not accept it, and it would put the user's password in
  the module's process, which no other kind does.
- **An identity provider's password grant.** OAuth 2.1 drops it, and it
  keeps the identity provider in a path this kind exists to skip.
- **Client credentials against a bundled identity provider.** Works today,
  but needs a client registered first, which is the ceremony being removed.
- **Let any product take a basic login.** The shell would spend a password
  at a route a product never promised to serve.
- **Let the user state the token path in the context.** It invites a
  context file from someone else to redirect the password within a host,
  and a path prefix on the `url` already covers the deployments that need
  one.

## Consequences

- `ProductDescriptor` gains `basic`. The `am` module declares it, at
  `/api/v1/auth/token`; modules built without it cannot be a basic
  context's product until rebuilt with it.
- `pat` stays the only legal but unimplemented kind; `basic` joins the
  implemented ones in the kind gate and the broker.
- No released product serves the route yet, so the kind is marked
  experimental in `choreo login` output and the command reference until
  one does and a live login has been recorded. A fake token route in the
  shell's tests is the only evidence it works until then.
- `choreo whoami`, `choreo context show` and `choreo doctor` name the kind
  and the username.
- A product refused at `choreo context create` for declaring no `basic`
  block stays installed, as it would after any other install.
- A `passwordVariable` can name any environment variable, so a context file
  from someone else can point it at an unrelated secret and a URL of their
  choosing. `clientSecretVariable` already carries the same risk; applying a
  shared file stays an act of trust in its author.
- The wizard gains its first masked prompt.
