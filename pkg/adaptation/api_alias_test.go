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

package adaptation_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	nri "github.com/containerd/nri/pkg/adaptation"
	"github.com/containerd/nri/pkg/api"
)

// A runtime builds NRI metadata from the aliases of this package, so the
// namespace types have to be reachable there.
func TestNamespaceAliases(t *testing.T) {
	pod := &nri.LinuxPodSandbox{
		EffectiveNamespaces: []*nri.LinuxNamespaceInfo{
			{
				Type: nri.NamespaceTypeNetwork,
				Mode: nri.NamespaceMode_NAMESPACE_NODE,
			},
			{
				Type:     nri.NamespaceTypePID,
				Mode:     nri.NamespaceMode_NAMESPACE_TARGET,
				TargetId: "ctr0",
			},
		},
		UidMappings: []*nri.LinuxIDMapping{
			{HostId: 65536, ContainerId: 0, Length: 65536},
		},
	}

	require.Equal(t, api.NamespaceMode_NAMESPACE_NODE, pod.EffectiveNamespaces[0].GetMode())
	require.Equal(t, api.NamespaceTypePID, pod.EffectiveNamespaces[1].GetType())
	require.Equal(t, uint32(65536), pod.UidMappings[0].GetLength())

	for _, tc := range []struct {
		aliased  nri.NamespaceMode
		expected api.NamespaceMode
	}{
		{nri.NamespaceMode_NAMESPACE_UNKNOWN, api.NamespaceMode_NAMESPACE_UNKNOWN},
		{nri.NamespaceMode_NAMESPACE_NODE, api.NamespaceMode_NAMESPACE_NODE},
		{nri.NamespaceMode_NAMESPACE_POD, api.NamespaceMode_NAMESPACE_POD},
		{nri.NamespaceMode_NAMESPACE_CONTAINER, api.NamespaceMode_NAMESPACE_CONTAINER},
		{nri.NamespaceMode_NAMESPACE_TARGET, api.NamespaceMode_NAMESPACE_TARGET},
	} {
		require.Equal(t, tc.expected, tc.aliased, "aliased mode %s", tc.expected)
	}

	for _, tc := range []struct {
		aliased  string
		expected string
	}{
		{nri.NamespaceTypeNetwork, api.NamespaceTypeNetwork},
		{nri.NamespaceTypePID, api.NamespaceTypePID},
		{nri.NamespaceTypeIPC, api.NamespaceTypeIPC},
		{nri.NamespaceTypeUTS, api.NamespaceTypeUTS},
		{nri.NamespaceTypeUser, api.NamespaceTypeUser},
		{nri.NamespaceTypeCgroup, api.NamespaceTypeCgroup},
		{nri.NamespaceTypeMount, api.NamespaceTypeMount},
		{nri.NamespaceTypeTime, api.NamespaceTypeTime},
	} {
		require.Equal(t, tc.expected, tc.aliased, "aliased namespace type %s", tc.expected)
	}
}
