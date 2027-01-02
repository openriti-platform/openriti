// Copyright 2027 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package templates

import (
	"fmt"
	"slices"
	"strings"

	utilversion "k8s.io/apimachinery/pkg/util/version"
)

// CurrentEmbeddedInventory selects the binary's release assets without reading
// local configuration. Development builds use the embedded manifest's latest version.
func CurrentEmbeddedInventory(binaryVersion string) (Inventory, error) {
	inventory, err := EmbeddedInventory(binaryVersion)
	if err != nil {
		return Inventory{}, err
	}
	return currentInventory(inventory)
}

func currentInventory(inventory Inventory) (Inventory, error) {
	selected := inventory.Latest
	if inventory.Version != "not-set" {
		parsed, err := utilversion.ParseSemantic(inventory.Version)
		if err != nil {
			return Inventory{}, fmt.Errorf("select embedded assets for binary version %q: %w", inventory.Version, err)
		}
		selected = fmt.Sprintf("v%d.%d.%d", parsed.Major(), parsed.Minor(), parsed.Patch())
	}
	if selected == "" || !slices.Contains(inventory.Versions, selected) {
		return Inventory{}, fmt.Errorf("riti %s: asset version %q is not listed in the embedded manifest",
			inventory.Version, selected)
	}

	result := Inventory{
		Version: inventory.Version, Latest: selected, Versions: []string{selected},
		Files: make(map[string]string),
	}
	yamlPrefix := "template-" + selected + "/"
	celPrefix := "cel-envs/" + strings.TrimPrefix(selected, "v") + "/"
	var hasYAML, hasCEL bool
	for name, digest := range inventory.Files {
		switch {
		case name == "template-version.json":
			result.Files[name] = digest
		case strings.HasPrefix(name, yamlPrefix) && strings.HasSuffix(name, ".yaml"):
			result.Files[name] = digest
			hasYAML = true
		case strings.HasPrefix(name, celPrefix) && strings.HasSuffix(name, ".json"):
			result.Files[name] = digest
			hasCEL = true
		}
	}
	if !hasYAML {
		return Inventory{}, fmt.Errorf("riti %s: embedded YAML templates/schemas are missing for %s",
			inventory.Version, selected)
	}
	if !hasCEL {
		return Inventory{}, fmt.Errorf("riti %s: embedded CEL environments are missing for %s", inventory.Version, selected)
	}
	return result, nil
}
