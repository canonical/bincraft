Gem::Specification.new do |s|
  s.name = "native"
  s.version = "1.0.0"
  s.summary = "Test gem with a native extension"
  s.authors = ["Canonical Ltd."]
  s.license = "Apache-2.0"
  s.files = Dir["lib/**/*.rb", "ext/**/*"]
  s.extensions = ["ext/native/extconf.rb"]
end
