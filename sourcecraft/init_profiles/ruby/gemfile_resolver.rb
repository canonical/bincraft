#!/usr/bin/env ruby
#  This file is part of sourcecraft.
#
#  Copyright 2026 Canonical Ltd.
#
#  This program is free software: you can redistribute it and/or modify it
#  under the terms of the GNU General Public License version 3, as
#  published by the Free Software Foundation.
#
#  This program is distributed in the hope that it will be useful, but WITHOUT
#  ANY WARRANTY; without even the implied warranties of MERCHANTABILITY,
#  SATISFACTORY QUALITY, or FITNESS FOR A PARTICULAR PURPOSE.
#  See the GNU General Public License for more details.
#
#  You should have received a copy of the GNU General Public License along
#  with this program.  If not, see <http://www.gnu.org/licenses/>.

#
# Gathers metadata and resolves transitive dependencies for Ruby projects.
# Uses Ruby's native bundler library to handle Gemfile and/or Gemfile.lock.
#

require "bundler"
require "json"
require "net/http"
require "pathname"

# Silence status messages polluting stdout
Bundler.ui = Bundler::UI::Silent.new
# Prefer Gemfile/gems.rb; fall back to lockfile-only mode
gemfile_path = %w[Gemfile gems.rb].find { |file| File.exist?(file) }
lockfile_path = %w[Gemfile.lock gems.locked].find { |file| File.exist?(file) }

if gemfile_path
  # Use Bundler's local gem resolution
  definition = Bundler::Definition.build(gemfile_path, lockfile_path, nil)
  definition.resolve_remotely!
  sorted_specs = definition.specs.tsort
  direct_dep_names = definition.dependencies.map(&:name)
elsif lockfile_path
  # Lockfile only -- use Bundler's lockfile parser
  # Pretend a Gemfile exists, to appease some versions of Bundler
  ENV["BUNDLE_GEMFILE"] = File.expand_path("Gemfile", Dir.pwd)
  lockfile = Bundler::LockfileParser.new(Bundler.read_file(lockfile_path))
  sorted_specs = Bundler::SpecSet.new(lockfile.specs).tsort
  direct_dep_names = lockfile.dependencies.keys
else
  $stderr.puts "Error: None of Gemfile, gems.rb, Gemfile.lock, or gems.locked found."
  exit 1
end

@api_cache = {}
results = sorted_specs.map do |spec|
  # Use local metadata if populated
  local_spec = Gem::Specification.find_all_by_name(spec.name, spec.version).first
  source_url = local_spec&.metadata&.[]("source_code_uri") || local_spec&.homepage

  # Get the source URL from the API if it's missing from local metadata.
  # Fill in various placeholder values in case of failure.
  if source_url.nil? || source_url.empty?
    source_url = @api_cache[spec.name] ||= begin
        uri = URI("https://rubygems.org/api/v1/gems/#{spec.name}.json")
        response = Net::HTTP.get_response(uri)
        if response.is_a?(Net::HTTPSuccess)
          data = JSON.parse(response.body)
          data["source_code_uri"] || data["homepage_uri"] || "fixme-no-url-in-metadata"
        else
          "fixme-rubygems-api-returned-#{response.code}"
        end
      rescue
        "fixme-rubygems-network-failure"
      end
  end

  # JSON structure to return for each gem
  {
    name: spec.name,
    version: spec.version.to_s,
    source_url: source_url,
    is_direct: direct_dep_names.include?(spec.name),
    dependencies: spec.dependencies.map(&:name),
  }
end

puts JSON.pretty_generate(results)
