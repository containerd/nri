/*
   Copyright The containerd Authors.

   Licensed under the Apache License, Version 2.0 (the "License");
   you may not use this file except in compliance with the License.
   You may obtain a copy of the License at

       http://www.apache.org/licenses/LICENSE-2.0

   Unless required by applicable law or agreed to in writing, software
   distributed under the License is distributed on an "AS IS" BASIS,
   WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
   See the License for the specific language governing permissions and
   limitations under the License.
*/

package adaptation

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/containerd/ttrpc"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/containerd/nri/pkg/adaptation/builtin"
)

// The four possible failure policies. The zero value drops the plugin
// and lets the request proceed without it.
var (
	dropAndProceed = &FailurePolicy{}
	dropAndFail    = &FailurePolicy{FailRequest: true}
	keepAndProceed = &FailurePolicy{KeepConnected: true}
	keepAndFail    = &FailurePolicy{FailRequest: true, KeepConnected: true}

	allPolicies = []*FailurePolicy{nil, dropAndProceed, dropAndFail, keepAndProceed, keepAndFail}
)

func policyName(policy *FailurePolicy) string {
	if policy == nil {
		return "unset"
	}
	return fmt.Sprintf("fail_request=%v,keep_connected=%v",
		policy.GetFailRequest(), policy.GetKeepConnected())
}

// testPlugin returns a builtin plugin with the given failure policy. A
// builtin plugin does not have a connection. Calling close() is safe.
func testPlugin(policy *FailurePolicy) *plugin {
	return &plugin{
		idx:    "00",
		base:   "test",
		policy: policy,
		impl:   &pluginType{builtinImpl: &builtin.BuiltinPlugin{}},
		r:      &Adaptation{registry: newRegistry(maxRetiredPlugins)},
	}
}

// expiredContext returns a context with an expired deadline, simulating
// an expired runtime context.
func expiredContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	t.Cleanup(cancel)
	<-ctx.Done()
	return ctx
}

var (
	errTimeout        = context.DeadlineExceeded
	errWrappedTimeout = fmt.Errorf("call failed: %w", context.DeadlineExceeded)
	errProtocol       = fmt.Errorf("unexpected message: %w", ttrpc.ErrProtocol)
	errPlugin         = errors.New("plugin rejected the request")
	// A plugin returning context.DeadlineExceeded. ttrpc delivers it
	// as a status error that does not match the context error.
	errPluginTimeout = status.Error(codes.DeadlineExceeded, "too slow")
)

func TestDropsPlugin(t *testing.T) {
	for _, policy := range allPolicies {
		for _, tc := range []struct {
			name string
			err  error
			want bool
		}{
			// A lost connection always drops the plugin.
			{name: "closed connection", err: ttrpc.ErrClosed, want: true},
			{name: "closed server", err: ttrpc.ErrServerClosed, want: true},
			{name: "protocol error", err: errProtocol, want: true},
			// A timeout drops the plugin unless KeepConnected is set.
			{name: "timeout", err: errTimeout, want: !policy.GetKeepConnected()},
			{name: "wrapped timeout", err: errWrappedTimeout, want: !policy.GetKeepConnected()},
			// Anything else is not fatal.
			{name: "cancelled", err: context.Canceled, want: false},
			{name: "plugin error", err: errPlugin, want: false},
			{name: "plugin returned deadline exceeded", err: errPluginTimeout, want: false},
		} {
			t.Run(tc.name+", "+policyName(policy), func(t *testing.T) {
				if got := testPlugin(policy).dropsPlugin(tc.err); got != tc.want {
					t.Errorf("dropsPlugin(%v) with policy %s = %v, want %v",
						tc.err, policyName(policy), got, tc.want)
				}
			})
		}
	}
}

func TestHandleRequestError(t *testing.T) {
	var (
		ctx   = context.Background()
		event = Event_RUN_POD_SANDBOX
	)

	// requireMentions checks that err wraps cause and names the plugin and the request.
	requireMentions := func(t *testing.T, p *plugin, err, cause error) {
		t.Helper()
		if !errors.Is(err, cause) {
			t.Fatalf("expected an error wrapping %v, got %v", cause, err)
		}
		for _, want := range []string{p.name(), event.PrettyName()} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("expected error %q to mention %q", err, want)
			}
		}
	}

	// The full matrix of fatal errors and policies. FailRequest alone
	// decides if the request fails. KeepConnected decides if a timeout
	// drops the plugin. A lost connection or a protocol error always
	// drops the plugin.
	for _, tc := range []struct {
		name     string
		err      error
		policy   *FailurePolicy
		wantErr  bool
		wantKept bool
	}{
		{name: "lost connection, unset", err: ttrpc.ErrClosed, policy: nil},
		{name: "lost connection, drop+proceed", err: ttrpc.ErrClosed, policy: dropAndProceed},
		{name: "lost connection, drop+fail", err: ttrpc.ErrClosed, policy: dropAndFail, wantErr: true},
		{name: "lost connection, keep+proceed", err: ttrpc.ErrClosed, policy: keepAndProceed},
		{name: "lost connection, keep+fail", err: ttrpc.ErrClosed, policy: keepAndFail, wantErr: true},

		{name: "protocol error, unset", err: errProtocol, policy: nil},
		{name: "protocol error, drop+proceed", err: errProtocol, policy: dropAndProceed},
		{name: "protocol error, drop+fail", err: errProtocol, policy: dropAndFail, wantErr: true},
		{name: "protocol error, keep+proceed", err: errProtocol, policy: keepAndProceed},
		{name: "protocol error, keep+fail", err: errProtocol, policy: keepAndFail, wantErr: true},

		{name: "timeout, unset", err: errTimeout, policy: nil},
		{name: "timeout, drop+proceed", err: errTimeout, policy: dropAndProceed},
		{name: "timeout, drop+fail", err: errTimeout, policy: dropAndFail, wantErr: true},
		{name: "timeout, keep+proceed", err: errTimeout, policy: keepAndProceed, wantKept: true},
		{name: "timeout, keep+fail", err: errTimeout, policy: keepAndFail, wantErr: true, wantKept: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := testPlugin(tc.policy)
			err := p.handleRequestError(ctx, event, tc.err)
			if tc.wantErr {
				requireMentions(t, p, err, tc.err)
			} else if err != nil {
				t.Fatalf("expected no error, got %v", err)
			}
			if kept := !p.isClosed(); kept != tc.wantKept {
				t.Fatalf("expected plugin kept=%v, got kept=%v", tc.wantKept, kept)
			}
		})
	}

	// Non-fatal errors are returned unchanged and do not affect the
	// plugin, regardless of policy. This covers errors returned by the
	// plugin, cancelled requests, and expired runtime contexts.
	for _, policy := range allPolicies {
		for _, tc := range []struct {
			name string
			ctx  context.Context
			err  error
		}{
			{name: "plugin error", ctx: ctx, err: errPlugin},
			{name: "plugin returned deadline exceeded", ctx: ctx, err: errPluginTimeout},
			{name: "cancelled", ctx: ctx, err: context.Canceled},
			{name: "runtime timeout", ctx: expiredContext(t), err: errTimeout},
		} {
			t.Run(tc.name+", "+policyName(policy)+": propagated unchanged", func(t *testing.T) {
				p := testPlugin(policy)
				if got := p.handleRequestError(tc.ctx, event, tc.err); got != tc.err {
					t.Fatalf("expected %v unchanged, got %v", tc.err, got)
				}
				if p.isClosed() {
					t.Fatal("expected the plugin to stay open")
				}
			})
		}
	}
}

// A failed startup must release the names it claimed. Otherwise the next
// startup attempt finds them taken by plugins which never ran.
func TestFailedStartupReleasesClaims(t *testing.T) {
	var (
		syncErr error
		syncFn  = func(ctx context.Context, cb SyncCB) error {
			_, err := cb(ctx, nil, nil)
			if err != nil {
				return err
			}
			return syncErr
		}
		updateFn = func(context.Context, []*ContainerUpdate) ([]*ContainerUpdate, error) {
			return nil, nil
		}
	)

	r, err := New("test", "0.0.1", syncFn, updateFn,
		WithPluginPath(t.TempDir()),
		WithDisabledExternalConnections(),
		WithBuiltinPlugins(&builtin.BuiltinPlugin{Index: "10", Base: "test"}),
	)
	require.NoError(t, err)

	syncErr = errors.New("synchronization failed")
	require.Error(t, r.startPlugins(), "startup with a failing synchronization")

	syncErr = nil
	require.NoError(t, r.startPlugins(), "startup after a failed one")
}

// A connection which NRI has accepted but which never registers must
// not outlive the runtime either.
func TestAcceptedConnectionIsClosedWithTheRuntime(t *testing.T) {
	var (
		syncFn = func(ctx context.Context, cb SyncCB) error {
			_, err := cb(ctx, nil, nil)
			return err
		}
		updateFn = func(context.Context, []*ContainerUpdate) ([]*ContainerUpdate, error) {
			return nil, nil
		}
	)

	// Avoid t.TempDir() to keep Unix socket paths below platform limits.
	dir, err := os.MkdirTemp("", "nri-")
	require.NoError(t, err)
	t.Cleanup(func() { os.RemoveAll(dir) })

	socket := filepath.Join(dir, "nri.sock")
	r, err := New("test", "0.0.1", syncFn, updateFn,
		WithSocketPath(socket),
		WithPluginPath(filepath.Join(dir, "plugins")),
	)
	require.NoError(t, err)
	require.NoError(t, r.Start())
	t.Cleanup(r.Stop)

	conn, err := net.Dial("unix", socket)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })

	// The plugin never registers, so wait for the accept itself.
	require.Eventually(t, func() bool {
		r.registry.Lock()
		defer r.registry.Unlock()
		return len(r.registry.accepted) == 1
	}, 2*time.Second, 10*time.Millisecond, "the accepted connection")

	r.Stop()

	// Closing it surfaces as EOF or as a reset, depending on which side
	// got there first. Either is fine. What must not happen is the read
	// running into its deadline on a connection still waiting to be
	// served.
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(2*time.Second)))
	_, err = conn.Read(make([]byte, 1))
	require.Error(t, err, "an accepted connection after the runtime stopped")
	require.NotErrorIs(t, err, os.ErrDeadlineExceeded,
		"the connection of a plugin which never registered")
}
