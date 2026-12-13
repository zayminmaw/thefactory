#!/usr/bin/env bash
# Optional egress firewall (FACTORY_FIREWALL=1). Same approach as Claude
# Code's reference dev container: default-deny outbound, then allow DNS, SSH,
# the host network, GitHub's published ranges and a list of domains resolved
# at start. Needs the NET_ADMIN and NET_RAW capabilities.
# Extra domains: FACTORY_FIREWALL_ALLOW="example.com other.example".
set -euo pipefail
IFS=$'\n\t'

domains=(
  api.anthropic.com claude.ai platform.claude.com console.anthropic.com statsig.anthropic.com sentry.io
  api.openai.com chatgpt.com auth.openai.com
  registry.npmjs.org registry.yarnpkg.com
  pypi.org files.pythonhosted.org
  proxy.golang.org sum.golang.org storage.googleapis.com
  crates.io index.crates.io static.crates.io
  playwright.azureedge.net cdn.playwright.dev playwright-akamai.azureedge.net
)
read -r -a extra <<< "${FACTORY_FIREWALL_ALLOW:-}" || true
domains+=("${extra[@]}")

iptables -F; iptables -X
iptables -t nat -F; iptables -t nat -X
iptables -t mangle -F; iptables -t mangle -X
ipset destroy factory-allowed 2>/dev/null || true
ipset create factory-allowed hash:net

iptables -A OUTPUT -p udp --dport 53 -j ACCEPT
iptables -A INPUT -p udp --sport 53 -j ACCEPT
iptables -A OUTPUT -p tcp --dport 53 -j ACCEPT
iptables -A OUTPUT -p tcp --dport 22 -j ACCEPT
iptables -A INPUT -p tcp --sport 22 -m state --state ESTABLISHED -j ACCEPT
iptables -A INPUT -i lo -j ACCEPT
iptables -A OUTPUT -o lo -j ACCEPT

meta=$(curl -fsS --connect-timeout 10 https://api.github.com/meta)
while read -r cidr; do
  [[ "$cidr" =~ ^[0-9]{1,3}(\.[0-9]{1,3}){3}/[0-9]{1,2}$ ]] || continue
  ipset add factory-allowed "$cidr" -exist
done < <(echo "$meta" | jq -r '(.web + .api + .git + .packages)[]' | aggregate -q)

for d in "${domains[@]}"; do
  [[ -z "$d" ]] && continue
  ips=$(dig +short A "$d" | grep -E '^[0-9]{1,3}(\.[0-9]{1,3}){3}$' || true)
  if [[ -z "$ips" ]]; then
    echo "firewall: warning: could not resolve $d" >&2
    continue
  fi
  while read -r ip; do ipset add factory-allowed "$ip" -exist; done <<< "$ips"
done

host_ip=$(ip route | awk '/default/ {print $3; exit}')
if [[ -n "$host_ip" ]]; then
  host_net=$(echo "$host_ip" | sed 's/\.[0-9]*$/.0\/24/')
  iptables -A INPUT -s "$host_net" -j ACCEPT
  iptables -A OUTPUT -d "$host_net" -j ACCEPT
fi

iptables -P INPUT DROP
iptables -P FORWARD DROP
iptables -P OUTPUT DROP
iptables -A INPUT -m state --state ESTABLISHED,RELATED -j ACCEPT
iptables -A OUTPUT -m state --state ESTABLISHED,RELATED -j ACCEPT
iptables -A OUTPUT -m set --match-set factory-allowed dst -j ACCEPT
iptables -A OUTPUT -j REJECT --reject-with icmp-admin-prohibited

if curl -fsS --connect-timeout 5 https://example.com >/dev/null 2>&1; then
  echo "firewall: verification failed: example.com is reachable" >&2
  exit 1
fi
echo "firewall: outbound traffic limited to the allowlist"
