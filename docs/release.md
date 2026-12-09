# Releases

The server and the browser extension are shipped independently. Each artifact
has its own SemVer version and its own Git tag.

## Versioning

- Server: `nix/package.nix` → tag `vX.Y.Z`.
- Extension: `extension/manifest.json` → tag `ext-vX.Y.Z`.
- The first stable release is `1.0.0` for both. After that the versions move
  independently.
- A server major bump means a breaking change to the HTTP API, the database
  schema, or the configuration contract. When the extension adopts a new
  incompatible API, it gets its own major bump.
- Within `1.x`, the server keeps the HTTP API, the database schema, and the
  configuration contract backward compatible. Breaking changes wait for
  `2.0.0`.
- Record tested server/extension pairs in the compatibility table below.
- Browsers are release targets, not separate products: one extension version
  ships `ytqueue-firefox-X.Y.Z.xpi` and, when supported, a Chrome build from
  the same tag.

## Compatibility

| Server | Extension |
| --- | --- |
| 1.0.x | 1.0.x |

## Before a release

1. Complete the soak/live checks for the changed component.
2. Update `CHANGELOG.md`: move items from `Unreleased` to the new version
   section and set the date.
3. Bump the version in the artifact's single source:
   - server: `nix/package.nix`;
   - extension: `extension/manifest.json`.
4. Run the local checks:

   ```bash
   nix flake check
   nix develop -c go test ./...
   nix develop -c go vet ./...
   nix develop -c web-ext lint --source-dir extension --warnings-as-errors
   nix develop -c actionlint
   nix fmt -- --ci
   ```

5. Commit the bump and changelog.

## Server release

```bash
git tag vX.Y.Z
git push origin vX.Y.Z
```

The tag triggers `.github/workflows/release-server.yml`: it validates that the
tag matches `nix/package.nix`, builds static `linux/amd64` and `linux/arm64`
tarballs, writes `SHA256SUMS`, and creates a GitHub Release with the `Server`
changelog section. Nix remains the primary installation path; the tarballs are
a convenience.

To exercise the build without publishing, run the workflow manually
(`workflow_dispatch`); it uploads the artifacts to the workflow run and does not
create a release.

## Extension release

```bash
git tag ext-vX.Y.Z
git push origin ext-vX.Y.Z
```

The tag triggers `.github/workflows/release-extension.yml`: it validates the
tag against `extension/manifest.json`, lints, builds, signs the unlisted XPI via
AMO, and creates a GitHub Release with the `Extension` changelog section.

AMO signing needs the `WEB_EXT_API_KEY` and `WEB_EXT_API_SECRET` secrets in the
protected `release` environment. Create the credentials at
<https://addons.mozilla.org/developers/addon/api/key/>. The signing step waits up
to 15 minutes for AMO approval; the job timeout is 45 minutes. A manual run
skips signing and only uploads the unsigned ZIP.

If publishing fails after a successful signing, download the signed XPI from
the workflow artifacts and create the release manually. Do not re-run the
signing job: AMO refuses to reuse the version.

After the release, install the XPI from the GitHub Release over the previous
version and smoke-test the popup and context menus. AMO refuses to reuse a
version, so bump the manifest before every signed release.

## Future browser targets

The extension tag names the product, not the browser. Adding Chrome means:
add a `chrome` entry to the release matrix, generate its manifest from the
shared source, and package a ZIP (or publish to the Chrome Web Store). If the
browser release cadences diverge, introduce `ext-firefox-v*` / `ext-chrome-v*`
tags with independent versions; the existing `ext-v*` tags stay historical.
