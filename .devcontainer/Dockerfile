FROM mcr.microsoft.com/devcontainers/base:bookworm

RUN apt-get update && apt-get install -y --no-install-recommends \
      jq postgresql-client tmux less \
      iptables ipset iproute2 dnsutils aggregate \
    && rm -rf /var/lib/apt/lists/*

# Claude Code config lives on a named volume; make sure the mount point belongs to the user.
RUN mkdir -p /home/vscode/.claude && chown -R vscode:vscode /home/vscode/.claude

# Optional egress firewall (see SETUP-OVERNIGHT.md). The base image gives vscode passwordless sudo
# for everything; replace that with sudo for the firewall script only, so an unattended agent
# can't become root.
COPY init-firewall.sh /usr/local/bin/init-firewall.sh
RUN chmod 0755 /usr/local/bin/init-firewall.sh \
    && grep -rl '^vscode' /etc/sudoers.d | xargs -r rm -f \
    && echo 'vscode ALL=(root) NOPASSWD: /usr/local/bin/init-firewall.sh' > /etc/sudoers.d/vscode-firewall \
    && chmod 0440 /etc/sudoers.d/vscode-firewall
