#!/bin/bash
# Host test for nt::neural (NTM1 loader, pre-packed GEMM/DWConv kernels, parity, lifecycle & benchmark).
set -euo pipefail
CPP="$(cd "$(dirname "$0")/.." && pwd)"
REPO="$(cd "$CPP/../../../../.." && pwd)"
OUT="${HOSTCHECK_OUT:-$REPO/android/build/hostcheck}"
export HOSTCHECK_OUT="$OUT"
bash "$REPO/android/tools/hostcheck.sh"
FLAGS="-std=c++17 -O3 -g -fno-fast-math -ffp-contract=off -Wall -Wextra -Wno-unused-function -pthread -I $CPP/include ${EXTRA_CXXFLAGS:-}"
"${CXX:-g++}" $FLAGS "$CPP/tests/neural_host_test.cpp" "$OUT/libnarutocore_host.a" ${EXTRA_LDFLAGS:-} -o "$OUT/neural_host_test"
exec "$OUT/neural_host_test" "$REPO" "$@"
