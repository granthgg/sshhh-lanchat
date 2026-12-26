# Releasing

## Cutting a release

```sh
# 1. bump `const version` in cmd/lanchat/main.go and commit
# 2. tag and push — CI does the rest
git tag v2.8.0
git push origin v2.8.0
```

The [release workflow](../.github/workflows/release.yml) cross-compiles all six
desktop targets with the newest Go, writes `checksums.txt` (SHA-256 of every
asset), and publishes a GitHub Release whose notes lead with the one-command
installers.

It publishes nothing if a test fails or `govulncheck` finds a known vulnerability
that lanchat's code can reach. CI runs the same check on every push and once a
week, because flaws are found in code that hasn't changed. The usual fix is to
update Go or the library it names:

```sh
go get -u ./... && go mod tidy
```

The build and the publishing are separate jobs, so that no test, dependency or
build script ever runs with permission to publish. Each file also gets a signed
[attestation](https://docs.github.com/actions/security-guides/using-artifact-attestations-to-establish-provenance-for-builds)
saying which commit and workflow built it. Anyone can check it:

```sh
gh attestation verify lanchat-macos-arm64 --repo granthgg/sshhh-lanchat
```

Actions are pinned to exact commits. To update one, replace both the commit and
the version in the comment beside it.

## Protecting the repository

Everything above trusts the GitHub account: whoever can push to `main` decides
what the installers run. These settings on GitHub are worth having:

- **Two-factor sign-in** on every account that can push.
- **A ruleset for `main`** (Settings → Rules) that blocks force pushes and deletion.
- **A ruleset for `v*` tags** that blocks changing or deleting them.
- **Private vulnerability reporting** (Settings → Advanced Security), so that
  someone who finds a hole can tell you without telling everyone.

## How installs stay warning-free today

The binaries are **not code-signed**, so a *browser-downloaded* copy triggers
Windows SmartScreen ("unknown publisher") and macOS Gatekeeper ("unverified
developer"). Those warnings are keyed to the *download path*, not the file
contents: browsers stamp downloads with a mark (mark-of-the-web on Windows,
`com.apple.quarantine` on macOS) that tells the OS to screen them.

The web installers ([get.ps1](../scripts/get.ps1), [get.sh](../scripts/get.sh))
therefore:

1. download with `Invoke-WebRequest` / `curl` instead of a browser,
2. **verify the SHA-256 against the release's `checksums.txt`**, and install
   nothing if either is missing or they differ. This catches a damaged or swapped
   file, though not a release that was itself replaced; the attestation does that,
3. clear any download mark (`Unblock-File` — the same thing Scoop does), and
4. install onto the user's PATH.

Result: no popup, and more assurance than a click-through.

## Removing the warnings permanently (the real fix)

Signing attaches a verified publisher identity to the file itself, so even
browser downloads stop warning. Options, cheapest-first:

### Windows — Authenticode signing

| Option | Cost | Notes |
|---|---|---|
| **SignPath.io Foundation** | free | Free code-signing for open-source projects; integrates with GitHub Actions. Apply at signpath.org. |
| **Azure Trusted Signing** | ~$10/month | Microsoft's hosted signing; open to individuals with 3+ years of verifiable identity history (supported regions). Has a GitHub Action. |
| **OV certificate** | ~$100–400/yr | Signs immediately, but SmartScreen reputation still builds over weeks of downloads. |
| **EV certificate** | ~$300–500/yr | Immediate SmartScreen reputation; requires a registered business. |

Once you have any of these, add a signing step to `release.yml` between
`make cross` and the checksum step (each provider documents its Action).

Also useful regardless of signing:

- **Defender false positives**: Go binaries occasionally trip heuristics.
  Submit the file at <https://www.microsoft.com/en-us/wdsi/filesubmission> as a
  false positive — Microsoft typically clears it within days, for everyone.
- **winget**: after signing, submit a manifest to
  [microsoft/winget-pkgs](https://github.com/microsoft/winget-pkgs) so
  `winget install lanchat` works with no warnings at all.
- **Scoop**: a bucket manifest works fine even unsigned (Scoop downloads via
  CLI, so no mark-of-the-web).

### macOS — Developer ID + notarization

1. Join the Apple Developer Program ($99/yr) and create a **Developer ID
   Application** certificate.
2. In CI: `codesign --sign "Developer ID Application: …" --options runtime`,
   then `xcrun notarytool submit --wait`, then `xcrun stapler staple`.
   (Needs a macOS runner for the binaries' signing/stapling step.)
3. After that, even browser-downloaded binaries pass Gatekeeper.

Free alternative that most Mac CLI users prefer anyway: a **Homebrew tap**
(`brew install granthgg/tap/lanchat`). Create a `homebrew-tap` repository with
a formula pointing at the release tarball + its SHA-256 — Homebrew downloads
aren't quarantined, so there's no Gatekeeper prompt and no cert needed.

Note: Go's linker already ad-hoc-signs `darwin/arm64` binaries during
cross-compilation (Apple Silicon requires at least an ad-hoc signature to
execute), which is why the current builds run at all once quarantine is
cleared. Ad-hoc signatures carry no identity, so they don't satisfy Gatekeeper
for downloaded files — only real Developer ID signing plus notarization does.
