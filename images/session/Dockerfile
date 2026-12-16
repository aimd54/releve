# Copyright The releve Authors
# SPDX-License-Identifier: Apache-2.0
#
# The session image: a base with git, tmux, mise, gellee and
# session-init, and one target per agent. linux/amd64 only.

FROM golang:1.27.5-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS build
WORKDIR /src
COPY go.mod ./
COPY cmd/ cmd/
COPY internal/ internal/
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/session-init ./cmd/session-init
# session-init for its bats suite, which also accepts a file: gate.
RUN CGO_ENABLED=0 go build -tags testgate -trimpath -ldflags='-s -w' -o /out/session-init-test ./cmd/session-init

# The end to end test's stub agent and netprobe; only the e2e target
# uses them.
FROM golang:1.27.5-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS stub-agent
WORKDIR /src
COPY go.mod ./
COPY tests/e2e/stubagent/ tests/e2e/stubagent/
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/opencode ./tests/e2e/stubagent
COPY tests/e2e/netprobe/ tests/e2e/netprobe/
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/netprobe ./tests/e2e/netprobe

# gellee v0.4.0, by commit; its binary embeds the dashboard's build.
FROM node:26.14.0-bookworm-slim@sha256:c54438ba7af5c051f986abcbd084d07111a0c442343f3c27941806a4dddcb57c AS gellee-web
ADD https://github.com/aimd54/gellee.git#2e34e30756c5c8945916494e55b8679597ad5c72 /src
WORKDIR /src/web
RUN npm ci && npm run build

FROM golang:1.27.5-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS gellee
COPY --from=gellee-web /src /src
WORKDIR /src
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/gellee ./cmd/gellee

FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0 AS agents
ADD --checksum=sha256:707ad7e061a871d06bb8bc6ef2d0b8ea9b75402b106bfc31fae0b3e0806740e9 \
  https://registry.npmjs.org/@anthropic-ai/claude-code-linux-x64/-/claude-code-linux-x64-2.1.337.tgz /tmp/claude.tgz
ADD --checksum=sha256:51a439e5522d4dd05c2ac8e97cf3cfddeffdc3d4116f644acb901741d940fdff \
  https://github.com/anomalyco/opencode/releases/download/v2.4.5/opencode-linux-x64.tar.gz /tmp/opencode.tgz
RUN mkdir -p /out \
 && tar -xzf /tmp/claude.tgz -C /out --strip-components=1 package/claude \
 && tar -xzf /tmp/opencode.tgz -C /out opencode

FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0 AS base
RUN apt-get update \
 && apt-get install -y --no-install-recommends bsdextrautils ca-certificates git jq tini tmux \
 && rm -rf /var/lib/apt/lists/* \
 && mkdir -p /usr/share/licenses/mise /usr/share/licenses/opencode \
 && useradd --uid 1000 --user-group --create-home --home-dir /home/session --shell /bin/bash session
ADD --chmod=0755 --checksum=sha256:144e9d71401f86e975375a1b466e8ee419f2e0c3f7a5d5d217e436545e1cc624 \
  https://github.com/jdx/mise/releases/download/v2026.12.5/mise-v2026.12.5-linux-x64 /usr/local/bin/mise
COPY --from=gellee-web /src/bin/ /opt/gellee/bin/
COPY --from=gellee-web /src/lib/ /opt/gellee/lib/
COPY --from=gellee-web /src/skills/ /opt/gellee/skills/
COPY --from=gellee-web /src/opencode/gellee-status.ts /opt/gellee/opencode/gellee-status.ts
COPY --from=gellee /out/gellee /opt/gellee/bin/gellee
COPY --from=build /out/session-init /usr/local/bin/session-init
COPY LICENSE NOTICE /usr/share/licenses/releve/
COPY --from=gellee-web /src/LICENSE /src/NOTICE /usr/share/licenses/gellee/
ADD --chmod=0644 --checksum=sha256:4d22d6f9222adef0a45ef895bfdd6f71d6394b1784b1001a4bebb4298b8ddc69 \
  https://raw.githubusercontent.com/jdx/mise/v2026.12.5/LICENSE /usr/share/licenses/mise/LICENSE
ENV HOME=/home/session \
    LANG=C.UTF-8 \
    PATH=/opt/gellee/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
    RELEVE_GELLEE_DIR=/opt/gellee
USER 1000:1000
WORKDIR /home/session
ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/session-init"]

# Claude Code's licence grants no redistribution: this target is built by
# each installation and never published.
FROM base AS claude-code
COPY --from=agents /out/claude /usr/local/bin/claude
# session-init sets these for the agent; the image carries them for
# commands run under kubectl exec, such as the login and the logout.
ENV DISABLE_UPDATES=1 DISABLE_INSTALLATION_CHECKS=1 \
    DISABLE_TELEMETRY=1 DISABLE_ERROR_REPORTING=1 DISABLE_AUTOUPDATER=1 \
    ENABLE_CLAUDEAI_MCP_SERVERS=false

FROM base AS opencode
COPY --from=agents /out/opencode /usr/local/bin/opencode
ADD --chmod=0644 --checksum=sha256:625f0f619133f89bbbb2abe37369613dfa1885eba1e50d02170deb62bb42cb6b \
  https://raw.githubusercontent.com/anomalyco/opencode/v2.4.5/LICENSE /usr/share/licenses/opencode/LICENSE

# The end to end test's session image: opencode's, with the stub agent
# in opencode's place and netprobe; never published.
FROM opencode AS e2e
COPY --from=stub-agent /out/opencode /usr/local/bin/opencode
COPY --from=stub-agent /out/netprobe /usr/local/bin/netprobe

# session-init's tests, run by make test-session-init; never published.
FROM base AS test
USER 0:0
# bats needs ps or pkill to enforce BATS_TEST_TIMEOUT.
RUN apt-get update \
 && apt-get install -y --no-install-recommends procps \
 && rm -rf /var/lib/apt/lists/*
ADD https://github.com/bats-core/bats-core.git#eb7f42f8d608ac693d7a4b67474f6714ea68cfc5 /opt/bats-core
RUN /opt/bats-core/install.sh /usr/local
COPY --from=build /out/session-init-test /usr/local/bin/session-init
COPY tests/session-init/ /tests/session-init/
USER 1000:1000
ENV BATS_TEST_TIMEOUT=120
ENTRYPOINT ["bats"]
CMD ["--timing", "/tests/session-init"]
