# Security policy

## Report a vulnerability

If you suspect a vulnerability, **please report it privately**. This
includes commands that run without authorization and package transfers
that expose files outside the approved directory.

Open [GDAC's security advisories](https://github.com/XM-71-HOPE/gdac/security/advisories)
and select **Report a vulnerability**. This is the only reporting channel
we use for security issues. If the button is missing or the form is
unavailable, please wait and try again later. Keep reports and proposed
fixes out of public issues, discussions and pull requests.

### What to include

- What someone could do, what access they started with and what you
  expected GDAC to prevent.
- The output of `gdac --version`, including `+modified` if present. This
  identifies the client. Include the release or revision of the affected
  daemons separately if you know it.
- The relevant node roles, client access levels and runtime. Use made-up
  names for machines, users and paths.
- The smallest example you can safely share. If you need to reproduce it,
  use a disposable network you control with synthetic data.

Even in a private report, leave out private keys, invitations, recovery
codes and real datasets. Never attach your deployment directory
(`~/.gdac` by default). If a log helps, share only a redacted excerpt.

## Supported versions

Only the latest published prerelease receives security support. We welcome
reports about older versions and `main` too.

We review reports privately and coordinate disclosure with the reporter.
We merge security fixes into `main` and ship them in the next release.
We don't backport fixes to older prereleases.

If you're running an affected version, [upgrade the whole network](OPERATIONS.md#upgrade-a-network)
when a fixed release is available.

## What GDAC assumes about your network

GDAC is designed for a small group of operators who trust one another.
An Operator can submit shell commands and read other operators' job logs and
outputs. A Viewer can see job descriptions and scheduling information.
If a Viewer can submit a job or read its logs, please report it.

The administrators of voting hosts (`compute` and `voter`) control the
network. Give these roles only to hosts you trust with the entire network.

An `entry` or `worker` can store packages, and a `worker` can run assigned
jobs. Trust each host with the data it receives. Neither role grants
control-store credentials or client permission to submit jobs.

In Beta 1, the [optional Unix backend](website/src/content/docs/guides/runtime-setup.md)
uses dedicated job identities. Use it only on a trusted host. Jobs can
reach local network services. Keep credentials out of inputs and
directories shared with jobs. Please report unexpected access to private
files, another job's private outputs or the daemon's credentials.

CPU authorization alone must never grant Unix jobs GPU access. The
experimental GPU option requires a separate local administrator grant
for a dedicated physical Worker. Report access to an unapproved device
or a grant that silently follows a replacement card.

For example, when you [publish a dataset from a job](OPERATIONS.md#publish-a-directory),
GDAC checks the Worker's manifest and records its digest. You still rely
on the Worker to produce the correct training data. If the Worker can use
that authorization to publish a different package or version, please
report it.

See the [operator guide](OPERATIONS.md#deploy-multiple-nodes) for node
roles, client access and recovery.
