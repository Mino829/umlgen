# Security Policy

## Supported Versions

We release security updates only for the latest minor version of `umlgen`. Older minor lines are not supported; please upgrade to the latest 1.1.x release.

| Version  | Supported          |
| -------- | ------------------ |
| 1.1.x    | :white_check_mark: |
| < 1.1.0  | :x:                |

## Reporting a Vulnerability

Please report security vulnerabilities privately via GitHub Security Advisories:

[https://github.com/Mino829/umlgen/security/advisories/new](https://github.com/Mino829/umlgen/security/advisories/new)

Alternatively, you can email the maintainer directly. Contact information is available on the maintainer's GitHub profile.

Please include:
- A clear description of the vulnerability
- Steps to reproduce the issue
- The affected version(s)
- Any suggested remediation, if you have one

We aim to acknowledge reports within 72 hours and will provide updates on our investigation and remediation timeline.

## Security Design

`umlgen` is designed to run locally and does not send source code to external services by default. Source files are parsed locally, and generated PlantUML/SVG outputs are written to the local file system.

The [GitHub Actions reusable workflow](docs/github-actions.md) uses the comparison merge-base's `.umlgen.yaml` for both diagrams and the optional relationship report. If that commit has no config, it uses CLI defaults. The receipt and run summary say whether the PR changes that file. Only the documented PR-body filters are allowed; fences in HTML comments are ignored, and callers can disable body filters entirely. PlantUML runs locally under its `SANDBOX` profile using a SHA-256-pinned JAR.

Before extracting the Linux amd64 `umlgen` archive, the workflow checks its SHA-256 against `SHA256SUMS.txt` from the same GitHub Release. The default CLI version must also match the digest recorded in the workflow. If the caller supplies `umlgen-sha256`, that digest must match too. Other versions without a caller-supplied digest are checked only against their release's checksum file. A matching checksum from the same release does not independently establish provenance.

The [release workflow](.github/workflows/release.yml) requires the tagged commit to be on `origin/main`, disables shared Go caches for the release build, and creates a GitHub build provenance attestation for each release archive before publishing. For an attested release, users can verify a downloaded archive with `gh attestation verify <archive> --repo Mino829/umlgen`. The reusable workflow's checksum checks do not verify attestations.

The online Windows installer checks the `umlgen` archive against the Release API's asset digest. Its optional native PlantUML download is pinned to a version and digest in the script; selecting a different version requires its SHA-256. The macOS installer checks the archive against the release's checksum file and follows only HTTPS download redirects.

`umlgen update --check` explicitly queries the latest stable GitHub Release. `umlgen update` delegates to Homebrew or Scoop for their installations. For standalone release binaries it downloads the platform archive over HTTPS, verifies the Release API's SHA-256 digest, and checks the staged executable's version before replacing the running installation. This digest is not an independent signature or an attestation check. Diagram commands do not check for updates.

## Disclosure Policy

We follow a coordinated disclosure approach:
1. We investigate and develop a fix
2. We release a patched version
3. We publish a security advisory within 90 days of the report, or sooner if the vulnerability is actively exploited
