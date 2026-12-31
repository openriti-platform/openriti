// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package utils

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
	"github.com/openriti-platform/openriti/internal/riti/resources/client"
	"github.com/openriti-platform/openriti/internal/riti/testutil"
)

type readBack struct {
	metadata   gen.ObjectMeta
	conditions *[]gen.Condition
	err        error
	hangs      bool // the read does not return before its context ends
}

func TestPrintDeletionResult(t *testing.T) {
	now := time.Now()
	terminating := gen.ObjectMeta{Name: "dp", DeletionTimestamp: &now}
	blocked := func(message *string) *[]gen.Condition {
		return &[]gen.Condition{
			{Type: "Ready", Reason: "Ready"},
			{Type: "Finalizing", Reason: "DeletionBlocked", Message: message},
		}
	}
	message := "Deletion blocked: dataplane is still referenced by 2 environment(s)"
	finalizing := &[]gen.Condition{{Type: "Finalizing", Reason: "DataplaneFinalizing"}}
	gone := readBack{err: &client.APIError{StatusCode: http.StatusNotFound}}

	tests := []struct {
		name string
		// reads are returned in order, and the last one repeats.
		reads   []readBack
		want    string
		maxWait time.Duration
	}{
		{
			name:  "gone at once",
			reads: []readBack{gone},
			want:  "DataPlane 'dp' deleted\n",
		},
		{
			name:    "gone after finalizing",
			reads:   []readBack{{metadata: terminating}, {metadata: terminating, conditions: finalizing}, gone},
			want:    "DataPlane 'dp' deleted\n",
			maxWait: time.Second,
		},
		{
			name:  "blocked",
			reads: []readBack{{metadata: terminating, conditions: blocked(&message)}},
			want:  "DataPlane 'dp' deletion requested; waiting: dataplane is still referenced by 2 environment(s)\n",
		},
		{
			name:  "blocked without a message",
			reads: []readBack{{metadata: terminating, conditions: blocked(nil)}},
			want:  "DataPlane 'dp' deletion requested; waiting: deletion is blocked\n",
		},
		{
			name: "blocked after a read that predates the deletion",
			reads: []readBack{
				{metadata: gen.ObjectMeta{Name: "dp"}},
				{metadata: terminating},
				{metadata: terminating, conditions: blocked(&message)},
			},
			want:    "DataPlane 'dp' deletion requested; waiting: dataplane is still referenced by 2 environment(s)\n",
			maxWait: time.Second,
		},
		{
			name:    "still cleaning up at the timeout",
			reads:   []readBack{{metadata: terminating, conditions: finalizing}},
			want:    "DataPlane 'dp' deletion requested; cleanup is still in progress\n",
			maxWait: deletionCheckTimeout,
		},
		{
			name:    "a later read hangs",
			reads:   []readBack{{metadata: terminating}, {hangs: true}},
			want:    "DataPlane 'dp' deletion requested; cleanup is still in progress\n",
			maxWait: deletionCheckTimeout,
		},
		{
			name:    "a read that predates the deletion, then one that hangs",
			reads:   []readBack{{metadata: gen.ObjectMeta{Name: "dp"}}, {hangs: true}},
			want:    "DataPlane 'dp' deletion requested; could not check whether it is gone: context deadline exceeded\n",
			maxWait: deletionCheckTimeout,
		},
		{
			name:    "the first read hangs",
			reads:   []readBack{{hangs: true}},
			want:    "DataPlane 'dp' deletion requested; could not check whether it is gone: context deadline exceeded\n",
			maxWait: deletionCheckTimeout,
		},
		{
			name: "blocked environment, reported on Ready",
			reads: []readBack{{metadata: terminating, conditions: &[]gen.Condition{
				{Type: "Ready", Reason: "DeletionBlocked", Message: &message},
			}}},
			want: "DataPlane 'dp' deletion requested; waiting: dataplane is still referenced by 2 environment(s)\n",
		},
		{
			name:    "recreated under the same name",
			reads:   []readBack{{metadata: gen.ObjectMeta{Name: "dp"}}},
			want:    "DataPlane 'dp' deleted\n",
			maxWait: deletionCheckTimeout,
		},
		{
			name:  "read back fails",
			reads: []readBack{{err: errors.New("forbidden")}},
			want:  "DataPlane 'dp' deletion requested; could not check whether it is gone: forbidden\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				calls := 0
				out := testutil.CaptureStdout(t, func() {
					PrintDeletionResult(t.Context(), "DataPlane", "dp", func(ctx context.Context) (gen.ObjectMeta, *[]gen.Condition, error) {
						r := tt.reads[min(calls, len(tt.reads)-1)]
						calls++
						if r.hangs {
							<-ctx.Done()
							return gen.ObjectMeta{}, nil, ctx.Err()
						}
						return r.metadata, r.conditions, r.err
					})
				})

				assert.Equal(t, tt.want, out)
				assert.LessOrEqual(t, time.Since(start), tt.maxWait)
			})
		})
	}
}

func TestFormatAgeOrTerminating(t *testing.T) {
	created := time.Now().Add(-2 * time.Hour)
	deleted := time.Now()

	assert.Empty(t, FormatAgeOrTerminating(gen.ObjectMeta{}))
	assert.Equal(t, "2h", FormatAgeOrTerminating(gen.ObjectMeta{CreationTimestamp: &created}))
	assert.Equal(t, "2h (terminating)", FormatAgeOrTerminating(gen.ObjectMeta{CreationTimestamp: &created, DeletionTimestamp: &deleted}))
	assert.Equal(t, "(terminating)", FormatAgeOrTerminating(gen.ObjectMeta{DeletionTimestamp: &deleted}))
}
