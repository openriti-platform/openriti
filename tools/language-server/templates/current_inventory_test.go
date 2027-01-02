// Copyright 2027 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package templates

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func inventoryFixture(binaryVersion string) Inventory {
	result := Inventory{
		Version: binaryVersion, Latest: "v1.5.0", Versions: []string{"v1.4.0", "v1.5.0"},
		Files: map[string]string{"template-version.json": "manifest-digest"},
	}
	for _, version := range result.Versions {
		result.Files["template-"+version+"/resource.yaml"] = "yaml-digest-" + version
		result.Files["cel-envs/"+strings.TrimPrefix(version, "v")+"/environment.json"] = "cel-digest-" + version
	}
	return result
}

func TestCurrentInventoryVersionSelection(t *testing.T) {
	for _, tc := range []struct {
		binary, selected string
	}{
		{"1.4.0", "v1.4.0"},
		{"1.4.0-m.4", "v1.4.0"},
		{"1.4.0-m.4+build.2", "v1.4.0"},
		{"1.5.0", "v1.5.0"},
		{"not-set", "v1.5.0"},
	} {
		t.Run(tc.binary, func(t *testing.T) {
			input := inventoryFixture(tc.binary)
			before := maps.Clone(input.Files)
			got, err := currentInventory(input)
			require.NoError(t, err)
			require.Equal(t, tc.binary, got.Version)
			require.Equal(t, tc.selected, got.Latest)
			require.Equal(t, []string{tc.selected}, got.Versions)
			require.Equal(t, map[string]string{
				"template-version.json":                                                  "manifest-digest",
				"template-" + tc.selected + "/resource.yaml":                             "yaml-digest-" + tc.selected,
				"cel-envs/" + strings.TrimPrefix(tc.selected, "v") + "/environment.json": "cel-digest-" + tc.selected,
			}, got.Files)
			require.Equal(t, before, input.Files, "selection must not modify the full inventory")
			require.Equal(t, []string{"v1.4.0", "v1.5.0"}, input.Versions)
		})
	}
}

func TestCurrentInventoryMissingAssets(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		change     func(*Inventory)
	}{
		{"unavailable release", "not listed in the embedded manifest", func(i *Inventory) { i.Version = "9.0.0" }},
		{"invalid binary version", "select embedded assets", func(i *Inventory) { i.Version = "invalid" }},
		{"missing YAML", "YAML templates/schemas are missing for v1.4.0", func(i *Inventory) {
			delete(i.Files, "template-v1.4.0/resource.yaml")
		}},
		{"missing CEL", "CEL environments are missing for v1.4.0", func(i *Inventory) {
			delete(i.Files, "cel-envs/1.4.0/environment.json")
		}},
		{"missing development latest", "not listed in the embedded manifest", func(i *Inventory) {
			i.Version, i.Latest = "not-set", ""
		}},
		{"development latest has no YAML", "YAML templates/schemas are missing for v1.5.0", func(i *Inventory) {
			i.Version = "not-set"
			delete(i.Files, "template-v1.5.0/resource.yaml")
		}},
		{"development latest has no CEL", "CEL environments are missing for v1.5.0", func(i *Inventory) {
			i.Version = "not-set"
			delete(i.Files, "cel-envs/1.5.0/environment.json")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := inventoryFixture("1.4.0-m.4")
			tc.change(&input)
			got, err := currentInventory(input)
			require.ErrorContains(t, err, tc.want)
			require.Empty(t, got.Files, "a failed selection must not return partial assets")
		})
	}
}

func TestCurrentEmbeddedInventory(t *testing.T) {
	full, err := EmbeddedInventory("not-set")
	require.NoError(t, err)
	// A developer build can embed older catalogs. Neither they nor local overrides
	// may enter the inventory selected for the current binary.
	t.Chdir(t.TempDir())
	for _, binary := range []string{"not-set", strings.TrimPrefix(full.Latest, "v") + "-rc.1"} {
		t.Run(binary, func(t *testing.T) {
			got, err := CurrentEmbeddedInventory(binary)
			require.NoError(t, err)
			require.Equal(t, binary, got.Version)
			require.Equal(t, full.Latest, got.Latest)
			require.Equal(t, []string{full.Latest}, got.Versions)
			var yamlCount, celCount int
			for name, digest := range got.Files {
				require.Equal(t, full.Files[name], digest, "digest for %s must be the embedded digest", name)
				switch {
				case name == "template-version.json":
				case strings.HasPrefix(name, "template-"+full.Latest+"/"):
					yamlCount++
				case strings.HasPrefix(name, "cel-envs/"+strings.TrimPrefix(full.Latest, "v")+"/"):
					celCount++
				default:
					t.Fatalf("unexpected historical asset %s", name)
				}
			}
			require.Positive(t, yamlCount)
			require.Positive(t, celCount)
			require.Contains(t, got.Files, "template-version.json")
			encoded, err := json.Marshal(got)
			require.NoError(t, err)
			again, err := CurrentEmbeddedInventory(binary)
			require.NoError(t, err)
			encodedAgain, err := json.Marshal(again)
			require.NoError(t, err)
			require.Equal(t, string(encoded), string(encodedAgain), "%s inventory must be deterministic", binary)
		})
	}
}
