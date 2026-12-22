#!/usr/bin/env bash
set -euo pipefail

# Create config directory if it doesn't exist
mkdir -p /etc/zvolta

# Copy example config if no config exists yet
if [ ! -f /etc/zvolta/zvolta.toml ]; then
    cp /etc/zvolta/zvolta.toml.example /etc/zvolta/zvolta.toml
    echo "Installed default config at /etc/zvolta/zvolta.toml"
fi

# Reload systemd to pick up the unit file
if command -v systemctl &>/dev/null; then
    systemctl daemon-reload

    # On upgrade, restart a running daemon whose binary is no longer the
    # installed one. /proc/PID/exe still reads the old binary after it is replaced.
    pid="$(systemctl show -p MainPID --value zvolta)"
    if [ "${pid:-0}" -gt 0 ]; then
        running="$(sha256sum < "/proc/${pid}/exe")"
        installed="$(sha256sum < /usr/local/bin/zvolta)"
        if [ "$running" != "$installed" ]; then
            systemctl restart zvolta
            echo "Restarted zvolta with the new version."
        fi
    else
        echo "Run 'systemctl enable --now zvolta' to start the daemon."
    fi
fi
