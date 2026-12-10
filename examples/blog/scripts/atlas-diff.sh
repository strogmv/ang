#!/usr/bin/env bash
set -euo pipefail

NAME="${1:-}"
if [[ -z "${NAME}" ]]; then
  echo "Usage: ./scripts/atlas-diff.sh <migration_name>"
  exit 1
fi

# Writes db/migrations/<timestamp>_<name>.sql with additive, idempotent
# statements only (CREATE TABLE/INDEX IF NOT EXISTS, ADD COLUMN IF NOT EXISTS);
# drops and type changes are printed as warnings, never written.
ANG_BIN="${ANG:-}"
if [[ -z "${ANG_BIN}" ]]; then
  if [[ -x ./bin/ang ]]; then ANG_BIN=./bin/ang; else ANG_BIN=ang; fi
fi
exec "${ANG_BIN}" migrate diff "${NAME}"
