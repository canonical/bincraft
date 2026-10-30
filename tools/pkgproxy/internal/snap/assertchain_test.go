// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package snap

import (
	"strings"
	"testing"
)

const testDigest = "3ed745c76ad474ea42c4860c56f35b33e51fe78e8b7734c0a488f65084a53e4d9bae0c271e1fdb99b698790811f50139"

// chainFixture is a complete chain for snap "snapid" revision 42: the
// assertions snapd fetches, as header blocks (unsigned: a cache only
// reads the headers).
func chainFixture(t *testing.T) map[string]string {
	t.Helper()

	key, err := SnapRevisionKey(testDigest)
	if err != nil {
		t.Fatal(err)
	}

	return map[string]string{
		"snap-revision/" + key: "type: snap-revision\nauthority-id: canonical\nsnap-sha3-384: " + key +
			"\nsnap-id: snapid\nsnap-revision: 42\ndeveloper-id: dev\nsign-key-sha3-384: storekey\n\nAAAA",
		"snap-declaration/16/snapid": "type: snap-declaration\nseries: 16\nsnap-id: snapid\npublisher-id: dev\nsign-key-sha3-384: storekey\n\nBBBB",
		"account/dev":                "type: account\naccount-id: dev\nsign-key-sha3-384: storekey\n\nCCCC",
		"account-key/storekey":       "type: account-key\naccount-id: canonical\npublic-key-sha3-384: storekey\nsign-key-sha3-384: " + canonicalRootKeyID + "\n\nDDDD",
	}
}

func lookupIn(have map[string]string) AssertionLookup {
	return func(assertionType string, primaryKey ...string) ([]byte, bool) {
		s, ok := have[assertionType+"/"+strings.Join(primaryKey, "/")]

		return []byte(s), ok
	}
}

func TestCheckChain_CompleteChainIsReady(t *testing.T) {
	if err := CheckChain(lookupIn(chainFixture(t)), testDigest, "snapid", 42); err != nil {
		t.Errorf("complete chain: %v", err)
	}
}

func TestCheckChain_EachMissingAssertionIsNamed(t *testing.T) {
	for _, missing := range []string{"snap-revision/", "snap-declaration/16/snapid", "account/dev", "account-key/storekey"} {
		have := chainFixture(t)

		for k := range have {
			if strings.HasPrefix(k, missing) {
				delete(have, k)
			}
		}

		err := CheckChain(lookupIn(have), testDigest, "snapid", 42)
		if err == nil || !strings.Contains(err.Error(), strings.TrimSuffix(strings.SplitN(missing, "/", 2)[0], "/")) {
			t.Errorf("without %s: err = %v, want it named", missing, err)
		}
	}
}

func TestCheckChain_SnapRevisionMustBeForTheSnapAndRevision(t *testing.T) {
	have := chainFixture(t)

	for _, tc := range []struct {
		snapID   string
		revision int
	}{{"othersnap", 42}, {"snapid", 41}} {
		if err := CheckChain(lookupIn(have), testDigest, tc.snapID, tc.revision); err == nil {
			t.Errorf("snap %q revision %d: accepted a snap-revision for another", tc.snapID, tc.revision)
		}
	}
}

func TestCheckChain_BuiltInAssertionsAreNotNeeded(t *testing.T) {
	have := chainFixture(t)
	// The key that signed the store key's account-key, and the account
	// that key belongs to, are snapd's own: neither is in the cache.
	if _, ok := have["account/canonical"]; ok {
		t.Fatal("fixture has the canonical account")
	}

	if err := CheckChain(lookupIn(have), testDigest, "snapid", 42); err != nil {
		t.Errorf("err = %v, want the built-in canonical assertions assumed", err)
	}
}

func TestCheckChain_ADeveloperKeyChainIsFollowed(t *testing.T) {
	have := chainFixture(t)
	have["snap-revision/"+mustKey(t)] = strings.Replace(have["snap-revision/"+mustKey(t)], "sign-key-sha3-384: storekey", "sign-key-sha3-384: devkey", 1)

	if err := CheckChain(lookupIn(have), testDigest, "snapid", 42); err == nil || !strings.Contains(err.Error(), "devkey") {
		t.Fatalf("err = %v, want the missing developer key named", err)
	}

	have["account-key/devkey"] = "type: account-key\naccount-id: dev\npublic-key-sha3-384: devkey\nsign-key-sha3-384: storekey\n\nEEEE"

	if err := CheckChain(lookupIn(have), testDigest, "snapid", 42); err != nil {
		t.Errorf("with the developer key: %v", err)
	}
}

func mustKey(t *testing.T) string {
	t.Helper()

	key, err := SnapRevisionKey(testDigest)
	if err != nil {
		t.Fatal(err)
	}

	return key
}

func TestAssertionHeaders(t *testing.T) {
	got := AssertionHeaders([]byte("type: account\naccount-id: dev\nvalidation: unproven\nbody-length: 0\nsign-key-sha3-384: k\n\nsignature: here"))

	for k, want := range map[string]string{"type": "account", "account-id": "dev", "sign-key-sha3-384": "k"} {
		if got[k] != want {
			t.Errorf("header %q = %q, want %q", k, got[k], want)
		}
	}

	if _, ok := got["signature"]; ok {
		t.Error("read past the end of the headers")
	}
}

func TestSnapRevisionKey_IsUnpaddedBase64URLOfTheDigest(t *testing.T) {
	got := mustKey(t)
	if len(got) != 64 || strings.ContainsAny(got, "+/=") {
		t.Errorf("key = %q, want 64 chars of unpadded base64url", got)
	}

	if _, err := SnapRevisionKey("not hex"); err == nil {
		t.Error("accepted a digest that is not hex")
	}
}
