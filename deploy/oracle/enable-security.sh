#!/usr/bin/env bash
# One-time in-place update of the water virtual host. Do not replace the
# existing station YAML, environment files, application or business data.
set -euo pipefail
umask 077
cd "$(dirname "$0")"
[[ $EUID == 0 && -f water.conf && ! -L water.conf ]]
site=/etc/nginx/conf.d/water.conf
dropdir=/etc/systemd/system/water-delivery.service.d
drop="$dropdir/50-water-security.conf"
exec 8>/run/water-delivery-install.lock
flock -n 8
[[ -f $site && ! -L $site && ! -L $dropdir && ! -L $drop ]]
if ! cmp -s water.conf "$site" && [[ "$(sha256sum "$site" | cut -d ' ' -f1)" != "d344c4308729b98ba1acea7fe5a8c1fb1be734ff874c90fcf9d19b8972fe7105" ]]; then
    echo 'The Nginx water site was customized. No changes were made.' >&2
    exit 1
fi
settings='[Service]
Environment=WATER_TRUST_LOCAL_PROXY=true
Environment=FIRST_USER_ADMIN=false'
if [[ -e $drop && "$(cat "$drop")" != "$settings" ]]; then
    echo 'The service override contains custom settings. No changes were made.' >&2
    exit 1
fi
nginx -t
systemctl is-active --quiet water-delivery.service
backup=$(mktemp -d /etc/water-delivery/before-security.XXXXXXXX)
install -m 0600 "$site" "$backup/water.conf"
if [[ -f $drop ]]; then install -m 0600 "$drop" "$backup/override"; fi
restore() {
    trap - ERR
    install -m 0644 "$backup/water.conf" "$site"
    if [[ -f $backup/override ]]; then install -m 0644 "$backup/override" "$drop"; else rm -f -- "$drop"; fi
    systemctl daemon-reload
    nginx -t && systemctl reload nginx
    echo 'Previous water configuration restored.' >&2
    exit 1
}
trap restore ERR
install -m 0644 -o root -g root water.conf "$site"
nginx -t
install -d -m 0755 -o root -g root "$dropdir"
printf '%s\n' "$settings" > "$drop"
chmod 0644 "$drop"
systemctl daemon-reload
systemctl reload nginx
systemctl is-active --quiet nginx
systemctl is-active --quiet water-delivery.service
trap - ERR
echo 'Water privacy logging, trusted proxy and edge limits enabled. API settings take effect at the next service restart.'
