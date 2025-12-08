module go-project

go 1.22.2

require (
	github.com/BurntSushi/toml v1.4.0
	golang.org/x/text v0.21.0
	rsc.io/sampler v1.3.1 // test namespace rewriting
	rsc.io/quote/v3 v3.1.0 // test namespace rewriting and subdirs
	cloud.google.com/go/compute/metadata v0.3.0  // namespace rewriting
)

exclude golang.org/x/text v0.22.0
