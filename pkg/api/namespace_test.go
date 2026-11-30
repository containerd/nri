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

func TestNamespaceConstructors(t *testing.T) {
	join := api.JoinNamespace(api.NamespaceTypeNetwork, "/run/netns/x")
	require.Equal(t, &api.LinuxNamespace{Type: "network", Path: "/run/netns/x"}, join)
	require.True(t, join.IsJoined())
	require.False(t, join.IsUnshared())

	unshare := api.UnshareNamespace(api.NamespaceTypePID)
	require.Equal(t, &api.LinuxNamespace{Type: "pid"}, unshare)
	require.True(t, unshare.IsUnshared())
	require.False(t, unshare.IsJoined())

	var nilNamespace *api.LinuxNamespace
	require.False(t, nilNamespace.IsUnshared())
	require.False(t, nilNamespace.IsJoined())
}

func TestFindNamespace(t *testing.T) {
	nss := []*api.LinuxNamespace{
		nil,
		{Type: api.NamespaceTypeIPC, Path: "/proc/1/ns/ipc"},
		{Type: api.NamespaceTypeNetwork, Path: "/run/netns/x"},
	}

	found := api.FindNamespace(nss, api.NamespaceTypeNetwork)
	require.Equal(t, "/run/netns/x", found.GetPath())
	require.False(t, api.InheritsRuntimeNamespace(nss, api.NamespaceTypeNetwork))

	for _, tc := range []struct {
		name   string
		nss    []*api.LinuxNamespace
		nsType string
	}{
		{"missing type", nss, api.NamespaceTypePID},
		{"nil slice", nil, api.NamespaceTypeNetwork},
		{"empty slice", []*api.LinuxNamespace{}, api.NamespaceTypeNetwork},
		{"abbreviated name", nss, "net"},
		{"empty name", nss, ""},
		{"wrong case", nss, "NETWORK"},
		{"only a nil entry", []*api.LinuxNamespace{nil}, api.NamespaceTypeNetwork},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Nil(t, api.FindNamespace(tc.nss, tc.nsType))
			require.Equal(t, "", api.FindNamespace(tc.nss, tc.nsType).GetPath())
			require.True(t, api.InheritsRuntimeNamespace(tc.nss, tc.nsType))
		})
	}
}

func TestAdjustmentNamespaceHelpers(t *testing.T) {
	adjust := &api.ContainerAdjustment{}
	adjust.JoinNamespace(api.NamespaceTypeNetwork, "/run/netns/x")
	adjust.UnshareNamespace(api.NamespaceTypePID)
	adjust.RemoveNamespace(&api.LinuxNamespace{Type: api.NamespaceTypeIPC})

	require.Equal(t, []*api.LinuxNamespace{
		api.JoinNamespace(api.NamespaceTypeNetwork, "/run/netns/x"),
		api.UnshareNamespace(api.NamespaceTypePID),
		{Type: api.MarkForRemoval(api.NamespaceTypeIPC)},
	}, adjust.GetLinux().GetNamespaces())
}

func TestNamespaceModeZeroValue(t *testing.T) {
	require.Equal(t, api.NamespaceMode_NAMESPACE_UNKNOWN, api.NamespaceMode(0),
		"an unset namespace mode must not decode as a real mode")
}

func TestNamespaceInfoPredicates(t *testing.T) {
	// 5 is a mode a newer runtime may send and this build does not know.
	const unknownToThisBuild = api.NamespaceMode(5)

	for _, tc := range []struct {
		name      string
		mode      api.NamespaceMode
		reported  bool
		host      bool
		podShared bool
		private   bool
		target    bool
	}{
		{name: "unknown", mode: api.NamespaceMode_NAMESPACE_UNKNOWN},
		{name: "node", mode: api.NamespaceMode_NAMESPACE_NODE, reported: true, host: true},
		{name: "pod", mode: api.NamespaceMode_NAMESPACE_POD, reported: true, podShared: true},
		{name: "container", mode: api.NamespaceMode_NAMESPACE_CONTAINER, reported: true, private: true},
		{name: "target", mode: api.NamespaceMode_NAMESPACE_TARGET, reported: true, target: true},
		{name: "mode this build does not know", mode: unknownToThisBuild, reported: true},
	} {
		for _, path := range []string{"", "/proc/1/ns/net"} {
			t.Run(tc.name+" path="+path, func(t *testing.T) {
				info := &api.LinuxNamespaceInfo{
					Type: api.NamespaceTypeNetwork,
					Path: path,
					Mode: tc.mode,
				}

				require.Equal(t, tc.reported, info.IsReported(), "IsReported")
				require.Equal(t, tc.host, info.IsHost(), "IsHost")
				require.Equal(t, tc.podShared, info.IsPodShared(), "IsPodShared")
				require.Equal(t, tc.private, info.IsPrivate(), "IsPrivate")
				require.Equal(t, tc.target, info.IsTarget(), "IsTarget")
			})
		}
	}

	t.Run("nil receiver", func(t *testing.T) {
		var info *api.LinuxNamespaceInfo

		require.False(t, info.IsReported())
		require.False(t, info.IsHost())
		require.False(t, info.IsPodShared())
		require.False(t, info.IsPrivate())
		require.False(t, info.IsTarget())
	})
}

func TestNamespaceInfoTargetID(t *testing.T) {
	info := &api.LinuxNamespaceInfo{
		Type:     api.NamespaceTypePID,
		Mode:     api.NamespaceMode_NAMESPACE_POD,
		TargetId: "ctr-0",
	}

	require.False(t, info.IsTarget(), "the mode alone decides IsTarget")
	require.Equal(t, "ctr-0", info.GetTargetId())

	info.Mode = api.NamespaceMode_NAMESPACE_TARGET
	require.True(t, info.IsTarget())
	require.Equal(t, "ctr-0", info.GetTargetId())
}

func TestEffectiveNamespacesAccessors(t *testing.T) {
	var (
		pod *api.PodSandbox
		ctr *api.Container
	)

	require.Nil(t, pod.GetLinux().GetEffectiveNamespaces())
	require.Nil(t, pod.GetLinux().GetUidMappings())
	require.Nil(t, pod.GetLinux().GetGidMappings())
	require.Nil(t, ctr.GetLinux().GetEffectiveNamespaces())
}
