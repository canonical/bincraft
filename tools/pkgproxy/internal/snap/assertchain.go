// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package snap

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"strconv"
	"strings"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// What snapd needs to accept a snap it downloaded is not only the blob:
// it fetches the snap-revision assertion for the blob's digest, checks
// that it is for this snap id and revision, and with it the whole chain
// that vouches for it, each assertion's prerequisites and the key that
// signed it (asserts.Fetcher). Offering a snap to install from a cache
// that lacks one of them would fail in the middle of the install. These
// are the rules snapd's fetcher follows (asserts/fetcher.go and the
// Prerequisites of each assertion type), as far as a cache needs to
// know them.

// Assertion types of the chain, and system-user, which only
// MaxSupportedFormats names.
const (
	typeSnapRevision    = "snap-revision"
	typeSnapDeclaration = "snap-declaration"
	typeAccount         = "account"
	typeAccountKey      = "account-key"
	typeSystemUser      = "system-user"
)

const (
	// canonicalAccountID and canonicalRootKeyID are the assertions snapd
	// has built in (asserts/sysdb), which it never fetches.
	canonicalAccountID = "canonical"
	canonicalRootKeyID = "-CvQKAwRQ5h3Ffn10FILJoEZUXOv6km9FwA80-Rcj-f-6jadQ89VRswHNiEB9Lxk"
)

// MaxSupportedFormats is the max-format snapd asks for each assertion
// type with (its asserts.MaxSupportedFormat): 0 for a type not named.
var MaxSupportedFormats = map[string]int{
	typeSnapDeclaration: 7,
	typeSystemUser:      2,
	typeAccountKey:      1,
}

// AssertionLookup returns the assertion stream the cache holds for an
// assertion of the type and primary key (as the path of its URL under
// /v2/assertions/ spells them: the series and snap id of a snap-declaration,
// for example), if it holds one.
type AssertionLookup func(assertionType string, primaryKey ...string) ([]byte, bool)

// AssertionHeaders returns the headers of the first assertion of stream:
// the "name: value" lines up to the first blank line. A value that goes
// on over indented lines is the first of its lines; none of the headers
// the chain looks at does.
func AssertionHeaders(stream []byte) map[string]string {
	headers := make(map[string]string)

	for _, line := range strings.Split(string(stream), "\n") {
		if line == "" {
			break
		}

		if name, value, ok := strings.Cut(line, ":"); ok && !strings.HasPrefix(line, " ") {
			headers[name] = strings.TrimSpace(value)
		}
	}

	return headers
}

// SnapRevisionKey is the primary key of the snap-revision assertion of a
// blob: its sha3-384 digest, as snapd spells it, in unpadded base64url.
func SnapRevisionKey(sha3Hex string) (string, error) {
	raw, err := hex.DecodeString(sha3Hex)
	if err != nil || len(raw) == 0 {
		return "", l10n.D.Errorf("invalid sha3-384 digest %q", sha3Hex)
	}

	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// CheckChain checks that look can find everything snapd fetches to accept
// the blob with the digest sha3Hex as revision of the snap snapID: its
// snap-revision, which must say so, the snap-declaration of the snap, the
// accounts of its developer and publisher, and the account-key that signed
// each assertion, down to those snapd has built in. It returns an error
// that names the first one it cannot find.
func CheckChain(look AssertionLookup, sha3Hex, snapID string, revision int) error {
	key, err := SnapRevisionKey(sha3Hex)
	if err != nil {
		return err
	}

	c := chain{look: look, seen: make(map[string]bool)}

	return c.need(typeSnapRevision, []string{key}, func(h map[string]string) error {
		if h["snap-id"] != snapID || h["snap-revision"] != strconv.Itoa(revision) {
			return l10n.D.Errorf("the cached snap-revision is for snap %q revision %s, not snap %q revision %d", h["snap-id"], h["snap-revision"], snapID, revision)
		}

		return nil
	})
}

type chain struct {
	look AssertionLookup
	seen map[string]bool
}

// need requires the assertion of the type and primary key, and what it
// needs in turn; check, if not nil, is run on its headers.
func (c *chain) need(assertionType string, primaryKey []string, check func(map[string]string) error) error {
	id := assertionType + "/" + strings.Join(primaryKey, "/")

	if c.seen[id] || c.builtIn(assertionType, primaryKey) {
		return nil
	}

	c.seen[id] = true

	stream, ok := c.look(assertionType, primaryKey...)
	if !ok || len(bytes.TrimSpace(stream)) == 0 {
		return l10n.D.Errorf("the %s %s is not cached", assertionType, strings.Join(primaryKey, "/"))
	}

	headers := AssertionHeaders(stream)

	if check != nil {
		if err := check(headers); err != nil {
			return err
		}
	}

	for _, pre := range prerequisites(assertionType, headers) {
		if err := c.need(pre.assertionType, pre.primaryKey, nil); err != nil {
			return err
		}
	}

	if signer := headers["sign-key-sha3-384"]; signer != "" {
		return c.need(typeAccountKey, []string{signer}, nil)
	}

	return nil
}

// builtIn reports whether snapd has the assertion built in.
func (c *chain) builtIn(assertionType string, primaryKey []string) bool {
	switch assertionType {
	case typeAccount:
		return len(primaryKey) == 1 && primaryKey[0] == canonicalAccountID
	case typeAccountKey:
		return len(primaryKey) == 1 && primaryKey[0] == canonicalRootKeyID
	}

	return false
}

type ref struct {
	assertionType string
	primaryKey    []string
}

// prerequisites returns what an assertion of the type needs besides the
// key that signed it (asserts.Assertion.Prerequisites).
func prerequisites(assertionType string, h map[string]string) []ref {
	switch assertionType {
	case typeSnapRevision:
		return []ref{
			{typeSnapDeclaration, []string{DeviceSeries, h["snap-id"]}},
			{typeAccount, []string{h["developer-id"]}},
		}
	case typeSnapDeclaration:
		return []ref{{typeAccount, []string{h["publisher-id"]}}}
	case typeAccountKey:
		return []ref{{typeAccount, []string{h["account-id"]}}}
	default:
		return nil
	}
}
