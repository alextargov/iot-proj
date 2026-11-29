#!/usr/bin/env bash

set -Eeuo pipefail
trap 'printf "Database installation failed at line %s.\n" "$LINENO" >&2' ERR

CURRENT_DIR="$( cd "$( dirname "${BASH_SOURCE[0]}" )" && pwd )"
TIMEOUT=10m0s
DB_CHARTS="$( cd "${CURRENT_DIR}/../charts/database" && pwd )"
RELEASE_NS=iot-system
# Helm applies chart defaults first and repeated overrides in caller order.
VALUES_ARGS=(-f "${DB_CHARTS}/values.yaml")

function checkInputParameterValue() {
    if [[ -z "${1:-}" || "${1:-}" == --* ]]; then
        echo "Wrong parameter value"
        echo "Make sure parameter value is neither empty nor start with two hyphens"
        exit 1
    fi
}

while [[ $# -gt 0 ]]
do
    key="$1"

    case ${key} in
        --overrides-file)
            checkInputParameterValue "${2:-}"
            if [[ ! -f "${2}" ]]; then
                echo "Overrides file not found: ${2}" >&2
                exit 1
            fi
            VALUES_ARGS+=(-f "${2}")
            shift # past argument
            shift
        ;;
        --timeout)
            checkInputParameterValue "${2:-}"
            TIMEOUT="${2}"
            shift # past argument
            shift
        ;;
        --*)
            echo "Unknown flag ${1}"
            exit 1
        ;;
        *)
            echo "Unexpected argument ${1}" >&2
            exit 1
        ;;
    esac
done

HELM_UPGRADE_HELP="$(helm upgrade --help)"
if [[ "${HELM_UPGRADE_HELP}" == *--rollback-on-failure* ]]; then
    HELM_ROLLBACK_FLAG=--rollback-on-failure
elif [[ "${HELM_UPGRADE_HELP}" == *--atomic* ]]; then
    HELM_ROLLBACK_FLAG=--atomic
else
    echo "Helm must support --rollback-on-failure or --atomic" >&2
    exit 1
fi

# As of Kyma 2.6.3 we need to specify which namespaces should enable istio injection
kubectl create ns "${RELEASE_NS}" --dry-run=client -o yaml | kubectl apply -f -
#kubectl label ns $RELEASE_NS istio-injection=enabled --overwrite

# As of Kubernetes 1.25 we need to replace PodSecurityPolicies; we chose the Pod Security Standards
#"$KUBECTL" label ns $RELEASE_NS pod-security.kubernetes.io/enforce=baseline --overwrite

echo "Installing DB..."
helm upgrade --install "${HELM_ROLLBACK_FLAG}" --wait --wait-for-jobs --timeout "${TIMEOUT}" \
    "${VALUES_ARGS[@]}" --create-namespace --namespace "${RELEASE_NS}" database "${DB_CHARTS}"
