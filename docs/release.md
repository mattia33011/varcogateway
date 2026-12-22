# Releasing Varco

A release is a tag. Pushing a tag `vMAJOR.MINOR.PATCH` (for example `v0.1.0`)
runs `.github/workflows/release.yml`, which publishes two packages with the same
version, the tag without the `v`:

| What | Where | Example |
|------|-------|---------|
| Container image, `linux/amd64` and `linux/arm64` | `ghcr.io/mattia33011/varcogateway:<version>` | `ghcr.io/mattia33011/varcogateway:0.1.0` |
| Helm chart, as an OCI package | `oci://ghcr.io/mattia33011/charts/varco`, version `<version>` | `helm install varco oci://ghcr.io/mattia33011/charts/varco --version 0.1.0` |

The chart is pushed to `oci://ghcr.io/mattia33011/charts`, and Helm adds the name
of the chart (`varco`). It is not pushed next to the image, because the image
already is the package `ghcr.io/mattia33011/varcogateway`. The decision about the
distribution fixes the registry and the version, not this path.

There is no `latest` tag, for the image or the chart: a version is the only way
to name what is installed, and the chart pins the image by its `appVersion`.
No tag of a package moves, except when the run of a tag is repeated. No GitHub Release is created, and the
workflow commits nothing.

## Version

The tag is validated by `dev/release/version.sh` (tested by `make lint-release`):

| Tag | Result |
|-----|--------|
| `v0.1.0`, `v1.2.3`, `v10.20.30` | version `0.1.0`, ... |
| `v1.2.3-rc.1`, `v1.0.0-alpha` | accepted, version `1.2.3-rc.1`: a prerelease |
| `v1`, `v1.2`, `1.2.3`, `V1.2.3` | refused |
| `v1.2.3+build` | refused: a `+` cannot be in the tag of an image |
| `v01.2.3`, `v1.2.3-01` | refused: no leading zeros in numbers |

A prerelease publishes the same two packages with its own version and moves
nothing else (there is no `latest` to move), so a prerelease cannot become what
people install by mistake: they have to ask for that version.

In the repository, `deploy/chart/Chart.yaml` keeps `version` and `appVersion`
`0.1.0` as a placeholder. The workflow sets both to the version of the tag when it
packages (`helm package --version X --app-version X`) and checks the result.
The default `image.tag` is empty, which means the `appVersion`: the chart of a
version installs the image of the same version. `Chart.yaml` is not edited for a
release.

The binary prints its version: `varco -version` (set at build time with
`-ldflags "-X main.version=..."`, `dev` for a local build). The image has the
OCI labels `source`, `version`, `revision`, `licenses` (Apache-2.0) and `title`.

## What the workflow does

All jobs have `permissions` of their own; the default of the workflow is none.

1. **Verify** (`contents: read`, `checks: read`). Validates the tag and derives
   the version. Checks that the tagged commit is on `main`, and that the jobs
   of the CI workflow (Contract, Backend, Frontend, Chart, Release scripts,
   Build) passed on it (`dev/release/ci-passed.sh`). It does not run the tests
   again: the CI already ran them on that exact commit, and the choice
   costs seconds instead of minutes. The end to end Cluster test is not
   required, because it runs on pull requests only.
2. **Image** (`contents: read`, `packages: write`). Builds the image with Docker
   Buildx and pushes it with the version tag and the provenance attestation of
   BuildKit. There is no QEMU: the build stages run on the runner and cross
   compile, and the last stage only copies files. Checks that the pushed image
   holds exactly `linux/amd64` and `linux/arm64`.
3. **Publish chart** (`contents: read`, `packages: write`). Runs after the image.
   Lints and packages the chart with the version of the tag, checks the version,
   the `appVersion` and that the default image is
   `ghcr.io/mattia33011/varcogateway:<version>`, pushes it, and pulls its metadata back.
4. **Summary** (no permission). Writes the image and the chart by digest, and
   the `helm install` command, to the summary of the run.

Only the two jobs that push have `packages: write`. Nothing sets the visibility
of a package. Actions are pinned by commit SHA, like in the other workflows.

## Cutting a release

1. Merge everything into `main` and wait for the CI of the merge commit to pass.
2. Tag that commit and push the tag:

   ```sh
   git switch main && git pull --ff-only
   git tag -a v0.1.0 -m "Varco 0.1.0"
   git push origin v0.1.0
   ```

3. Follow the run (`gh run watch`, or the Actions tab). If Verify fails because
   the CI had not finished, run the failed jobs again once it has.
4. Check the result, below.

### Check the result

- The summary of the run lists the image and the chart by digest.
- Under the repository, **Packages** shows `varco` and `charts/varco`, both
  **Private**, linked to the repository.
- With a token with `read:packages`:

  ```sh
  echo "$TOKEN" | docker login ghcr.io -u <user> --password-stdin
  docker buildx imagetools inspect ghcr.io/mattia33011/varcogateway:0.1.0   # two platforms
  docker run --rm ghcr.io/mattia33011/varcogateway:0.1.0 -version           # varco 0.1.0
  echo "$TOKEN" | helm registry login ghcr.io -u <user> --password-stdin
  helm show chart oci://ghcr.io/mattia33011/charts/varco --version 0.1.0
  ```

### A bad release

The registry does not refuse to push a version that exists, so running the
workflow again for the same tag replaces that version. Do not reuse a tag that
anybody has pulled. To undo a release that must not exist:

1. Delete the tag: `git push origin :refs/tags/v0.1.0` and `git tag -d v0.1.0`.
2. Delete the package versions in the GitHub page of each package
   (**Package settings**, then **Delete this version**), or with
   `gh api -X DELETE /user/packages/container/varco/versions/<id>` (and
   `container/charts%2Fvarco` for the chart) using a token with
   `delete:packages`. Anybody who already pulled it keeps it, so prefer a new
   patch version to deleting one that was installed.
3. Fix, merge and tag the next version, not the same one, unless nobody pulled it.

## Private packages

A new package pushed with the `GITHUB_TOKEN` is private, and stays so: the
workflow never changes it. The image carries
`org.opencontainers.image.source=https://github.com/mattia33011/varcogateway`, which
links the package to the repository: its access then follows the repository
(private while the repository is private), and the workflow of the repository can
push to it. The chart package gets the same link from the repository that
publishes it. If a package does not show the link, connect it by hand in its
settings (**Connect repository**).

When the repository becomes public, packages do not: they are made public one by
one in their settings, a deliberate step that no workflow does.

### Pulling the private image in a cluster

The cluster needs a credential to pull from `ghcr.io`: a personal access token
(classic) with only `read:packages`, of a person who can read the package, or a
token of a machine user that was given read access to it. Create the pull secret
in the namespace of the release and name it in the values:

```sh
kubectl -n apim create secret docker-registry ghcr \
  --docker-server=ghcr.io --docker-username=<user> --docker-password="$TOKEN"
```

```yaml
imagePullSecrets:
  - name: ghcr
```

Installing the chart from the registry needs the same token on the machine that
runs Helm: `helm registry login ghcr.io -u <user> --password-stdin`.

## Before the first release

Check once, before creating `v0.1.0`.

Read with `gh` while writing the workflow (the owner can read them again in the
repository settings):

- The repository is private and owned by a user account.
- Actions is enabled, and every action is allowed. The default permission of the
  `GITHUB_TOKEN` is **read**: the workflow does not depend on it, because it
  declares its `permissions` (a job asks `packages: write` itself).
- There is no tag yet, so `v0.1.0` is free.

Only the owner can check, in the settings of the account and the repository:

- **Settings, Actions, General, Workflow permissions**: the explicit
  `permissions` of the workflow are enough; nothing to change if it stays on
  read.
- Whether the account may create packages with the token of a workflow, and the
  visibility a new package gets (private by default for a user account). The
  first push creates the packages `varco` and `charts/varco`: if it is refused
  with `permission_denied: write_package`, no package of that name exists yet and
  the token cannot create it; see the repository's **Actions** settings and
  **Packages** of the account.
- After the first run: that both packages are **Private** and linked to the
  repository (**Packages** of the repository). If the link is missing, connect it.
- That `read:packages` is the only scope of the token given to clusters.
- That the CI is green on `main`, since Verify requires it.

The workflow could not be run here: a first real run is a test of its
publishing steps. If `v0.1.0` fails halfway, follow *A bad release* and tag again;
a prerelease tag such as `v0.1.0-rc.1` is a cheaper first try of the whole path
(it creates the same two packages under another version).
