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

package stub

import (
	"net"
	"testing"

	nrilog "github.com/containerd/nri/pkg/log"
)

// Reproduces the disconnect-never-recovers bug: Start() sets started=true only
// as its last statement, so a failed register() calls close() while started is
// still false. Before the fix close() returned immediately and left the dead
// conn in place, which made connect() short-circuit ("Using given plugin
// connection") on every later reconnect and fail with "ttrpc: closed" forever.
func TestCloseClearsConnWhenNotStarted(t *testing.T) {
	local, remote := net.Pipe()
	defer local.Close()
	defer remote.Close()

	s := &stub{conn: local, started: false, logger: nrilog.Get()}

	s.close()

	if s.conn != nil {
		t.Fatal("close() left a stale conn behind while not started; " +
			"connect() would reuse it forever and never re-dial")
	}
}

// A stub that never connected must stay clean, and close() must not panic.
func TestCloseOnFreshStubIsNoop(t *testing.T) {
	s := &stub{logger: nrilog.Get()}
	s.close()
	if s.conn != nil {
		t.Fatal("conn should remain nil")
	}
}

// After close() the next connect() must actually dial instead of taking the
// "Using given plugin connection" short-circuit.
func TestConnectDialsAfterClose(t *testing.T) {
	local, remote := net.Pipe()
	defer remote.Close()

	dialed := false
	fresh, freshPeer := net.Pipe()
	defer fresh.Close()
	defer freshPeer.Close()

	s := &stub{
		conn:       local,
		started:    false,
		socketPath: "/run/nri/nri.sock",
		logger:     nrilog.Get(),
		dialer: func(string) (net.Conn, error) {
			dialed = true
			return fresh, nil
		},
	}

	s.close()
	if err := s.connect(); err != nil {
		t.Fatalf("connect() failed: %v", err)
	}
	if !dialed {
		t.Fatal("connect() did not dial; it short-circuited on the stale conn")
	}
	if s.conn != fresh {
		t.Fatal("connect() did not install the freshly dialed conn")
	}
}
