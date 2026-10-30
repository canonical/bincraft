// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package snap

import "testing"

func TestMutabilityFor(t *testing.T) {
	tests := []struct {
		name           string
		assertType     string
		hasSequence    bool
		wantMut        AssertionMutability
		wantRecognized bool
	}{
		{"account-key revalidates: it is re-issued with a new revision", "account-key", false, AssertionRevalidate, true},
		{"account-key revalidates even with sequence", "account-key", true, AssertionRevalidate, true},
		{"snap-revision always immutable", "snap-revision", false, AssertionImmutable, true},
		{"snap-declaration unpinned revalidates", "snap-declaration", false, AssertionRevalidate, true},
		{"snap-declaration pinned is immutable", "snap-declaration", true, AssertionImmutable, true},
		{"account unpinned revalidates", "account", false, AssertionRevalidate, true},
		{"account pinned is immutable", "account", true, AssertionImmutable, true},
		{"store unpinned revalidates", "store", false, AssertionRevalidate, true},
		{"validation-set pinned is immutable", "validation-set", true, AssertionImmutable, true},
		{"unknown type defaults to revalidate, unrecognized", "made-up-type", false, AssertionRevalidate, false},
		{"unknown type with sequence still defaults to revalidate", "made-up-type", true, AssertionRevalidate, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mut, recognized := MutabilityFor(tt.assertType, tt.hasSequence)
			if mut != tt.wantMut {
				t.Errorf("MutabilityFor(%q, %v) mutability = %v, want %v", tt.assertType, tt.hasSequence, mut, tt.wantMut)
			}

			if recognized != tt.wantRecognized {
				t.Errorf("MutabilityFor(%q, %v) recognized = %v, want %v", tt.assertType, tt.hasSequence, recognized, tt.wantRecognized)
			}
		})
	}
}

func TestAssertionMutability_String(t *testing.T) {
	if AssertionImmutable.String() != "immutable" {
		t.Errorf("AssertionImmutable.String() = %q", AssertionImmutable.String())
	}

	if AssertionRevalidate.String() != "revalidate" {
		t.Errorf("AssertionRevalidate.String() = %q", AssertionRevalidate.String())
	}
}
