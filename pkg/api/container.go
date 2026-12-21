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

import "time"

// GetCreatedAtTime returns the time the container was created at as time.Time.
func (x *Container) GetCreatedAtTime() time.Time {
	t := time.Time{}
	if x != nil {
		return t.Add(time.Duration(x.CreatedAt) * time.Nanosecond)
	}
	return t
}

// GetStartedAtTime returns the time the container was started at as time.Time.
func (x *Container) GetStartedAtTime() time.Time {
	t := time.Time{}
	if x != nil {
		return t.Add(time.Duration(x.StartedAt) * time.Nanosecond)
	}
	return t
}

// GetFinishedAtTime returns the time the container was finished at as time.Time.
func (x *Container) GetFinishedAtTime() time.Time {
	t := time.Time{}
	if x != nil {
		return t.Add(time.Duration(x.FinishedAt) * time.Nanosecond)
	}
	return t
}

// GetEffectiveNamespace returns information about the given namespace of the
// container, or nil if the runtime did not report that namespace.
func (x *Container) GetEffectiveNamespace(nsType string) *LinuxNamespaceInfo {
	return findNamespaceInfo(x.GetLinux().GetEffectiveNamespaces(), nsType)
}

// IsHostNetwork returns whether the container uses the network namespace of
// the node, and whether the runtime reported it.
func (x *Container) IsHostNetwork() (bool, bool) {
	return isHostNamespace(x.GetEffectiveNamespace(NamespaceTypeNetwork))
}

// IsHostPid returns whether the container uses the pid namespace of the
// node, and whether the runtime reported it.
func (x *Container) IsHostPid() (bool, bool) {
	return isHostNamespace(x.GetEffectiveNamespace(NamespaceTypePID))
}

// IsHostIpc returns whether the container uses the ipc namespace of the
// node, and whether the runtime reported it.
func (x *Container) IsHostIpc() (bool, bool) {
	return isHostNamespace(x.GetEffectiveNamespace(NamespaceTypeIPC))
}

// IsHostUsers returns whether the container uses the user namespace of the
// node, and whether the runtime reported it.
func (x *Container) IsHostUsers() (bool, bool) {
	return isHostNamespace(x.GetEffectiveNamespace(NamespaceTypeUser))
}

// IsHostCgroup returns whether the container uses the cgroup namespace of
// the node, and whether the runtime reported it.
func (x *Container) IsHostCgroup() (bool, bool) {
	return isHostNamespace(x.GetEffectiveNamespace(NamespaceTypeCgroup))
}
