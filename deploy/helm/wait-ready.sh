#!/usr/bin/env bash
# Waits until the API server of a new cluster is stable: ready, with the schemas
# that "kubectl apply" needs, 5 times in a row. k3d returns before that on a busy
# machine, and the server may still refuse requests for a moment.
#
# Uses KUBECONFIG, like kubectl.
set -euo pipefail

row=0
for _ in $(seq 120); do
	if kubectl get --raw /readyz --request-timeout=5s >/dev/null 2>&1 &&
		kubectl get --raw /openapi/v2 --request-timeout=5s >/dev/null 2>&1; then
		row=$((row + 1))
		[ "$row" -lt 5 ] || exit 0
	else
		row=0
	fi
	sleep 1
done
echo "FAIL: the API server was not stable in time" >&2
exit 1
