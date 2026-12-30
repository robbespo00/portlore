# Security

Please report vulnerabilities privately, through **Report a vulnerability** in the repository's Security tab, not in a public issue.

## What portlore defends against

The dashboard shows folders and command lines, so the main threat is another website, open in the same browser, reading or changing them.

- It listens on loopback only, unless told otherwise.
- Requests with an unknown `Host` header are refused, which stops DNS rebinding.
- Changes from other origins are refused, other local ports included.
- A strict Content Security Policy applies, and data from other programs is never inserted as HTML.
- Icons fetched from local servers are served in a sandbox.
- Page probes go only to this computer and never follow a redirect to another host.

## What it does not

There is no authentication. Any program or user on the same computer can read the dashboard, and so can anyone on the network if you use `--listen` with a non-loopback address.
