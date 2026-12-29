# The repository's integration or end-to-end test, built and run on this server.
. /src/test/linux/lib.sh
kind=$1
go=golang:1.27-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e
pkg=./internal/manager/
[ "$kind" = e2e ] && pkg=./test/e2e
check "build $kind tests" docker run --rm -v /src:/src -v ar-gomod:/go/pkg/mod -w /src -e CGO_ENABLED=0 $go \
	go test -tags "$kind" -c -o "/src/$kind.test" "$pkg"
cd "/src/$pkg"
"/src/$kind.test" -test.v -test.count=1 -test.timeout 40m 2>&1 | tee "/root/$kind.log" | grep -E -v '^\s*(#[0-9]+|Container|Network|Volume|Image)' | tail -80
check "$kind tests" grep -qx PASS "/root/$kind.log"
finish
