#!/bin/bash

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
"$SCRIPT_DIR/hermes.sh" --test --provider <provider> "$@"
"$SCRIPT_DIR/golden.sh"