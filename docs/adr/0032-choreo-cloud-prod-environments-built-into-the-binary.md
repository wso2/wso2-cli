# ADR 0032: Choreo Cloud Prod Environments Built into the Binary

**Status:** Accepted

This amends ADR 0029's environment file. Before this, every Choreo Cloud
environment's values came from `<state>/cloud/<env>.yaml`, and the source said
no hostname lived in it. That kept dev and stage hosts out of a public binary,
but it meant a person had to write a file before `choreo login` could reach
production, and the alpha is meant to sign in to prod with nothing to set up.
This records three decisions.

## Prod US and prod EU are built in, and a file overrides them

`prod-us` and `prod-eu` are built into the binary with the values the prod
deployment pins (wayfinder map 4, ticket 01):

| | `prod-us` | `prod-eu` |
| --- | --- | --- |
| `issuer` | `https://accounts.cloud.choreolabs.com` | `https://accounts.eu.cloud.choreolabs.com` |
| `baseDomain` | `cloud.choreolabs.com` | `eu.cloud.choreolabs.com` |
| `environment` | `prod-v2` | `prod-v2-eu` |
| `clientId` | `WSO2_CLI` | `WSO2_CLI` |
| `console` | `https://console.cloud.choreolabs.com` | `https://console.eu.cloud.choreolabs.com` |
| `observerDomain` | `obs.dp.us.cloud.choreolabs.io` | `obs.dp.eu.cloud.choreolabs.io` |

`CHOREO_CLOUD_ENV=prod-us` or `prod-eu` works with no file. A file at
`cloud/prod-us.yaml` or `cloud/prod-eu.yaml` replaces the built-in environment
whole: members it leaves out are not taken from the built-in one, so what the
file says is all that is used. Dev and stage stay file-only; their hosts are
not public.

The alternative was shipping the prod files with the installer. It splits the
values from the build that depends on them, and a user with an older file would
silently keep old hosts.

## Observers are served under their own domain

Prod serves its observers (agent logs, integration logs) under its data plane's
domain, `obs.dp.us|eu.cloud.choreolabs.io`, not under `obs.dp.<baseDomain>`,
which is a `.com` host that prod does not serve. So the environment gains an
optional `observerDomain`. When present, both observers are read from it;
when absent, they stay under `obs.dp.<baseDomain>`, as on dev. It is a
lowercase domain name, checked as `baseDomain` is.

## Prod refuses `--device` before anything happens

Prod registers `WSO2_CLI` for the authorization code grant with loopback
redirects, with no device-code grant. `choreo login --device` on a prod
environment, or on a context written for one, is refused as a usage error
before any context is written or any request is sent, saying prod signs in
with a browser only. This holds when a file overrides the environment: the
refusal is by the environment's name.
