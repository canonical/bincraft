// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package simplestreams

import (
	"encoding/json"
	"io"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// ParseStreamIndex parses a streams/v1/index.json document.
func ParseStreamIndex(r io.Reader) (StreamIndex, error) {
	var si StreamIndex

	if err := json.NewDecoder(r).Decode(&si); err != nil {
		return StreamIndex{}, l10n.D.Errorf("cannot parse the LXD image index: %w", err)
	}

	return si, nil
}

// ParseProductCatalog parses a product-catalog document (e.g.
// streams/v1/images.json).
func ParseProductCatalog(r io.Reader) (ProductCatalog, error) {
	var pc ProductCatalog

	if err := json.NewDecoder(r).Decode(&pc); err != nil {
		return ProductCatalog{}, l10n.D.Errorf("cannot parse the LXD image catalog: %w", err)
	}

	return pc, nil
}
