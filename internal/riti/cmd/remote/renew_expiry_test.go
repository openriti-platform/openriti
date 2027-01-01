// Copyright 2026 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package remote

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/openriti-platform/openriti/internal/remoteconnect"
)

// resolveLatency is how long a fake control plane takes to answer. It is never zero, so
// a renewal loop that stops waiting still moves the synctest clock past the expiry.
const resolveLatency = 50 * time.Millisecond

// timedResolver answers with resolve after resolveLatency and records when it was called.
type timedResolver struct {
	resolve func() (*remoteconnect.ResolveResponse, error)
	calls   []time.Time
}

func (r *timedResolver) Resolve(context.Context, remoteconnect.ResolveRequest) (*remoteconnect.ResolveResponse, error) {
	r.calls = append(r.calls, time.Now())
	time.Sleep(resolveLatency)
	return r.resolve()
}

// expiringResponse is a resolve with one target, whose capability expires at expiry.
func expiringResponse(t *testing.T, expiry time.Time, renewAfter time.Duration) *remoteconnect.ResolveResponse {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	capability, err := remoteconnect.SignCapability(&remoteconnect.CapabilityClaims{
		RegisteredClaims: jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(expiry)},
	}, priv, "k1")
	if err != nil {
		t.Fatal(err)
	}
	return &remoteconnect.ResolveResponse{
		Capability: capability,
		Targets: []remoteconnect.ResolvedTarget{
			{Key: "res/postgres/primary", Proto: "tcp", AgentID: "dp-a"},
		},
		Agents:            map[string]remoteconnect.AgentEndpoint{"dp-a": {ServerName: "dp-a.remote-connect"}},
		RenewAfterSeconds: int(renewAfter.Seconds()),
	}
}

// expiringUnit is a unit with production pacing and a healthy tunnel.
func expiringUnit(resp *remoteconnect.ResolveResponse, out *syncBuf) *remoteUnit {
	dial := func(context.Context, remoteconnect.AgentEndpoint, func() string) (tunnel, error) {
		return &fakeTunnel{}, nil
	}
	u := newRemoteUnit(remoteconnect.ResolveRequest{Project: "doclet", Component: "doc"}, resp, out, dial)
	u.installTunnel("dp-a", &fakeTunnel{})
	return u
}

// With the control plane down, the retries must not close in on the expiry in ever
// smaller steps.
func TestRenewRetriesDoNotBurstBeforeExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		out := &syncBuf{}
		expiry := time.Now().Add(time.Minute)
		u := expiringUnit(expiringResponse(t, expiry, 0), out)
		defer u.close()

		r := &timedResolver{resolve: func() (*remoteconnect.ResolveResponse, error) {
			return nil, errors.New("connection refused")
		}}
		ctx, cancel := context.WithDeadline(t.Context(), expiry)
		defer cancel()
		u.renew(ctx, r)

		last := 0
		for _, at := range r.calls {
			if expiry.Sub(at) < minRenewInterval {
				last++
			}
		}
		if last == 0 {
			t.Errorf("no retry in the last %s before the expiry", minRenewInterval)
		}
		// The retry that lands in the last interval, and one more try before the expiry.
		if last > 2 {
			t.Errorf("%d retries in the last %s before the expiry, want at most 2; output:\n%s",
				last, minRenewInterval, out.String())
		}
	})
}

// boundedRun is what renew did against a control plane that ends sessions at maxSession.
type boundedRun struct {
	start, bound, ended time.Time
	// early and late are the renewals before the bound and from it on.
	early, late []time.Time
	out         string
}

// runToSessionBound renews against a control plane that caps every capability at the
// session bound and, its clock running skew behind, refuses renewals only skew after it.
// It must run in a synctest bubble.
func runToSessionBound(t *testing.T, renewAfter, skew time.Duration) boundedRun {
	t.Helper()
	const maxSession = 15 * time.Minute
	out := &syncBuf{}
	run := boundedRun{start: time.Now()}
	run.bound = run.start.Add(maxSession)
	capped := expiringResponse(t, run.bound, renewAfter)
	u := expiringUnit(capped, out)
	defer u.close()

	r := &timedResolver{resolve: func() (*remoteconnect.ResolveResponse, error) {
		// As RemoteConnectHandler.sessionStart refuses it: only past the bound.
		if time.Since(run.start) > maxSession+skew {
			return nil, &resolveStatusError{
				status: http.StatusForbidden,
				body:   "session has reached the maximum length allowed by this control plane",
			}
		}
		return capped, nil
	}}
	ctx, cancel := context.WithDeadline(t.Context(), run.bound.Add(time.Hour))
	defer cancel()
	u.renew(ctx, r)

	run.ended = time.Now()
	run.out = out.String()
	for _, at := range r.calls {
		if at.Before(run.bound) {
			run.early = append(run.early, at)
		} else {
			run.late = append(run.late, at)
		}
	}
	return run
}

// The control plane caps every capability at the maximum session length, so renewals near
// it extend nothing and must not speed up. They still keep the server's cadence while it
// fits, because a renewal is also what keeps an idle session's agent from being reaped.
func TestRenewDoesNotStormAtTheSessionBound(t *testing.T) {
	tests := []struct {
		name       string
		renewAfter time.Duration
		wantEarly  int
	}{
		{name: "next renewal would land past the bound", renewAfter: 10 * time.Minute, wantEarly: 1},
		{name: "cadence shorter than the life left", renewAfter: 4 * time.Minute, wantEarly: 3},
		{name: "no server cadence", renewAfter: 0, wantEarly: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				run := runToSessionBound(t, tt.renewAfter, 0)

				if got := len(run.early); got != tt.wantEarly {
					t.Errorf("%d renewals before the session bound, want %d", got, tt.wantEarly)
				}
				if tt.renewAfter > 0 {
					prev := run.start
					for _, at := range append(run.early, run.bound) {
						if gap := at.Sub(prev); gap > tt.renewAfter+resolveLatency {
							t.Errorf("no renewal for %s before the bound, want one every %s", gap, tt.renewAfter)
						}
						prev = at
					}
				}
				if !strings.Contains(run.out, "session ended") {
					t.Errorf("the end of the session was not reported, got %q", run.out)
				}
				if late := run.ended.Sub(run.bound); late > minRenewInterval {
					t.Errorf("the end of the session was noticed %s after the bound, want at most %s",
						late, minRenewInterval)
				}
			})
		})
	}
}

// A control plane whose clock runs behind still accepts renewals after riti sees the
// capability expire. riti must neither spin on them nor sleep out a full cadence.
func TestRenewPacesItselfWhenTheServerEndsTheSessionLate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const skew = 5 * time.Second
		run := runToSessionBound(t, 10*time.Minute, skew)

		// One renewal the server still accepts, the one it refuses, and one to spare.
		if got := len(run.late); got > 3 {
			t.Errorf("%d renewals after the session bound, want at most 3", got)
		}
		if !strings.Contains(run.out, "session ended") {
			t.Errorf("the end of the session was not reported, got %q", run.out)
		}
		if late := run.ended.Sub(run.bound); late > 2*minRenewInterval {
			t.Errorf("the end of the session was noticed %s after the bound, want at most %s",
				late, 2*minRenewInterval)
		}
	})
}
