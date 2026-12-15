#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
tmp_root="${TMPDIR:-/tmp}"
temp_dir="$(mktemp -d "${tmp_root%/}/picman-v1.XXXXXXXX")"
trap 'python3 -c "import shutil,sys; shutil.rmtree(sys.argv[1])" "$temp_dir"' EXIT
mkdir "$temp_dir/backend" "$temp_dir/library"
cp -R ../src-tauri/{Cargo.toml,Cargo.lock,build.rs,src,icons,capabilities,tauri.conf.json} "$temp_dir/backend/"
cat scripts/testdata/roundtrip.rs >> "$temp_dir/backend/src/lib.rs"
export PICMAN_ROUNDTRIP="$temp_dir/library"
export CARGO_PROFILE_TEST_DEBUG=0 CARGO_PROFILE_DEV_DEBUG=0 CARGO_INCREMENTAL=0
run_original() {
  cargo test --lib --locked --manifest-path "$temp_dir/backend/Cargo.toml" -j 4 "mygo_roundtrip::$1" -- --exact
}
run_original original_writes
CGO_ENABLED=0 go run ./scripts/testdata/roundtrip.go
run_original original_reads
