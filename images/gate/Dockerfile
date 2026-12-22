# Copyright The releve Authors
# SPDX-License-Identifier: Apache-2.0
#
# The push gate: releve-gate and git, run as user 65532 under tini,
# which reaps the processes git leaves behind.

FROM golang:1.27.5-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS build
WORKDIR /src
COPY go.mod ./
COPY cmd/ cmd/
COPY internal/ internal/
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/releve-gate ./cmd/releve-gate

FROM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc
RUN apk add --no-cache git git-daemon tini \
 && mkdir -p /var/lib/releve-gate \
 && chown 65532:65532 /var/lib/releve-gate
COPY --from=build /out/releve-gate /usr/local/bin/releve-gate
COPY LICENSE NOTICE /usr/share/licenses/releve/
ENV HOME=/var/lib/releve-gate
USER 65532:65532
ENTRYPOINT ["/sbin/tini", "--", "/usr/local/bin/releve-gate"]
