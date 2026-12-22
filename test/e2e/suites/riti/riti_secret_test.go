// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package e2e

import (
	. "github.com/onsi/ginkgo/v2" //nolint:revive
	. "github.com/onsi/gomega"    //nolint:revive
)

func describeSecretCommands() {
	Context("secret commands", Ordered, func() {
		const secretName = "riti-e2e-test-secret"

		It("creates a generic secret", func() {
			_, _, err := riti.Run("secret", "create", "generic", secretName,
				"-n", cpNs,
				"--target-plane", "ClusterDataPlane/default",
				"--from-literal", "username=admin",
				"--from-literal", "password=s3cret")
			Expect(err).NotTo(HaveOccurred(), "riti secret create generic failed")
		})

		It("lists secrets and shows the created secret", func() {
			stdout, _, err := riti.Run("secret", "list", "-n", cpNs)
			Expect(err).NotTo(HaveOccurred(), "riti secret list failed")
			Expect(stdout).To(ContainSubstring(secretName))
		})

		It("gets the secret by name", func() {
			stdout, _, err := riti.Run("secret", "get", secretName, "-n", cpNs)
			Expect(err).NotTo(HaveOccurred(), "riti secret get failed")
			Expect(stdout).To(ContainSubstring(secretName))
		})

		It("updates the secret", func() {
			_, _, err := riti.Run("secret", "update", secretName,
				"-n", cpNs,
				"--from-literal", "password=n3ws3cret")
			Expect(err).NotTo(HaveOccurred(), "riti secret update failed")
		})

		It("creates a docker-registry secret", func() {
			_, _, err := riti.Run("secret", "create", "docker-registry", "riti-e2e-regcred",
				"-n", cpNs,
				"--target-plane", "ClusterDataPlane/default",
				"--docker-server", "https://index.docker.io/v1/",
				"--docker-username", "testuser",
				"--docker-password", "testpass")
			Expect(err).NotTo(HaveOccurred(), "riti secret create docker-registry failed")
		})

		It("deletes the secrets", func() {
			_, _, err := riti.Run("secret", "delete", secretName, "-n", cpNs)
			Expect(err).NotTo(HaveOccurred(), "riti secret delete failed")

			_, _, err = riti.Run("secret", "delete", "riti-e2e-regcred", "-n", cpNs)
			Expect(err).NotTo(HaveOccurred(), "riti secret delete docker-registry failed")
		})
	})
}
