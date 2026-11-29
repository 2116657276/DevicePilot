#!/usr/bin/env bash

# Lightweight release gate. It scans committed metadata and source text only;
# ignored raw materials, model weights and the local .env are not release data.

set -euo pipefail

DEVICEPILOT_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$DEVICEPILOT_ROOT"

if ! command -v rg >/dev/null 2>&1; then
  printf '%s\n' 'release scan: ripgrep is required' >&2
  exit 1
fi

if [[ ! -f LICENSE || ! -f THIRD-PARTY-NOTICES.md ]]; then
  printf '%s\n' 'release scan: LICENSE and THIRD-PARTY-NOTICES.md are required' >&2
  exit 1
fi

ruby <<'RUBY'
require "json"
require "uri"

policy_file = "data/source-registry/official-upstreams.json"
if File.file?(policy_file)
  policy = JSON.parse(File.read(policy_file))
  abort "release scan: official upstream policy has an invalid schema" unless policy["schema_version"] == "r10.official-upstreams.v1" && policy["entries"].is_a?(Array) && !policy["entries"].empty?
  policy["entries"].each do |entry|
    %w[id repository terms_url license allowed_path_prefixes allowed_media_types applicable_brands applicable_models applicable_firmware_families].each do |key|
      value = entry[key]
      abort "release scan: official upstream #{entry["id"]} missing #{key}" if value.nil? || (value.respond_to?(:empty?) && value.empty?)
    end
    repository = URI(entry.fetch("repository"))
    terms = URI(entry.fetch("terms_url"))
    abort "release scan: official upstream #{entry.fetch("id")} repository must be HTTPS GitHub" unless repository.scheme == "https" && repository.host == "github.com"
    abort "release scan: official upstream #{entry.fetch("id")} terms_url must be HTTPS" unless terms.scheme == "https" && !terms.host.nil?
    abort "release scan: official upstream #{entry.fetch("id")} cannot allow HTML" if entry.fetch("allowed_media_types").any? { |media| media.to_s.downcase == "text/html" }
  end
end

required = %w[
  source_id title publisher canonical_url retrieved_at revision license
  allowed_use content_sha256 file_media_type document_type language visibility
  review_status
]
files = Dir["data/source-registry/*.json"].reject { |file| File.basename(file) == "official-upstreams.json" }.sort
abort "release scan: no source manifests found" if files.empty?

files.each do |file|
  value = JSON.parse(File.read(file))
  missing = required.reject { |key| value.key?(key) && !value[key].to_s.strip.empty? }
  abort "release scan: #{file} missing #{missing.join(", ")}" unless missing.empty?
  begin
    uri = URI(value.fetch("canonical_url"))
    abort "release scan: #{file} canonical_url must be HTTP(S)" unless %w[http https].include?(uri.scheme) && !uri.host.nil?
  rescue URI::InvalidURIError
    abort "release scan: #{file} has an invalid canonical_url"
  end
  unless value.fetch("content_sha256").match?(/\A[0-9a-f]{64}\z/i)
    abort "release scan: #{file} has an invalid SHA-256"
  end
  if value.fetch("review_status") == "approved"
    %w[reviewer_id reviewed_at].each do |key|
      abort "release scan: approved #{file} requires #{key}" unless value[key].to_s.strip != ""
    end
    license = value.fetch("license").downcase
    abort "release scan: approved #{file} has an unreviewed license" if license.include?("pending") || license.include?("unknown") || license.include?("verify")
  end
end
RUBY

if rg -n --hidden \
  -g '!.env' \
  -g '!apps/web/node_modules/**' \
  -g '!apps/web/dist/**' \
  -g '!data/models/**' \
  -g '!raw-materials/**' \
  -g '!eval/reports/generated/**' \
  -g '!services/ai/.venv/**' \
  -g '!**/__pycache__/**' \
  -e 'sk-[A-Za-z0-9]{20,}' \
  -e 'AKIA[0-9A-Z]{16}' \
  -e '-----BEGIN [A-Z ]*PRIVATE KEY-----' \
  -e 'INTERNAL_SHARED_SECRET=[A-Za-z0-9]{16,}' \
  .; then
  printf '%s\n' 'release scan: possible secret material found' >&2
  exit 1
fi

if [[ -f .env ]]; then
  permissions="$(stat -c '%a' .env 2>/dev/null || stat -f '%Lp' .env 2>/dev/null || true)"
  case "$permissions" in
    600|640|400|440) ;;
    *) printf '%s\n' 'release scan: local .env must have owner-only or owner/group read permissions' >&2; exit 1 ;;
  esac
fi

printf '%s\n' 'release scan: passed source manifest, license metadata, and secret checks'
