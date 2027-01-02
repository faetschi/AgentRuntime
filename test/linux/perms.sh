# Ownership and permissions on a native engine, where volumes are plain folders of the server.
. /src/test/linux/lib.sh
vol() { docker volume inspect -f '{{.Mountpoint}}' "$1"; }
echo "      docker.sock: $(stat -c '%U:%G %a' /var/run/docker.sock), in the manager: $(docker exec agentruntime-manager stat -c '%u:%g %a' /var/run/docker.sock)"
echo "      manager: $(docker exec agentruntime-manager sh -c "id -u; grep -E '^(CapEff|NoNewPrivs)' /proc/1/status" | tr '\n' ' ')"
for v in agentruntime_data agentruntime-backups "$(volumes_of it)" agentruntime_caddy-data; do
	echo "      $v: $(stat -c '%u:%g %a' "$(vol $v)")"
done
ls -ln "$(vol agentruntime_data)" "$(vol agentruntime-backups)" | sed 's/^/      /'
file=$(ls "$(vol agentruntime-backups)" | grep 'tar.gz$' | head -1)

adduser -D -H nobody2 2>/dev/null
refute "another user of the server reading the database" su nobody2 -s /bin/sh -c "cat '$(vol agentruntime_data)/agentruntime.db'"
refute "another user of the server reading a backup" su nobody2 -s /bin/sh -c "cat '$(vol agentruntime-backups)/$file'"
refute "another user of the server using Docker" su nobody2 -s /bin/sh -c "docker ps"

# run.sh gives these files odd ACLs before the build
check "the image's own files: readable for the instance's user, writable for root only" docker run --rm --entrypoint sh agentruntime-instance:dev -c '
	set -- /usr/local/bin/agentruntime-start /etc/pi /opt/agentruntime /opt/pi-roam/package.json /opt/pi-roam/package-lock.json
	bad=$(find "$@" ! -type l "(" ! -user root -o -perm /022 -o ! -readable ")") && [ -z "$bad" ] && [ -x "$1" ] && ! ls -ldR "$@" | grep "^[^ ]*+ " ||
		{ echo "$bad"; exit 1; }'

# the guide's command to copy a backup out
mkdir -p /root/out
check "guide: copy a backup out" docker run --rm -v agentruntime-backups:/b -v /root/out:/out alpine cp "/b/$file" /out/
echo "      the copy: $(stat -c '%U:%G %a' "/root/out/$file")"
rm -rf /root/out
check "caddy: copy the root certificate out" stack cp caddy:/data/caddy/pki/authorities/local/root.crt /root/root.crt
check "the certificate is accepted" curl -sf --cacert /root/root.crt --resolve "$DOMAIN:443:127.0.0.1" -o /dev/null "https://$DOMAIN/"
finish
