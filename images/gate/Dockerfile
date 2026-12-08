# Copyright The releve Authors
# SPDX-License-Identifier: Apache-2.0
#
# The push gate: releve-gate and git, run as user 65532.

FROM golang:1.27.4-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build
WORKDIR /src
COPY go.mod ./
COPY cmd/ cmd/
COPY internal/ internal/
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/releve-gate ./cmd/releve-gate

FROM alpine:3.23@sha256:469c9ea410b9215eaee7976ba6c0639039b444be8e5d638f7abbada189971eb2
RUN apk add --no-cache git git-daemon \
 && mkdir -p /var/lib/releve-gate \
 && chown 65532:65532 /var/lib/releve-gate
COPY --from=build /out/releve-gate /usr/local/bin/releve-gate
ENV HOME=/var/lib/releve-gate
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/releve-gate"]
