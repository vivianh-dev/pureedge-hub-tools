#!/bin/sh
set -eu

if [ "$(id -u)" -ne 0 ]; then
    echo 'Run this installer as root on the Pi.' >&2
    exit 1
fi
binary=${1:?Usage: install-uwgb-dmx-wiz.sh /path/to/uwgb-dmx-wiz}
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
"$binary" -version
test -f "$script_dir/uwgb-dmx-wiz.service"
install -m 755 "$binary" /usr/local/bin/uwgb-dmx-wiz
install -m 644 "$script_dir/uwgb-dmx-wiz.service" /etc/systemd/system/uwgb-dmx-wiz.service
systemctl daemon-reload
systemctl disable --now zpds.service
systemctl mask zpds.service
systemctl enable uwgb-dmx-wiz.service
systemctl restart uwgb-dmx-wiz.service
systemctl is-active --quiet uwgb-dmx-wiz.service
