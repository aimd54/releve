# Copyright The releve Authors
# SPDX-License-Identifier: Apache-2.0
#
# The push gate: releve-gate and git, run as user 65532 under tini,
# which reaps the processes git leaves behind.

FROM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
WORKDIR /src
COPY go.mod ./
COPY cmd/ cmd/
COPY internal/ internal/
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/releve-gate ./cmd/releve-gate

FROM alpine:3.25@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e
RUN apk add --no-cache git git-daemon tini \
 && mkdir -p /var/lib/releve-gate \
 && chown 65532:65532 /var/lib/releve-gate
COPY --from=build /out/releve-gate /usr/local/bin/releve-gate
COPY LICENSE NOTICE /usr/share/licenses/releve/
ENV HOME=/var/lib/releve-gate
USER 65532:65532
ENTRYPOINT ["/sbin/tini", "--", "/usr/local/bin/releve-gate"]
