// Copyright 2026 The OpenChoreo Authors
// SPDX-License-Identifier: Apache-2.0

package parser

import "strings"

// OpenChoreoAPIPrefix is the apiVersion group that identifies an OpenChoreo
// YAML document.
const (
	OpenChoreoAPIPrefix = "openchoreo.dev/"
	OpenRitiAPIPrefix   = "openriti.dev/"
	OpenChoreoV1Alpha1  = OpenChoreoAPIPrefix + "v1alpha1"
	OpenRitiV1Alpha1    = OpenRitiAPIPrefix + "v1alpha1"
)

// IsOpenChoreoAPIVersion reports whether the given apiVersion value belongs to
// either the OpenRiti or legacy OpenChoreo group, including unsupported versions.
func IsOpenChoreoAPIVersion(apiVersion string) bool {
	return apiVersion == "openchoreo.dev" || apiVersion == "openriti.dev" ||
		strings.HasPrefix(apiVersion, OpenChoreoAPIPrefix) || strings.HasPrefix(apiVersion, OpenRitiAPIPrefix)
}

// AlternateAPIVersion returns the same version in the other platform API group.
// An unrelated API group has no alternate version.
func AlternateAPIVersion(apiVersion string) string {
	if version, ok := strings.CutPrefix(apiVersion, OpenRitiAPIPrefix); ok {
		return OpenChoreoAPIPrefix + version
	}
	if version, ok := strings.CutPrefix(apiVersion, OpenChoreoAPIPrefix); ok {
		return OpenRitiAPIPrefix + version
	}
	return ""
}

// HasOpenChoreoAPIVersion reports whether the raw YAML text declares an
// OpenRiti or legacy OpenChoreo apiVersion. Validation
// only runs on files that pass this check; every other YAML file is ignored.
func HasOpenChoreoAPIVersion(data []byte) bool {
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") || !strings.HasPrefix(trimmed, "apiVersion:") {
			continue
		}
		value := strings.TrimSpace(strings.TrimPrefix(trimmed, "apiVersion:"))
		value = strings.Trim(value, `"' `)
		if IsOpenChoreoAPIVersion(value) {
			return true
		}
	}
	return false
}
