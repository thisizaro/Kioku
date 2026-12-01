#!/bin/bash
# Optional egress firewall for unattended runs. Allows only DNS, the Docker network (the "db"
# service), GitHub, Anthropic, and the npm and Go module registries; rejects everything else.
# Adapted from the reference dev container in github.com/anthropics/claude-code (.devcontainer/).
# Run with: sudo /usr/local/bin/init-firewall.sh      (rules last until the container restarts)
# Caveat: domains are resolved to IPs once, when this runs. Google-hosted endpoints rotate IPs,
# so Go module downloads can start failing hours later. Pre-fetch modules first (go mod download).
set -euo pipefail
IFS=$'\n\t'

DOCKER_DNS_RULES=$(iptables-save -t nat | grep "127\.0\.0\.11" || true)

iptables -F; iptables -X
iptables -t nat -F; iptables -t nat -X
iptables -t mangle -F; iptables -t mangle -X
ipset destroy allowed-domains 2>/dev/null || true

if [ -n "$DOCKER_DNS_RULES" ]; then
  iptables -t nat -N DOCKER_OUTPUT 2>/dev/null || true
  iptables -t nat -N DOCKER_POSTROUTING 2>/dev/null || true
  echo "$DOCKER_DNS_RULES" | xargs -L 1 iptables -t nat
fi

iptables -A OUTPUT -p udp --dport 53 -j ACCEPT
iptables -A INPUT -p udp --sport 53 -j ACCEPT
iptables -A INPUT -i lo -j ACCEPT
iptables -A OUTPUT -o lo -j ACCEPT

ipset create allowed-domains hash:net

echo "firewall: adding GitHub ranges"
gh_ranges=$(curl -s --max-time 10 https://api.github.com/meta)
echo "$gh_ranges" | jq -e '.web and .api and .git' >/dev/null || { echo "firewall: could not fetch GitHub ranges" >&2; exit 1; }
while read -r cidr; do
  [[ "$cidr" =~ ^[0-9]{1,3}(\.[0-9]{1,3}){3}/[0-9]{1,2}$ ]] && ipset add allowed-domains "$cidr" -exist
done < <(echo "$gh_ranges" | jq -r '(.web + .api + .git)[]' | aggregate -q)

for domain in \
  api.anthropic.com claude.ai platform.claude.com console.anthropic.com statsig.anthropic.com \
  statsig.com sentry.io \
  registry.npmjs.org \
  proxy.golang.org sum.golang.org storage.googleapis.com \
  objects.githubusercontent.com raw.githubusercontent.com codeload.github.com; do
  ips=$(dig +noall +answer A "$domain" | awk '$4 == "A" {print $5}')
  if [ -z "$ips" ]; then
    echo "firewall: warning: could not resolve $domain (skipped)" >&2
    continue
  fi
  while read -r ip; do
    [[ "$ip" =~ ^[0-9]{1,3}(\.[0-9]{1,3}){3}$ ]] && ipset add allowed-domains "$ip" -exist
  done <<< "$ips"
done

HOST_IP=$(ip route | awk '/default/ {print $3; exit}')
[ -n "$HOST_IP" ] || { echo "firewall: no default route" >&2; exit 1; }
DOCKER_NET=$(ip -o -f inet addr show eth0 | awk '{print $4}')   # this container's network, includes "db"
iptables -A INPUT -s "$DOCKER_NET" -j ACCEPT
iptables -A OUTPUT -d "$DOCKER_NET" -j ACCEPT

iptables -P INPUT DROP
iptables -P FORWARD DROP
iptables -P OUTPUT DROP
iptables -A INPUT -m state --state ESTABLISHED,RELATED -j ACCEPT
iptables -A OUTPUT -m state --state ESTABLISHED,RELATED -j ACCEPT
iptables -A OUTPUT -m set --match-set allowed-domains dst -j ACCEPT
iptables -A OUTPUT -j REJECT --reject-with icmp-admin-prohibited

if curl --connect-timeout 5 -s https://example.com >/dev/null 2>&1; then
  echo "firewall: verification FAILED (example.com reachable)" >&2; exit 1
fi
curl --connect-timeout 5 -s https://api.github.com/zen >/dev/null || { echo "firewall: GitHub not reachable" >&2; exit 1; }
echo "firewall: active (example.com blocked, GitHub reachable)"
