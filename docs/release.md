# Releasing Varco

A release is a tag. Pushing a tag `vMAJOR.MINOR.PATCH` (for example `v0.1.0`)
runs `.github/workflows/release.yml`, which publishes the image and the chart, in
two places for the chart, with the same version, the tag without the `v`:

| What | Where | Example |
|------|-------|---------|
| Container image, `linux/amd64` and `linux/arm64` | `ghcr.io/mattia33011/varco:<version>` | `ghcr.io/mattia33011/varco:0.1.0` |
| Helm chart, as an OCI package | `oci://ghcr.io/mattia33011/charts/varco`, version `<version>` | `helm install varco oci://ghcr.io/mattia33011/charts/varco --version 0.1.0` |
| Helm chart, in a Helm repository | `https://mattia33011.github.io/varcogateway`, branch `release` | `helm repo add varcogateway https://mattia33011.github.io/varcogateway`, then `helm install varco varcogateway/varco --version 0.1.0` |

The chart is pushed to `oci://ghcr.io/mattia33011/charts`, and Helm adds the name
of the chart (`varco`). It is not pushed next to the image, because the image
already is the package `ghcr.io/mattia33011/varco`. The decision about the
distribution fixes the registry and the version, not this path.

The Helm repository holds the same chart, the same bytes: the workflow pulls the
package it has just pushed to the registry and adds it to the branch `release`,
where `index.yaml` is written again from every package in it. Both ways of
installing give the same chart, and the image does not depend on the way.

There is no `latest` tag, for the image or the chart: a version is the only way
to name what is installed, and the chart pins the image by its `appVersion`.
No tag of a package moves, except when the run of a tag is repeated. A GitHub
Release is created with generated notes (and marked as a prerelease for
prerelease tags) so the panel can display patch notes. The workflow commits only
to the branch `release`, which holds the packages and the index of the Helm
repository and the built website (no code), and never to `main`.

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
   `ghcr.io/mattia33011/varco:<version>`, pushes it, and pulls its metadata back.
4. **Publish Helm repository** (`contents: write`, `packages: read`). Runs after
   the chart. Pulls the chart back from the registry, adds it to the branch
   `release` (created by the first release) and writes `index.yaml` again from
   all the packages, with `dev/release/repo-index.sh` (tested by `make lint-release`).
   The index is never merged with the old one, so repeating the run of a tag
   replaces the package and the digest together.
5. **Publish website** (`contents: write`), for a stable version only. Runs after the
   Helm repository. The branch `website` holds the site and `publish.sh`, which
   builds it with the documentation of the version just published and puts it on
   the branch `release`, beside the packages and the index. A change of the
   documentation in `main` therefore goes online with the next stable release.
6. **Publish GitHub Release** (`contents: write`). Runs after the Helm repository.
   Creates a GitHub Release for the tag with generated notes (marking prereleases
   with `--prerelease`). If a release for the tag already exists, it is left
   unchanged so hand-edited notes are never overwritten.
7. **Summary** (no permission). Writes the image and the chart by digest, and
   the two `helm install` commands, to the summary of the run.

Only the two jobs that push to the registry have `packages: write`, and only the
jobs of the Helm repository, the website, and the GitHub Release have
`contents: write`. Nothing sets the visibility of a package. Actions are pinned
by commit SHA, like in the other workflows.

## Switch on GitHub Pages (once)

The Helm repository is served by GitHub Pages from the branch `release`, which the
first release creates. Pages is set by hand, after that release:

1. The repository must be public (Pages on a private repository needs a paid plan).
2. **Settings**, **Pages**. Under **Build and deployment**, **Source**: *Deploy from a branch*.
3. **Branch**: `release`, folder `/ (root)`, then **Save**.
4. Wait for the first deployment (the **Actions** tab shows `pages build and deployment`), then:

   ```sh
   helm repo add varcogateway https://mattia33011.github.io/varcogateway
   helm search repo varcogateway --versions
   ```

   The address is `https://<owner in lowercase>.github.io/<repository>`. The page
   at that address shows the commands, and `index.yaml` lists the versions.

If the repository has a custom domain or is renamed, the address in `index.yaml` is
written again by the next release, from the name of the repository.

## List the chart on Artifact Hub (once)

[Artifact Hub](https://artifacthub.io) reads the Helm repository by itself: a release
needs no step for it. What it shows beside the README of the chart comes from
`deploy/chart/Chart.yaml` (icon, keywords, links, CRDs), so a change there appears
with the next release. To register the repository, once:

1. Sign in to Artifact Hub. **Control Panel**, **Repositories**, **Add**: kind *Helm charts*,
   name `varcogateway`, URL `https://mattia33011.github.io/varcogateway`.
2. Copy the **ID** from the card of the repository into `src/artifacthub-repo.yml` of the
   branch `website`, and push it. The file is served beside `index.yaml` and gives the
   badge *Verified publisher*. Artifact Hub looks at it when `index.yaml` changes, so
   the badge may appear only after the next release.

To check `Chart.yaml` as Artifact Hub reads it: `ah lint -k helm -p deploy/chart`.

## Cutting a release

1. Merge everything into `main` and wait for the CI of the merge commit to pass.
2. Run the cluster tests with every combination on `main`: both Gateways, 1 and 3 proxies, the oldest and the newest Kubernetes
   that both support, and the updates from the published versions, under load (`dev/cluster/update.sh`). It takes more than an hour.
   Look for the cause of a failure before anything else.

   ```sh
   gh workflow run cluster.yml --ref main -f combinations=all
   ```

   With a new version of a Gateway, look at what it supports first: the versions and where they are written are at the
   top of `.github/workflows/cluster.yml`. The versions to update from are the default of `update_from` there: add each
   one that you publish. `-f combinations=updates` runs the updates alone.
3. Tag that commit and push the tag:

   ```sh
   git switch main && git pull --ff-only
   git tag -a v0.1.0 -m "Varco 0.1.0"
   git push origin v0.1.0
   ```

4. Follow the run (`gh run watch`, or the Actions tab). If Verify fails because
   the CI had not finished, run the failed jobs again once it has.
5. Check the result, below.

### Check the result

- The summary of the run lists the image and the chart by digest.
- Under the repository, **Packages** shows `varco` and `charts/varco`, both
  **Public** (the README installs without a login), linked to the repository.
- The branch `release` has a new commit `Varco <version>` with `varco-<version>.tgz`
  and the new `index.yaml`. After Pages deployed it,
  `helm repo update varcogateway && helm search repo varcogateway --versions` lists the version.
- With a token with `read:packages`:

  ```sh
  echo "$TOKEN" | docker login ghcr.io -u <user> --password-stdin
  docker buildx imagetools inspect ghcr.io/mattia33011/varco:0.1.0   # two platforms
  docker run --rm ghcr.io/mattia33011/varco:0.1.0 -version           # varco 0.1.0
  echo "$TOKEN" | helm registry login ghcr.io -u <user> --password-stdin
  helm show chart oci://ghcr.io/mattia33011/charts/varco --version 0.1.0
  ```

### A bad release

Running the workflow again for the same tag builds and pushes the image again,
which replaces the image of that version. The chart is different: the bytes of a
package change at every run (the dates of the files). So when the version is
already in the registry with the same files, the job keeps it and uses its digest;
when the files differ, it stops: delete that chart version in the package settings,
then run the job again. Do not reuse a tag that anybody has pulled.

`failed to perform "Tag" on destination ... not found` in Publish chart is the
registry that does not find yet the package it has just taken. The job pushes the
same file again, up to five times; if it still fails, run the failed jobs again.

To undo a release that must not exist:

1. Delete the tag: `git push origin :refs/tags/v0.1.0` and `git tag -d v0.1.0`.
2. Delete the package versions in the GitHub page of each package
   (**Package settings**, then **Delete this version**), or with
   `gh api -X DELETE /user/packages/container/varco/versions/<id>` (and
   `container/charts%2Fvarco` for the chart) using a token with
   `delete:packages`. Anybody who already pulled it keeps it, so prefer a new
   patch version to deleting one that was installed.
3. Take the version out of the Helm repository: on the branch `release`, delete
   `varco-<version>.tgz`, write the index again with
   `helm repo index . --url https://mattia33011.github.io/varcogateway`, then push. Anybody who ran
   `helm repo update` before keeps the old index until they update again.
4. Fix, merge and tag the next version, not the same one, unless nobody pulled it.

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
- After the first run: that both packages are made **Public** and linked to the
  repository (**Packages** of the repository). If the link is missing, connect it.
- That `read:packages` is the only scope of the token given to clusters.
- That the CI is green on `main`, since Verify requires it.

The workflow could not be run here: a first real run is a test of its
publishing steps. If `v0.1.0` fails halfway, follow *A bad release* and tag again;
a prerelease tag such as `v0.1.0-rc.1` is a cheaper first try of the whole path
(it creates the same two packages under another version).
