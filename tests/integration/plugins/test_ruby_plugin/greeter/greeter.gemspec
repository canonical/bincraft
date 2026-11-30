Gem::Specification.new do |s|
  s.name = "greeter"
  s.version = "1.0.0"
  s.summary = "Test gem for the ruby plugin"
  s.authors = ["Canonical Ltd."]
  s.license = "Apache-2.0"
  s.files = Dir["lib/**/*.rb", "exe/*"]
  s.bindir = "exe"
  s.executables = ["greet"]
  s.add_dependency "greeter_dep", "~> 1.0"
end
