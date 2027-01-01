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

The [optional Unix backend](website/src/content/docs/guides/runtime-setup.md)
in Beta 1 is for trusted programs and operators. Only the administrator
of a stopped node can opt in locally. Please report any way to activate
it remotely, execute a job as the daemon account, obtain GDAC credentials,
modify managed inputs or access another job's private output.

On this backend the program can use the files and devices its Unix
identity can reach. This includes group-readable data outside the declared
inputs and potentially GPUs outside the allocation. Keep SSH keys private,
protect linked files with host permissions and run code that respects
device assignments. Jobs share the host's network and shared memory.

For example, when you [publish a dataset from a job](OPERATIONS.md#publish-a-directory),
GDAC checks the Worker's manifest and records its digest. You still rely
on the Worker to produce the correct training data. If the Worker can use
that authorization to publish a different package or version, please
report it.

See the [operator guide](OPERATIONS.md#deploy-multiple-nodes) for node
roles, client access and recovery.
