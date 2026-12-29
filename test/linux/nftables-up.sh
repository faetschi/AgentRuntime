. /src/test/linux/lib.sh
check "the stack comes up with the nftables backend" stack up -d --wait
check "Docker uses nftables" sh -c 'docker info -f "{{.FirewallBackend.Driver}}" | grep -qi nftables && nft list tables | grep -q docker'
finish
