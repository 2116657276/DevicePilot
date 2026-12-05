#!/usr/bin/env bash

# Check the staged release paths and the files a public clone will need.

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
require "open3"
require "pathname"
require "set"
require "uri"

listing, status = Open3.capture2("git", "ls-files", "--cached", "-z")
abort "release scan: could not read Git index" unless status.success?
tracked = listing.split("\0").to_set
private_dirs = %r{(?:\A|/)(?:\.agents|\.codex|\.local)(?:/|\z)|\A(?:docs/superpowers|data/local|data/models|raw-materials|eval/reports/generated)/}i
internal_docs = %r{(?:\A|/)(?:AGENTS|TASK|REVIEW|(?:resume|interview|engineering-review|architecture-simplification-review)(?:[-_].*)?)\.md\z|\Adocs/(?:current-priorities|development-plan|next-phase)\.md\z}i
credentials = %r{(?:\A|/)(?:\.env(?!\.example\z)[^/]*|id_(?:rsa|ed25519)|[^/]+\.(?:pem|key|p12))\z}i
private_dir_guides = %w[data/models/README.md raw-materials/README.md]
tracked.each do |path|
  if (path.match?(private_dirs) && !private_dir_guides.include?(path)) || path.match?(internal_docs) || path.match?(credentials)
    abort "release scan: internal or private path in Git index: #{path}"
  end
end

broken_links = []
tracked.grep(/\.md\z/i).each do |path|
  markdown = File.read(path).gsub(/^ {0,3}(?:`{3,}|~{3,})[^\n]*\n.*?^ {0,3}(?:`{3,}|~{3,})[^\n]*$/m, "")
  markdown.scan(/\[[^\]\n]*\]\(\s*<?([^\s)>]+)>?(?:\s+["'][^\n]*["'])?\s*\)/).each do |(link)|
    next if link.match?(%r{\A(?:[a-z][a-z0-9+.-]*:|/|#)}i)
    relative = URI::DEFAULT_PARSER.unescape(link.split(/[?#]/, 2).first)
    target = Pathname(File.join(File.dirname(path), relative)).cleanpath.to_s
    next if tracked.include?(target) || tracked.any? { |entry| entry.start_with?("#{target}/") }
    broken_links << "#{path} → #{link}"
  end
end
abort "release scan: links outside the public Git index:\n#{broken_links.join("\n")}" unless broken_links.empty?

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

if rg -l --hidden \
  -g '!.git' \
  -g '!.git/**' \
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

if rg -l -I --hidden \
  -g '!.git' \
  -g '!.git/**' \
  -g '!.env' \
  -g '!apps/web/node_modules/**' \
  -g '!apps/web/dist/**' \
  -g '!data/models/**' \
  -g '!raw-materials/**' \
  -g '!eval/reports/generated/**' \
  -g '!services/ai/.venv/**' \
  -g '!**/__pycache__/**' \
  -e '/(Users|home)/[[:alnum:]_.-]+/' \
  .; then
  printf '%s\n' 'release scan: personal absolute path found in public tree' >&2
  exit 1
fi

if [[ -f .env ]]; then
  permissions="$(stat -c '%a' .env 2>/dev/null || stat -f '%Lp' .env 2>/dev/null || true)"
  case "$permissions" in
    600|640|400|440) ;;
    *) printf '%s\n' 'release scan: local .env must have owner-only or owner/group read permissions' >&2; exit 1 ;;
  esac
fi

printf '%s\n' 'release scan: passed public paths and links, source manifests, license metadata, and secret checks'
