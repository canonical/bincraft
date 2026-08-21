module go-project

go 1.25.0

require (
	github.com/BurntSushi/toml v1.4.0
	golang.org/x/text v0.41.0
	rsc.io/quote/v3 v3.1.0 // test namespace rewriting and subdirs
	rsc.io/sampler v1.3.1 // test namespace rewriting
)

exclude golang.org/x/text v0.22.0
