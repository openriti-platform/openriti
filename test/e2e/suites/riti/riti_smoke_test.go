// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package e2e

import (
	. "github.com/onsi/ginkgo/v2" //nolint:revive
	. "github.com/onsi/gomega"    //nolint:revive
)

func describeSmoke() {
	Context("smoke", func() {
		It("riti version returns version info", func() {
			stdout, _, err := riti.Run("version")
			Expect(err).NotTo(HaveOccurred(), "riti version failed")
			Expect(stdout).To(ContainSubstring("Version:"), "expected version info in output")
		})

		It("riti namespace list succeeds", func() {
			_, _, err := riti.Run("namespace", "list")
			Expect(err).NotTo(HaveOccurred(), "riti namespace list failed")
		})
	})
}

func describeNegative() {
	Context("negative", func() {
		It("rejects apply of read-only RenderedRelease resource", func() {
			stdout, stderr, err := ritiApply(renderedReleaseYAML())
			Expect(err).To(HaveOccurred(), "riti apply should have rejected RenderedRelease")
			combined := stdout + "\n" + stderr
			Expect(combined).To(ContainSubstring("read-only resource"),
				"expected read-only rejection message in output")
		})
	})
}
