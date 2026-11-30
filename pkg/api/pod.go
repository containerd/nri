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

package api

// GetEffectiveNamespace returns information about the given namespace of the
// pod, or nil if the runtime did not report that namespace.
func (x *PodSandbox) GetEffectiveNamespace(nsType string) *LinuxNamespaceInfo {
	return findNamespaceInfo(x.GetLinux().GetEffectiveNamespaces(), nsType)
}

// IsHostNetwork returns whether the pod uses the network namespace of the
// node, and whether the runtime reported it.
func (x *PodSandbox) IsHostNetwork() (bool, bool) {
	return isHostNamespace(x.GetEffectiveNamespace(NamespaceTypeNetwork))
}

// IsHostPid returns whether the pod uses the pid namespace of the node, and
// whether the runtime reported it.
func (x *PodSandbox) IsHostPid() (bool, bool) {
	return isHostNamespace(x.GetEffectiveNamespace(NamespaceTypePID))
}

// IsHostIpc returns whether the pod uses the ipc namespace of the node, and
// whether the runtime reported it.
func (x *PodSandbox) IsHostIpc() (bool, bool) {
	return isHostNamespace(x.GetEffectiveNamespace(NamespaceTypeIPC))
}

// IsHostUsers returns whether the pod uses the user namespace of the node,
// and whether the runtime reported it.
func (x *PodSandbox) IsHostUsers() (bool, bool) {
	return isHostNamespace(x.GetEffectiveNamespace(NamespaceTypeUser))
}
