module go-project

go 1.23.0

toolchain go1.24.1

require (
	github.com/BurntSushi/toml v1.4.0
	go.starlark.net v0.0.0-20250318223901-d9371fef63fe
	golang.org/x/text v0.23.0
	gopkg.in/tomb.v2 v2.0.0-20161208151619-d5d1b5820637
)

require (
	golang.org/x/net v0.38.0 // indirect
	golang.org/x/sys v0.31.0 // indirect
)

exclude golang.org/x/text v0.22.0
