// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package utils

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
	"github.com/openriti-platform/openriti/internal/riti/resources/client"
)

const (
	// deletionCheckTimeout is how long a delete command waits for the object to go away,
	// including the time its reads take.
	// A token refresh before a read is not cut off: it can return a new refresh token, and
	// losing that would log the user out.
	// A plane with nothing blocking it takes a little over a second to finalize.
	deletionCheckTimeout  = 3 * time.Second
	deletionCheckInterval = 250 * time.Millisecond

	reasonDeletionBlocked = "DeletionBlocked"
	deletionBlockedPrefix = "Deletion blocked: "
)

// DeletionReader reads back an object that is being deleted.
type DeletionReader func(ctx context.Context) (gen.ObjectMeta, *[]gen.Condition, error)

// PrintDeletionResult reads an object back after its delete call was accepted and prints whether
// it is gone, blocked, or still being cleaned up. The delete call itself succeeded, so a failure
// to read the object back is reported in the output and not returned.
func PrintDeletionResult(ctx context.Context, kind, name string, get DeletionReader) {
	ctx, cancel := context.WithTimeout(ctx, deletionCheckTimeout)
	defer cancel()

	var last *gen.ObjectMeta // the most recent successful read
	for {
		metadata, conditions, err := get(ctx)
		switch {
		case client.IsNotFound(err):
			fmt.Printf("%s '%s' deleted\n", kind, name)
			return
		case err == nil:
			last = &metadata
			if reason := deletionBlockedReason(conditions); reason != "" {
				fmt.Printf("%s '%s' deletion requested; waiting: %s\n", kind, name, reason)
				return
			}
		case ctx.Err() == nil || last == nil || last.DeletionTimestamp == nil:
			// When the time runs out during a read, only an earlier one that saw the deletion
			// under way says enough to go on.
			fmt.Printf("%s '%s' deletion requested; could not check whether it is gone: %v\n", kind, name, err)
			return
		}

		select {
		case <-time.After(deletionCheckInterval):
		case <-ctx.Done():
			if last.DeletionTimestamp == nil {
				// The old object is gone and another one now has its name. This is not decided
				// earlier, as a read right after the delete can still return the old state.
				fmt.Printf("%s '%s' deleted\n", kind, name)
				return
			}
			fmt.Printf("%s '%s' deletion requested; cleanup is still in progress\n", kind, name)
			return
		}
	}
}

// FormatAgeOrTerminating returns the age of an object, marked when the object is being deleted.
func FormatAgeOrTerminating(metadata gen.ObjectMeta) string {
	age := ""
	if metadata.CreationTimestamp != nil {
		age = FormatAge(*metadata.CreationTimestamp)
	}
	if metadata.DeletionTimestamp != nil {
		return strings.TrimSpace(age + " (terminating)")
	}
	return age
}

// deletionBlockedReason returns why the controller is holding back a deletion, or "" if it is not.
// Only the reason is compared: planes report it on Finalizing, environments on Ready.
func deletionBlockedReason(conditions *[]gen.Condition) string {
	if conditions == nil {
		return ""
	}
	for _, c := range *conditions {
		if c.Reason != reasonDeletionBlocked {
			continue
		}
		if c.Message == nil || *c.Message == "" {
			return "deletion is blocked"
		}
		return strings.TrimPrefix(*c.Message, deletionBlockedPrefix)
	}
	return ""
}
