// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package clusteragent

import (
	"bytes"
	"fmt"
	"io"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStdinPipeReader_DeliversQueuedDataBeforeEOF(t *testing.T) {
	// More writes than any fixed-size queue should be trusted to hold in order.
	for _, writes := range []int{0, 1, 2, 500} {
		t.Run(fmt.Sprintf("%d writes", writes), func(t *testing.T) {
			r := newStdinPipeReader()
			var want bytes.Buffer
			for i := range writes {
				chunk := fmt.Appendf(nil, "line %d\n", i)
				want.Write(chunk)
				r.Write(chunk)
			}
			r.Close()

			got, err := io.ReadAll(r)
			require.NoError(t, err)
			assert.Equal(t, want.String(), string(got))
		})
	}
}

func TestStdinPipeReader_SplitsAChunkLargerThanTheReadBuffer(t *testing.T) {
	r := newStdinPipeReader()
	r.Write([]byte("abcde"))
	r.Close()

	p := make([]byte, 2)
	for _, want := range []string{"ab", "cd", "e"} {
		n, err := r.Read(p)
		require.NoError(t, err)
		assert.Equal(t, want, string(p[:n]))
	}
	_, err := r.Read(p)
	assert.ErrorIs(t, err, io.EOF)
}

func TestStdinPipeReader_BlockedReadWakesUp(t *testing.T) {
	tests := []struct {
		name     string
		wake     func(r *stdinPipeReader)
		wantData string
		wantErr  error
	}{
		{name: "on write", wake: func(r *stdinPipeReader) { r.Write([]byte("hi")) }, wantData: "hi"},
		{name: "on close", wake: func(r *stdinPipeReader) { r.Close() }, wantErr: io.EOF},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newStdinPipeReader()
				p := make([]byte, 16)
				var n int
				var err error
				done := false
				go func() {
					n, err = r.Read(p)
					done = true
				}()

				synctest.Wait()
				require.False(t, done, "Read must block until there is data or a close")

				tt.wake(r)
				synctest.Wait()
				require.True(t, done, "Read must wake up")
				assert.Equal(t, tt.wantData, string(p[:n]))
				assert.Equal(t, tt.wantErr, err)
			})
		})
	}
}

func TestStdinPipeReader_IgnoresWritesAfterClose(t *testing.T) {
	r := newStdinPipeReader()
	r.Close()
	r.Write([]byte("late"))
	r.Close()

	n, err := r.Read(make([]byte, 16))
	assert.Zero(t, n)
	assert.Equal(t, io.EOF, err)
}
