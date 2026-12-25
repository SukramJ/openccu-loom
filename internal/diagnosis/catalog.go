// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package diagnosis

import (
	"fmt"
	"slices"

	openccudata "sukramj.dev/go-openccu-data"
)

// placeholderInterfaceID is the catalogue placeholder that, when a code
// declares it, scopes the code's diagnosis to one interface.
const placeholderInterfaceID = "interface_id"

// Catalog is the upstream data module's diagnosis catalogue as the recorder reads
// it: the facts a diagnosis carries per code, never a text.
type Catalog struct {
	codes map[string]openccudata.Diagnosis
}

// LoadCatalog decodes the catalogue embedded in the upstream data module.
func LoadCatalog() (*Catalog, error) {
	c, err := openccudata.LoadDiagnosisCatalog()
	if err != nil {
		return nil, fmt.Errorf("diagnosis catalogue: %w", err)
	}
	return &Catalog{codes: c.Codes}, nil
}

// entry returns the catalogue entry of code.
func (c *Catalog) entry(code string) (openccudata.Diagnosis, bool) {
	e, ok := c.codes[code]
	return e, ok
}

// parents returns the ancestor chain of code, nearest first. The data
// module's own loader rejects a cycle and its test suite runs it on the
// shipped catalogue; the Go accessor checks only the document's shape, so
// the bound here keeps a broken embed from looping.
func (c *Catalog) parents(code string) []string {
	var chain []string
	for cur := code; len(chain) <= len(c.codes); {
		e, ok := c.codes[cur]
		if !ok || e.Parent == nil || *e.Parent == "" {
			break
		}
		cur = *e.Parent
		chain = append(chain, cur)
	}
	return chain
}

// interfaceScoped reports whether code's diagnosis is scoped to one
// interface. This is the package's scoping rule, not a property the
// catalogue states: a code that takes the interface id as a placeholder
// is about one interface and gets one diagnosis per interface; every
// other code is about the central and gets one per central, so a CCU that
// boots raises one diagnosis, not one per interface.
func (c *Catalog) interfaceScoped(code string) bool {
	e, ok := c.codes[code]
	return ok && slices.Contains(e.Placeholders, placeholderInterfaceID)
}
