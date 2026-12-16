# A module opts in to the basic login kind

**Status:** Proposed
**Date:** 2026-12-16

## Context and Problem Statement

ADR 0032 added a `basic` login kind and tied it to one product: Agent
Manager, `am`, with its token route as a shell constant. Other products that
a developer runs locally may serve the same kind of route: HTTP Basic in, a
Bearer token for the product's own API out. Each would need a shell release
to name its namespace and path, though the shell does nothing for one
product that it would not do for another.

Login stays OAuth by default: browser, or device code where no browser
opens. A password login is the exception a product asks for, not a choice
the shell offers every product.

## Decision

A module opts in to the basic kind in its product descriptor, as it opts in
to a machine client with `machine`:

    "product": {
      ...
      "basic": {"tokenPath": "/api/v1/auth/token"}
    }

A product whose installed module declares no `basic` block cannot be the
product of a basic context. The `am` module declares the path ADR 0032
assumed. Every rule of ADR 0032 stands, read with "the login product" for
"`am`":

- A basic context reaches one product, its login product, directly, and may
  record that product's gateway.
- The token is minted at the context's `url` followed by the descriptor's
  `tokenPath`. A `url` with a path keeps it, so a deployment behind a path
  prefix needs no setting of its own. The user cannot override the path.
- The password is bound to the `url` and username, withheld from the
  module's environment, and sent only over `https` or loopback `http`, with
  no redirect followed.

The `tokenPath` is a path and nothing else: it starts with `/`, and carries
no `//`, `..`, query or fragment. A receipt that breaks this is refused
whenever it is read, at install and after.

### Where the opt-in is checked

The context document is validated without receipts, so it holds a basic
context to one direct login product and no more. The descriptor is read
where a module is at hand:

- `choreo context create --basic` installs the login product, as an OAuth
  `context create` does, and refuses it when it declares no `basic` block.
  `--login-product` is required with `--basic`.
- `choreo context apply` refuses a basic context whose login product is
  installed and declares none, or no product descriptor at all. One left
  uninstalled under `--no-install` is taken as written, as every other
  product is.
- `choreo login` and the broker read the path from the installed module and
  refuse a product that declares none, so a context written by hand or
  before an upgrade that dropped the block is caught before a password is
  spent.

### The trust point

Installing a module is already an act of trust: its binary runs with the
user's access. The `basic` block adds one thing a module decides: that a
password may be spent for its product, and at which path. It cannot name a
host. The password goes only to the `url` the user put in the context, over
the transport rules above, and never to the module. A module that declared
the block for a product that serves no such route gets a refused login, not
a password.

## Considered Options

- **Keep `am` hard-coded and add products one release at a time.** Every
  new product waits on the shell for a constant, which is what the product
  descriptor exists to avoid.
- **Let the user state the token path in the context.** It invites a
  context file from someone else to redirect the password within a host,
  and a path prefix on the `url` already covers the deployments that need
  one.
- **Let any product take a basic login.** The shell would spend a password
  at a route a product never promised to serve.

## Consequences

- `ProductDescriptor` gains `basic`. Modules built before it declare none,
  and so cannot be a basic context's product until rebuilt.
- `choreo context create --basic` now installs its login product, where ADR
  0032 had it install nothing, since the descriptor it needs comes with the
  module. A product refused for declaring no `basic` block stays installed,
  as it would after any other install.
- A basic context must name `login.product`, on the command line and in a
  context file alike. ADR 0032 defaulted it to `am`; a file written then
  without it is refused until it names one.
- The kind stays experimental while no released product serves the route.
