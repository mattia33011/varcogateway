# Copyright Mattia Iaria
# SPDX-License-Identifier: Apache-2.0

# Base images are pinned by version and digest. Keep the Node version in step
# with .nvmrc and the Go version with go.mod.

# Neither build stage depends on the target platform: both run natively.
FROM --platform=$BUILDPLATFORM node:24.23.0-bookworm-slim@sha256:f3690d9da7fcdea20facb2f14f08cbd0f6e442164d8b4bae44f11e850597b48f AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27.4-bookworm@sha256:ce59b41415e2524ae99926fe1f37ce48ba8c194dcbd2a56a65436cdcefa2bd34 AS build
ENV GOTOOLCHAIN=local
WORKDIR /src
COPY . .
COPY --from=web /src/web/dist/ web/dist/
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    GOOS="$TARGETOS" GOARCH="$TARGETARCH" make build-bin VERSION="$VERSION"

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY LICENSE NOTICE /licenses/
COPY --from=build /src/bin/varco /usr/local/bin/varco
# Numeric, so that Kubernetes can verify the user is not root.
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/varco"]
