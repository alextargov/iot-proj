#!/usr/bin/env bash

set -Eeuo pipefail
trap 'printf "Installation failed at line %s.\n" "$LINENO" >&2' ERR

CLUSTER_CREATION_STARTED=false
INSTALLATION_COMPLETE=false

function finishInstallation() {
  local status="$1"
  local child
  # Only the main installer may delete its cluster, never an inherited subshell.
  if [[ "${BASH_SUBSHELL}" != 0 ]]; then
    return
  fi
  trap - EXIT ERR
  trap '' INT TERM HUP
  set +e
  if [[ "${status}" == 130 || "${status}" == 143 || "${status}" == 129 ]]; then
    echo "Installation cancelled; stopping active installation commands..." >&2
    # Each installation step runs in its own process group. Stop its descendants
    # (including the database installer's Helm command) before deleting anything.
    for child in $(jobs -p); do
      kill -TERM -- "-${child}" 2>/dev/null
      kill -CONT -- "-${child}" 2>/dev/null
    done
    wait
    if [[ "${CLUSTER_CREATION_STARTED}" == true && "${INSTALLATION_COMPLETE}" == false ]]; then
      echo "Deleting iot cluster created by this installation..." >&2
      if ! k3d cluster delete iot; then
        echo "Cluster cleanup failed; inspect it and retry: k3d cluster delete iot" >&2
      fi
    elif [[ "${INSTALLATION_COMPLETE}" == true ]]; then
      echo "Completed installation's cluster preserved" >&2
    else
      echo "Existing iot cluster preserved" >&2
    fi
  fi
  exit "${status}"
}

trap 'finishInstallation "$?"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP

function runInstallationStep() {
  local child
  # Job control isolates descendants, and an interruptible wait lets the parent
  # handle cancellation even if only the installer receives the signal.
  set -m
  "$@" &
  child=$!
  set +m
  wait "${child}"
}

CURRENT_DIR="$( cd "$( dirname "${BASH_SOURCE[0]}" )" && pwd )"

CHARTS="${CURRENT_DIR}/../charts/components"
RELEASE_NS=iot-system
TIMEOUT=5m0s
DB_OVERRIDES="${CURRENT_DIR}/resources/overrides-local.yaml"

# Helm 4 renamed --atomic; retain rollback/readiness behavior on Helm 3 too.
HELM_UPGRADE_HELP="$(helm upgrade --help)"
if [[ "${HELM_UPGRADE_HELP}" == *--rollback-on-failure* ]]; then
  HELM_ROLLBACK_FLAG=--rollback-on-failure
elif [[ "${HELM_UPGRADE_HELP}" == *--atomic* ]]; then
  HELM_ROLLBACK_FLAG=--atomic
else
  echo "Helm must support --rollback-on-failure or --atomic" >&2
  exit 1
fi

function installDatabase() {
  runInstallationStep bash "${CURRENT_DIR}"/install-db.sh --overrides-file "${DB_OVERRIDES}" --timeout 30m0s

  STATUS=$(helm status database -n "${RELEASE_NS}" -o json | jq -er '.info.status')
  echo "DB installation status ${STATUS}"
  if [[ "${STATUS}" != deployed ]]; then
    echo "Database release is not deployed; stopping installation" >&2
    exit 1
  fi
}

function installNamespace() {
  kubectl create ns "${RELEASE_NS}" --dry-run=client -o yaml | kubectl apply -f -
  kubectl label ns "${RELEASE_NS}" istio-injection=enabled --overwrite
}

# Development-only bootstrap for the default chart's JWT secret contract.
# Use a subshell so private-file permissions and cleanup traps stay local.
function ensureLocalAuthSecret() (
  set +x
  AUTH_SECRET_STATUS="$(kubectl get secret iot-auth --namespace "${RELEASE_NS}" \
    --ignore-not-found -o 'go-template={{.metadata.name}}:{{if index .data "jwt-secret"}}present{{end}}')"
  if [[ -n "${AUTH_SECRET_STATUS}" ]]; then
    if [[ "${AUTH_SECRET_STATUS}" != iot-auth:present ]]; then
      echo "Existing iot-auth secret is missing a nonempty jwt-secret key; repair it explicitly" >&2
      exit 1
    fi
    echo "Using existing iot-auth secret (unchanged)"
    exit 0
  fi

  umask 077
  AUTH_SECRET_DIR="$(mktemp -d "${TMPDIR:-/tmp}/iot-auth.XXXXXX")"
  trap 'rm -f -- "${AUTH_SECRET_DIR}/jwt-secret"; rmdir -- "${AUTH_SECRET_DIR}"' EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
  openssl rand -hex 32 | tr -d '\n' > "${AUTH_SECRET_DIR}/jwt-secret"
  # Never put the JWT key in arguments, Helm values or terminal output.
  kubectl create secret generic iot-auth --namespace "${RELEASE_NS}" \
    --from-file="jwt-secret=${AUTH_SECRET_DIR}/jwt-secret" > /dev/null
  echo "Created development iot-auth secret"
)

CLUSTER_EXISTS="$(k3d cluster list -o json | jq -r 'any(.[]; .name == "iot")')"
if [[ "${CLUSTER_EXISTS}" == true ]]; then
  echo "Reusing existing iot cluster..."
  runInstallationStep k3d kubeconfig merge iot --kubeconfig-merge-default --kubeconfig-switch-context
else
  echo "Creating cluster..."
  # Mark the attempt before launching k3d so cancellation cleans partial creation.
  CLUSTER_CREATION_STARTED=true
  ## If kubectl does not work, try setting in .kube/config the server to: https://localhost:6443
  runInstallationStep k3d cluster create iot \
    --api-port 127.0.0.1:6443 \
    --port "8080:80@loadbalancer" \
    --port "8443:443@loadbalancer" \
    --k3s-arg "--disable=traefik@server:*" \
    --k3s-arg '--kube-apiserver-arg=anonymous-auth=true@server:*'
fi

# Do not bootstrap development credentials into an unrelated/current cluster.
ACTIVE_CONTEXT="$(kubectl config current-context)"
if [[ "${ACTIVE_CONTEXT}" != k3d-iot ]]; then
  echo "Local installation requires the k3d-iot context; refusing context ${ACTIVE_CONTEXT}" >&2
  exit 1
fi

echo "Installing Istio..."

runInstallationStep istioctl install --set profile=default -y

runInstallationStep installNamespace

runInstallationStep ensureLocalAuthSecret
installDatabase

echo "Starting installation..."
echo "Path to charts: ${CHARTS}"
# Helm merges maps across values files; the last file wins for conflicting keys.
# Each release uses its own chart defaults, never the database's mutable state.
runInstallationStep helm upgrade --install "${HELM_ROLLBACK_FLAG}" --wait --wait-for-jobs --timeout "${TIMEOUT}" \
  -f "${CHARTS}/values.yaml" -f "${CHARTS}/values-showcase.yaml" -f "${DB_OVERRIDES}" \
  --create-namespace --namespace "${RELEASE_NS}" iot "${CHARTS}"

STATUS=$(helm status iot -n "${RELEASE_NS}" -o json | jq -er '.info.status')
echo "Installation status ${STATUS}"
if [[ "${STATUS}" != deployed ]]; then
  echo "Application release is not deployed; stopping installation" >&2
  exit 1
fi
INSTALLATION_COMPLETE=true
echo "Installation finished successfully"

#echo "Adding entries to /etc/hosts..."
#echo "\n127.0.0.1 orchestrator.dev dashboard.dev" | sudo tee -a /etc/hosts 1>/dev/null

printf 'You can now access the:\nGraphQL server on: http://localhost:8080/graphql\nUI on: http://localhost:8080\n'
