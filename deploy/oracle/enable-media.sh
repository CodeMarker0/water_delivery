#!/usr/bin/env bash
# One-time upgrade for a station installed with the v0.2 Oracle profile.
# Run as root from the directory with the reviewed water.conf and service file.
set -euo pipefail
[[ $EUID -eq 0 ]] || { echo 'Run with sudo bash enable-media.sh' >&2; exit 1; }
cd -- "$(dirname -- "$0")"
site=/etc/nginx/conf.d/water.conf
unit=/etc/systemd/system/water-delivery.service
media=/srv/water-delivery/media
backup=/etc/water-delivery/before-media
exec 8>/run/water-delivery-install.lock
flock -n 8
check_original() {
    if ! cmp -s "$1" "$2" && [[ $(sha256sum "$1" | cut -d ' ' -f 1) != "$3" ]]; then
        echo "Local customizations detected in $1. Merge manually." >&2
        exit 1
    fi
}
check_original "$site" water.conf 7243bf4b41e9f9ef4f83c181816ed3f0174eab89c88c593e8bc6b1e26a6823fb
check_original "$unit" water-delivery.service fa166bc55819cc867770bdcf56a68e931a67a50a72db90fd4d2223f85702ecd4
[[ ! -L $media && ! -L $media/products && ! -L $backup ]]
install -d -m 0755 -o root -g root "$media"
install -d -m 0755 -o water-delivery -g water-delivery "$media/products"
install -d -m 0700 "$backup"
[[ -f $backup/water.conf ]] || install -m 0644 "$site" "$backup/water.conf"
[[ -f $backup/water-delivery.service ]] || install -m 0644 "$unit" "$backup/water-delivery.service"
restore() {
    trap - ERR
    install -m 0644 "$backup/water.conf" "$site"
    install -m 0644 "$backup/water-delivery.service" "$unit"
    systemctl daemon-reload
    nginx -t && systemctl reload nginx
    echo 'Previous configuration restored.' >&2
    exit 1
}
trap restore ERR
install -m 0644 water.conf "$site"
install -m 0644 water-delivery.service "$unit"
nginx -t
systemd-analyze verify "$unit"
systemctl daemon-reload
systemctl reload nginx
systemctl is-active --quiet water-delivery.service
trap - ERR
echo 'Image directory and Nginx ready. The next normal deployment activates the new service settings.'
