// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

module gitlab.com/zygoon/pkgproxy

go 1.27.1

require (
	gitlab.com/zygoon/go-cmdr v1.17.0
	gitlab.com/zygoon/go-i18n v0.4.0
	golang.org/x/mod v0.42.0
	golang.org/x/sync v0.24.0
	golang.org/x/text v0.43.0
)

require (
	github.com/BurntSushi/toml v1.6.0 // indirect
	github.com/bombsimon/wsl/v4 v4.7.0 // indirect
	github.com/boumenot/gocover-cobertura v1.5.0 // indirect
	github.com/gordonklaus/ineffassign v0.2.0 // indirect
	github.com/jgautheron/goconst v1.11.0 // indirect
	github.com/kisielk/errcheck v1.30.0 // indirect
	gitlab.com/zygoon/go-diff v1.0.0 // indirect
	gitlab.com/zygoon/go-i18n/cmd/i18n v0.4.0 // indirect
	golang.org/x/exp/typeparams v0.0.0-20261014143641-f0251eb4aa3e // indirect
	golang.org/x/lint v0.0.0-20241112194109-818c5a804067 // indirect
	golang.org/x/tools v0.52.0 // indirect
	honnef.co/go/tools v0.8.2 // indirect
)

tool (
	github.com/bombsimon/wsl/v4/cmd/wsl
	github.com/boumenot/gocover-cobertura
	github.com/gordonklaus/ineffassign
	github.com/jgautheron/goconst/cmd/goconst
	github.com/kisielk/errcheck
	gitlab.com/zygoon/go-i18n/cmd/i18n
	golang.org/x/lint/golint
	honnef.co/go/tools/cmd/staticcheck
)
