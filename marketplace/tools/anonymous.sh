#!/usr/bin/env bash
# Checks that packages of ghcr.io can be downloaded without an account:
#
#   anonymous.sh tym83/yanetes/site:v0.1.0 ...
set -euo pipefail

failed=0
for ref in "$@"; do
	name=${ref%:*} tag=${ref##*:}
	token=$(curl -fsS "https://ghcr.io/token?scope=repository:$name:pull&service=ghcr.io" 2>/dev/null | jq -r .token) || token=
	if curl -fsS -o /dev/null -H "Authorization: Bearer $token" \
		-H 'Accept: application/vnd.oci.image.index.v1+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json' \
		"https://ghcr.io/v2/$name/manifests/$tag"; then
		echo "ok   $ref"
	else
		echo "FAIL $ref is not public, or does not exist"
		failed=1
	fi
done
[ "$failed" = 0 ] || echo "make the packages public in their settings on GitHub, then run this job again"
exit "$failed"
