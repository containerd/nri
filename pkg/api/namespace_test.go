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

package api_test

import (
	"testing"

	rspec "github.com/opencontainers/runtime-spec/specs-go"
	"github.com/stretchr/testify/require"

	"github.com/containerd/nri/pkg/api"
)

func TestNamespaceTypeConstants(t *testing.T) {
	for _, tc := range []struct {
		name     string
		constant string
		expected string
	}{
		{"network", api.NamespaceTypeNetwork, string(rspec.NetworkNamespace)},
		{"pid", api.NamespaceTypePID, string(rspec.PIDNamespace)},
		{"ipc", api.NamespaceTypeIPC, string(rspec.IPCNamespace)},
		{"uts", api.NamespaceTypeUTS, string(rspec.UTSNamespace)},
		{"user", api.NamespaceTypeUser, string(rspec.UserNamespace)},
		{"cgroup", api.NamespaceTypeCgroup, string(rspec.CgroupNamespace)},
		{"mount", api.NamespaceTypeMount, string(rspec.MountNamespace)},
		{"time", api.NamespaceTypeTime, string(rspec.TimeNamespace)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.expected, tc.constant,
				"namespace type constant must match the OCI runtime spec")
		})
	}

	require.Equal(t, "network", api.NamespaceTypeNetwork,
		"the network namespace is spelled %q on the wire", "network")
}
