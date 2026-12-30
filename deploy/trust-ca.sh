#!/bin/sh
# Adds the company's own certificates in deploy/ca (mounted at /ca) to the system's, while an image is built.
set -eu
fail() {
	echo "deploy/ca/$(basename "$file"): $1" >&2
	exit 1
}
for file in /ca/*; do
	[ -e "$file" ] || continue # the folder is empty
	! grep -q "PRIVATE KEY" "$file" || fail "holds a private key. Only certificates belong here."
	grep -q "BEGIN CERTIFICATE" "$file" || fail "not a certificate in PEM format. Convert it: openssl x509 -inform der -in <file> -out company.pem"
	# Written anew, so line endings and other text in the file don't matter.
	openssl crl2pkcs7 -nocrl -certfile "$file" | openssl pkcs7 -print_certs >/tmp/ca.crt
	grep -q "BEGIN CERTIFICATE" /tmp/ca.crt || fail "can't be read as a certificate."
	mv /tmp/ca.crt "/usr/local/share/ca-certificates/$(basename "$file").crt"
done
update-ca-certificates
