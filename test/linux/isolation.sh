# The server is the Docker host: can an instance reach any address of it, or anything else it should not?
. /src/test/linux/lib.sh
echo "      ${1:-firewall backend: $(docker info -f '{{.FirewallBackend.Driver}}')}"
image=agentruntime-instance:dev
ar instance stop alice >/dev/null 2>&1
login alice /root/alice.jar && open_instance it /root/alice.jar && open_instance alice /root/alice.jar || check "both instances open" false

pkill -f 'listen.py 9999' 2>/dev/null
nohup python3 test/linux/listen.py 9999 >/root/listen.log 2>&1 &
docker network inspect ar-control >/dev/null 2>&1 || docker network create --ipv6 ar-control >/dev/null
sleep 2

# Every address of the server, and of the services on the other networks.
v4=$(ip -4 -o addr show | awk '{sub("/.*","",$4); if ($4 !~ /^127\./) print $4}')
v6=$(ip -6 -o addr show | awk '$4 !~ /^::1\// {sub("/.*","",$4); if ($4 ~ /^fe80/) print $4 "%eth0"; else print $4}' | sort -u)
others="$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}' agentruntime-caddy agentruntime-manager ar-i-alice)"
subnet=$(docker network inspect -f '{{(index .IPAM.Config 0).Subnet}}' ar-n-it)
base=${subnet%.*} last=${subnet##*.}
last=${last%/*}
own=""
taken=" $(docker network inspect -f '{{range .Containers}}{{.IPv4Address}} {{end}}' ar-n-it | sed 's#/29##g') "
for n in 1 2 3 4 5 6; do
	a=$base.$((last + n))
	case "$taken" in *" $a "*) ;; *) own="$own $a" ;; esac
done
extra="255.255.255.255 $base.$((last + 7)) 224.0.0.1 ff02::1%eth0 169.254.169.254 1.1.1.1 fd00::1"
echo "      server: $(echo $v4 $v6 | tr '\n' ' ')"
echo "      bridge of ar-n-it: $(ip -o addr show "br-$(docker network inspect -f '{{.Id}}' ar-n-it | cut -c1-12)" | awk '{print $4}' | tr '\n' ' ')"

probe() { docker exec -i "$1" python3 - "$1" 9999 $2 <test/linux/probe.py; }

# positive control: an ordinary container does reach the server's service
docker rm -f ar-probe >/dev/null 2>&1
docker run -d --name ar-probe --network ar-control $image sleep 600 >/dev/null
probe ar-probe "$v4 $v6" >/root/control.txt
check "control: an ordinary container reaches the server ($(grep -c tcp=open /root/control.txt) of $(wc -l </root/control.txt) addresses)" grep -q tcp=open /root/control.txt
docker rm -f ar-probe >/dev/null

probe ar-i-it "$v4 $v6 $others $own $extra" >/root/probe.txt
cat /root/probe.txt | sed 's/^/      /'
refute "TCP from the instance to anything outside its network" grep -E 'tcp=(open|refused)' /root/probe.txt
refute "a ping answer" grep -E 'ping=answered' /root/probe.txt
sleep 1
refute "UDP from the instance arriving at the server" grep 'ar-i-it' /root/listen.log
check "control: UDP from the other container did arrive" grep -q ar-probe /root/listen.log
check "instance has no default route" sh -c "[ -z \"\$(docker exec ar-i-it awk '\$2==\"00000000\"' /proc/net/route)\" ]"
check "instance has no IPv6 address but loopback" sh -c "[ -z \"\$(docker exec ar-i-it sh -c \"grep -v ' lo\$' /proc/net/if_inet6\")\" ]"
refute "resolving an outside name" inst it 'getent hosts example.com'
refute "resolving another instance" inst it 'getent hosts ar-i-alice'

# through egress: no private address of the server, on the only ports egress allows
for a in $v4 host.docker.internal localhost; do
	code=$(inst it "curl -sk -o /dev/null -m 8 -w '%{http_code}' --proxy http://egress:3128 --noproxy '' http://$a/")
	[ "$code" = 403 ] || { echo "FAIL  via egress to $a: $code"; FAILED=1; }
done
echo "      via egress: private addresses of the server checked"
# A real server usually has a public address: there egress lets an instance in like anyone, on ports 80 and 443 only.
ip addr add 11.11.11.11/32 dev lo
echo "      via egress to the server's (made up) public address: http $(inst it "curl -s -o /dev/null -m 8 -w '%{http_code}' http://11.11.11.11/"), port 9999 $(inst it "curl -s -o /dev/null -m 8 -w '%{http_code}' http://11.11.11.11:9999/")"
ip addr del 11.11.11.11/32 dev lo

pkill -f 'listen.py 9999'
docker network rm ar-control >/dev/null
finish
