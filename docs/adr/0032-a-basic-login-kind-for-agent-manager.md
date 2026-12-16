# A basic login kind for Agent Manager

**Status:** Proposed; amended by
[ADR 0033](0033-a-module-opts-in-to-the-basic-login-kind.md)
**Date:** 2026-12-14

## Context and Problem Statement

A local Agent Manager is run by one developer who knows its admin username
and password. Logging in to it today needs its bundled ThunderID, a
registered OAuth client and a browser or device-code round trip, which is
more ceremony than a local install warrants.

Agent Manager will add a route that takes `Authorization: Basic` and answers
with a JWT access token for its own API. Its API itself stays Bearer-only.
As of 2026-12-14 neither the route nor any pull request for it exists in
`wso2/agent-manager`, and `amctl` offers only PKCE and client credentials.

Every login kind so far is OAuth. Contexts hold no credential (ADR 0012),
and a module only ever receives a token the shell minted for it.

## Decision

Add a `basic` login kind. A password is spent only at Agent Manager's token
route; the module receives the JWT it returns, exactly as it receives a token
under any other kind.

### What the user does

Local development, password kept in the OS secure store:

    choreo context create local-am --login-product am \
      --url http://localhost:9000 --basic --username admin
    choreo login --context local-am   # asks for the password
    choreo am agents list --context local-am
    choreo logout --context local-am  # removes the stored password

Login names the context. A bare `choreo login` logs in to the WSO2 Cloud
context when `CHOREO_CLOUD_ENV` is set, and otherwise asks which context or
takes the selected one, so it reaches `local-am` only when that is the one
context or the selected one. `choreo context use local-am` makes the
`--context` flag unnecessary on later commands.

CI, password read from a named environment variable, no login step:

    choreo context create ci-am --login-product am \
      --url https://am.internal --username admin \
      --password-variable AM_PASSWORD --use

`--password-variable` implies `--basic`. What the context records:

    credentialRef: local-am          # or, under login,
    login:                           #   passwordVariable: AM_PASSWORD
      kind: basic
      username: admin

### Rules

- **One product.** A basic context reaches `am` at its `--url` and nothing
  else. Adding another product to it, or running another product's command
  under it, is refused naming the kind. The `am` record may name a gateway,
  which receives the minted token and never the password.
- **Transport.** `https://` anywhere; `http://` only for a loopback host.
  The password never crosses an unencrypted link off the machine. The token
  request goes through the broker's trusted HTTP client, so a redirect to a
  non-loopback `http://` URL is refused as it is for every other grant.
- **No credential in the file.** The username is recorded; the password is
  named, by secure-store reference or by environment variable, never held.
- **The password is bound to where it is spent.** The stored password's
  binding is the `am` URL and the username, as an OAuth session's is its
  issuer and client. Any write that changes either one ends the stored
  password, as it ends a session whose binding changed: `choreo context
  apply` asks first, as it does for a session; `choreo context edit` and
  `choreo context product add --replace` end it without asking. Without
  this, a shared context file that redefines `local-am` with another URL
  would send the stored password there on the next command.
- **The password never reaches the module.** A `passwordVariable` is
  withheld from the module's environment like a `clientSecretVariable`,
  whatever its name, including one under the module's `CHOREO_AM_` prefix.
- **Login proves the password.** `choreo login` asks for it with a masked
  prompt naming the host (`Password for admin at localhost:9000:`) and
  mints one token before it stores anything, so a wrong password fails at
  login, not at the next command. Under `--no-input` with no stored
  password, login and every command are refused naming `choreo login` and
  `--password-variable`.
- **Token per invocation.** Each command mints a fresh token, as the
  client-credentials kind does. Nothing but the password is stored.
- **What is verified.** The response must carry a Bearer `access_token`
  that is not yet expired. Audience and scopes are not checked: the shell
  has no declaration to check them against, and the token comes from the
  product it is spent at. This is a weaker guarantee than the OAuth kinds
  give, and it is accepted because the token is minted by the service it
  is spent at, and reaches only that service and its recorded gateway.

### Assumed token route

    POST <am-url>/api/v1/auth/token
    Authorization: Basic base64(username:password)
    200 {"access_token": "...", "token_type": "Bearer", "expires_in": 3600}
    401 on a wrong username or password

The path is one constant. The kind is marked experimental in `choreo login`
output and the command reference until a released Agent Manager serves the
route and one live login has been recorded.

## Considered Options

- **Send Basic on every API request, handing the module the header.** Agent
  Manager's API does not accept it, and it would put the user's password in
  the module's process, which no other kind does.
- **ThunderID's password grant.** OAuth 2.1 drops it, ThunderID support is
  unconfirmed, and it keeps ThunderID in a path this kind exists to skip.
- **Client credentials against the bundled ThunderID.** Works today, but
  needs a client registered first, which is the ceremony being removed.

## Consequences

- `pat` stays the only legal but unimplemented kind; `basic` joins the
  implemented ones in the kind gate and the broker.
- The fake Agent Manager used by the module's tests grows the token route,
  and is the only evidence the kind works until Agent Manager ships it.
- `choreo whoami` and `choreo context show` name the kind and the username.
- A `passwordVariable` can name any environment variable, so a context file
  from someone else can point it at an unrelated secret and a URL of their
  choosing. `clientSecretVariable` already carries the same risk; applying a
  shared file stays an act of trust in its author.
- The wizard gains its first masked prompt.
