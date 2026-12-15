# Copyright The releve Authors
# SPDX-License-Identifier: Apache-2.0
#
# The egress proxy: Smokescreen v1.0.1, built from the tag's commit with
# its vendored modules, run as user 65532 on distroless.

FROM golang:1.27.5-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS build
ADD https://github.com/stripe/smokescreen.git#b464c02dc079a541730affa3912dc1252618478f /src
WORKDIR /src
RUN CGO_ENABLED=0 go build -mod=vendor -trimpath -ldflags='-s -w' -o /out/smokescreen .

FROM gcr.io/distroless/static:nonroot@sha256:e2e927ec666bae08560abb3c55d0659eceabb657f56b6782ab500a9fc7f555e3
COPY --from=build /src/LICENSE.txt /usr/share/licenses/smokescreen/LICENSE.txt
COPY --from=build /out/smokescreen /usr/local/bin/smokescreen
USER 65532:65532
EXPOSE 3128
ENTRYPOINT ["/usr/local/bin/smokescreen"]
