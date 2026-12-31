#!/bin/sh
# Starts Bifrost. Its first start needs a price list, and its only source would be getbifrost.ai, which many company
# networks can't reach. So the list in prices.json goes into its database first: at the first start, and again when
# that file has changed. After that Bifrost renews the prices from the site, and keeps what it has if that fails.
set -eu

# Refuses to start without real secrets; there are no defaults.
if [ ${#BIFROST_ADMIN_PASSWORD} -lt 16 ] || [ ${#BIFROST_ENCRYPTION_KEY} -lt 32 ]; then
	echo "set AGENTRUNTIME_GATEWAY_PASSWORD (16+ characters) and AGENTRUNTIME_GATEWAY_KEY (32+) in .env"
	exit 1
fi

if ! cmp -s /gateway/prices.json /app/data/prices.json; then
	echo "loading the prices from deploy/gateway/prices.json"
	# On another port and only for itself, so that nobody's request is cut off when it stops.
	APP_HOST=127.0.0.1 APP_PORT=8081 PRICES_URL=file:///gateway/prices.json PARAMETERS_URL=file:///gateway/prices.json \
		/app/docker-entrypoint.sh /app/main &
	pid=$!
	trap 'kill $pid; exit 1' TERM INT
	until wget -qO /dev/null http://127.0.0.1:8081/health 2>/dev/null; do
		kill -0 $pid 2>/dev/null || { echo "Bifrost did not start"; exit 1; }
		sleep 1
	done
	# With older prices in the database it loads the file in the background. This waits until it is done.
	auth=$(printf %s "$BIFROST_ADMIN_USERNAME:$BIFROST_ADMIN_PASSWORD" | base64 -w0)
	if wget -qO /dev/null --header "Authorization: Basic $auth" --post-data '' http://127.0.0.1:8081/api/pricing/force-sync; then
		cp /gateway/prices.json /app/data/prices.json || echo "could not write /app/data/prices.json, going on with the prices in the database and loading them again at the next start"
	else
		echo "could not load the prices from deploy/gateway/prices.json, going on with those in the database"
	fi
	kill $pid
	wait $pid || true
	trap - TERM INT
fi

exec /app/docker-entrypoint.sh /app/main
