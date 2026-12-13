# thefactory: one image with the Go server, the React board, pinned agent
# CLIs and Playwright (Chromium only). Build from the repo root:
#   docker build -f deploy/Dockerfile -t thefactory .

ARG NODE_IMAGE=node:26.15.0-trixie-slim
ARG GO_IMAGE=golang:1.27.5-trixie

# ---- Go server
FROM ${GO_IMAGE} AS server
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/factory ./cmd/factory

# ---- React board
FROM ${NODE_IMAGE} AS web
RUN npm install -g corepack@0.37.0 && corepack enable
WORKDIR /web
COPY web/package.json web/pnpm-lock.yaml web/.pnpmfile.cjs ./
RUN corepack pnpm install --frozen-lockfile
COPY web ./
COPY api /api
RUN corepack pnpm build

# ---- runtime
FROM ${NODE_IMAGE}
ARG CLAUDE_CODE_VERSION=2.1.346
ARG CODEX_VERSION=0.163.0
ARG PLAYWRIGHT_VERSION=1.66.0
ENV DEBIAN_FRONTEND=noninteractive \
    DISABLE_AUTOUPDATER=1 \
    PLAYWRIGHT_BROWSERS_PATH=/ms-playwright \
    NODE_PATH=/usr/local/lib/node_modules \
    COREPACK_ENABLE_DOWNLOAD_PROMPT=0

RUN apt-get update && apt-get install -y --no-install-recommends \
      git openssh-client sudo tini ca-certificates curl procps less \
      iptables ipset iproute2 dnsutils jq aggregate \
      python3 make g++ \
    && rm -rf /var/lib/apt/lists/*

# Optional Docker CLI for factory.yaml `services` (needs the Docker socket,
# which is off by default): docker build --build-arg WITH_DOCKER_CLI=1 ...
ARG WITH_DOCKER_CLI=0
RUN if [ "$WITH_DOCKER_CLI" = "1" ]; then \
      install -m 0755 -d /etc/apt/keyrings \
      && curl -fsSL https://download.docker.com/linux/debian/gpg -o /etc/apt/keyrings/docker.asc \
      && echo "deb [signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/debian trixie stable" > /etc/apt/sources.list.d/docker.list \
      && apt-get update && apt-get install -y --no-install-recommends docker-ce-cli docker-compose-plugin \
      && rm -rf /var/lib/apt/lists/*; \
    fi

# Agent CLIs at fixed versions; auto-update is off (DISABLE_AUTOUPDATER).
# Upgrades ship as new factory releases after the adapter tests pass.
RUN npm install -g \
      @anthropic-ai/claude-code@${CLAUDE_CODE_VERSION} \
      @openai/codex@${CODEX_VERSION} \
      playwright@${PLAYWRIGHT_VERSION} \
      corepack@0.37.0 \
    && corepack enable \
    && npm cache clean --force
RUN mkdir -p /ms-playwright && npx -y playwright@${PLAYWRIGHT_VERSION} install --with-deps chromium

# Three users (SPEC.md › Security):
#   factory      runs the server; owns the database
#   agent        runs agent CLIs, CI, previews and git in worktrees (via sudo)
#   factory-git  runs gitd; the only user that can read the push key
RUN groupadd -g 1001 factory && useradd -m -u 1001 -g factory -s /bin/bash factory \
 && groupadd -g 1002 agent && useradd -m -u 1002 -g agent -s /bin/bash agent \
 && groupadd -g 1003 gitd && useradd -m -u 1003 -g gitd -s /bin/bash factory-git \
 && usermod -aG gitd factory \
 && printf '%s\n' \
      'Defaults:factory !requiretty, !use_pty, !lecture, env_reset' \
      'Defaults:factory secure_path="/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"' \
      'factory ALL=(agent) NOPASSWD: ALL' > /etc/sudoers.d/factory \
 && chmod 0440 /etc/sudoers.d/factory \
 && chown -R agent:agent /ms-playwright

# Git identity and trust for agent work. factory-git also trusts every
# repo, because git's local fetch drops -c config before running
# upload-pack in the source repo; gitd only ever fetches from them. safe.directory=* is scoped to the
# agent user, which only ever sees the factory's own clones.
RUN printf '[user]\n\tname = thefactory\n\temail = factory@localhost\n[safe]\n\tdirectory = *\n[init]\n\tdefaultBranch = main\n[advice]\n\tdetachedHead = false\n' > /home/agent/.gitconfig \
 && chown agent:agent /home/agent/.gitconfig \
 && mkdir -p /home/agent/.claude /home/agent/.codex && chown -R agent:agent /home/agent \
 && printf '[safe]\n\tdirectory = *\n[core]\n\thooksPath = /dev/null\n' > /home/factory-git/.gitconfig \
 && chown factory-git:gitd /home/factory-git/.gitconfig

COPY --from=server /out/factory /usr/local/bin/factory
COPY --from=web /web/dist /opt/factory/web
COPY factory-skills /opt/factory/factory-skills
COPY smoke /opt/factory/smoke
COPY deploy/entrypoint.sh /usr/local/bin/factory-entrypoint
COPY deploy/init-firewall.sh /usr/local/bin/factory-firewall
RUN chmod 0755 /usr/local/bin/factory-entrypoint /usr/local/bin/factory-firewall \
 && chmod -R a-w /opt/factory/factory-skills

ENV FACTORY_DATA=/data \
    FACTORY_WEB=/opt/factory/web \
    FACTORY_SKILLS=/opt/factory/factory-skills \
    FACTORY_SMOKE=/opt/factory/smoke/smoke.cjs \
    FACTORY_AGENT_USER=agent \
    FACTORY_AGENT_HOME=/home/agent \
    FACTORY_GITD_SOCKET=/run/factory/gitd.sock \
    FACTORY_GITD_DIR=/data/gitd \
    FACTORY_LISTEN=0.0.0.0:7777

VOLUME ["/data", "/home/agent"]
EXPOSE 7777
HEALTHCHECK --interval=30s --timeout=5s CMD curl -fsS -H 'Host: localhost' http://127.0.0.1:7777/api/health || exit 1
ENTRYPOINT ["/usr/bin/tini", "-g", "--", "/usr/local/bin/factory-entrypoint"]
