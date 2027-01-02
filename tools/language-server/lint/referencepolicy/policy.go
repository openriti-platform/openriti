// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

// Package referencepolicy defines the shared missing-resource diagnostic policy.
package referencepolicy

// ReportMissing applies after lookup, without exempting schema validation or
// rendering requirements. Existing resources named default resolve normally.
func ReportMissing(name string) bool {
	return name != "default"
}
