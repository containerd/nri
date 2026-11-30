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

	"github.com/stretchr/testify/require"

	"github.com/containerd/nri/pkg/api"
)

func podWithNamespaces(infos ...*api.LinuxNamespaceInfo) *api.PodSandbox {
	return &api.PodSandbox{
		Linux: &api.LinuxPodSandbox{
			EffectiveNamespaces: infos,
		},
	}
}

func ctrWithNamespaces(infos ...*api.LinuxNamespaceInfo) *api.Container {
	return &api.Container{
		Linux: &api.LinuxContainer{
			EffectiveNamespaces: infos,
		},
	}
}

func namespaceInfo(nsType string, mode api.NamespaceMode) *api.LinuxNamespaceInfo {
	return &api.LinuxNamespaceInfo{
		Type: nsType,
		Mode: mode,
	}
}

func TestGetEffectiveNamespace(t *testing.T) {
	var (
		network = namespaceInfo(api.NamespaceTypeNetwork, api.NamespaceMode_NAMESPACE_NODE)
		ipc     = namespaceInfo(api.NamespaceTypeIPC, api.NamespaceMode_NAMESPACE_POD)
		dupe    = namespaceInfo(api.NamespaceTypeNetwork, api.NamespaceMode_NAMESPACE_POD)
	)

	t.Run("pod", func(t *testing.T) {
		pod := podWithNamespaces(nil, ipc, network)
		require.Same(t, network, pod.GetEffectiveNamespace(api.NamespaceTypeNetwork))
		require.Same(t, ipc, pod.GetEffectiveNamespace(api.NamespaceTypeIPC))

		require.Nil(t, pod.GetEffectiveNamespace(api.NamespaceTypePID), "missing type")
		require.Nil(t, pod.GetEffectiveNamespace("net"), "unrecognized spelling")
		require.Nil(t, podWithNamespaces().GetEffectiveNamespace(api.NamespaceTypeNetwork))
		require.Nil(t, (&api.PodSandbox{}).GetEffectiveNamespace(api.NamespaceTypeNetwork), "nil Linux")
		require.Nil(t, (*api.PodSandbox)(nil).GetEffectiveNamespace(api.NamespaceTypeNetwork), "nil pod")

		first := podWithNamespaces(network, dupe)
		require.Same(t, network, first.GetEffectiveNamespace(api.NamespaceTypeNetwork),
			"two entries of one type must resolve to the first")
	})

	t.Run("container", func(t *testing.T) {
		ctr := ctrWithNamespaces(nil, ipc, network)
		require.Same(t, network, ctr.GetEffectiveNamespace(api.NamespaceTypeNetwork))
		require.Same(t, ipc, ctr.GetEffectiveNamespace(api.NamespaceTypeIPC))

		require.Nil(t, ctr.GetEffectiveNamespace(api.NamespaceTypePID), "missing type")
		require.Nil(t, ctr.GetEffectiveNamespace("NETWORK"), "unrecognized spelling")
		require.Nil(t, ctrWithNamespaces().GetEffectiveNamespace(api.NamespaceTypeNetwork))
		require.Nil(t, (&api.Container{}).GetEffectiveNamespace(api.NamespaceTypeNetwork), "nil Linux")
		require.Nil(t, (*api.Container)(nil).GetEffectiveNamespace(api.NamespaceTypeNetwork), "nil container")

		first := ctrWithNamespaces(network, dupe)
		require.Same(t, network, first.GetEffectiveNamespace(api.NamespaceTypeNetwork),
			"two entries of one type must resolve to the first")
	})
}

func TestIsHostNamespacePredicates(t *testing.T) {
	modes := []struct {
		name     string
		mode     api.NamespaceMode
		host     bool
		reported bool
	}{
		{"node", api.NamespaceMode_NAMESPACE_NODE, true, true},
		{"pod", api.NamespaceMode_NAMESPACE_POD, false, true},
		{"container", api.NamespaceMode_NAMESPACE_CONTAINER, false, true},
		{"target", api.NamespaceMode_NAMESPACE_TARGET, false, true},
		{"unknown", api.NamespaceMode_NAMESPACE_UNKNOWN, false, false},
	}

	podPredicates := map[string]func(*api.PodSandbox) (bool, bool){
		api.NamespaceTypeNetwork: (*api.PodSandbox).IsHostNetwork,
		api.NamespaceTypePID:     (*api.PodSandbox).IsHostPid,
		api.NamespaceTypeIPC:     (*api.PodSandbox).IsHostIpc,
		api.NamespaceTypeUser:    (*api.PodSandbox).IsHostUsers,
	}
	ctrPredicates := map[string]func(*api.Container) (bool, bool){
		api.NamespaceTypeNetwork: (*api.Container).IsHostNetwork,
		api.NamespaceTypePID:     (*api.Container).IsHostPid,
		api.NamespaceTypeIPC:     (*api.Container).IsHostIpc,
		api.NamespaceTypeUser:    (*api.Container).IsHostUsers,
		api.NamespaceTypeCgroup:  (*api.Container).IsHostCgroup,
	}

	for nsType, predicate := range podPredicates {
		for _, m := range modes {
			t.Run("pod "+nsType+" "+m.name, func(t *testing.T) {
				host, reported := predicate(podWithNamespaces(namespaceInfo(nsType, m.mode)))
				require.Equal(t, m.host, host, "host")
				require.Equal(t, m.reported, reported, "reported")
			})
		}

		t.Run("pod "+nsType+" unreported", func(t *testing.T) {
			for _, pod := range []*api.PodSandbox{
				podWithNamespaces(namespaceInfo("other", api.NamespaceMode_NAMESPACE_NODE)),
				podWithNamespaces(),
				{},
				nil,
			} {
				host, reported := predicate(pod)
				require.False(t, host, "host")
				require.False(t, reported, "reported")
			}
		})
	}

	for nsType, predicate := range ctrPredicates {
		for _, m := range modes {
			t.Run("container "+nsType+" "+m.name, func(t *testing.T) {
				host, reported := predicate(ctrWithNamespaces(namespaceInfo(nsType, m.mode)))
				require.Equal(t, m.host, host, "host")
				require.Equal(t, m.reported, reported, "reported")
			})
		}

		t.Run("container "+nsType+" unreported", func(t *testing.T) {
			for _, ctr := range []*api.Container{
				ctrWithNamespaces(namespaceInfo("other", api.NamespaceMode_NAMESPACE_NODE)),
				ctrWithNamespaces(),
				{},
				nil,
			} {
				host, reported := predicate(ctr)
				require.False(t, host, "host")
				require.False(t, reported, "reported")
			}
		})
	}

	t.Run("reporting is per namespace", func(t *testing.T) {
		pod := podWithNamespaces(
			namespaceInfo(api.NamespaceTypeNetwork, api.NamespaceMode_NAMESPACE_NODE),
		)

		host, reported := pod.IsHostNetwork()
		require.True(t, host)
		require.True(t, reported)

		host, reported = pod.IsHostPid()
		require.False(t, host)
		require.False(t, reported, "an unreported namespace stays unreported in a populated pod")
	})
}
