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

import (
	rspec "github.com/opencontainers/runtime-spec/specs-go"
)

// Linux namespace types, as used in the Type field of LinuxNamespace. The
// values come from the OCI runtime spec.
const (
	NamespaceTypeNetwork = string(rspec.NetworkNamespace)
	NamespaceTypePID     = string(rspec.PIDNamespace)
	NamespaceTypeIPC     = string(rspec.IPCNamespace)
	NamespaceTypeUTS     = string(rspec.UTSNamespace)
	NamespaceTypeUser    = string(rspec.UserNamespace)
	NamespaceTypeCgroup  = string(rspec.CgroupNamespace)
	NamespaceTypeMount   = string(rspec.MountNamespace)
	NamespaceTypeTime    = string(rspec.TimeNamespace)
)

// FromOCILinuxNamespaces returns a namespace slice from an OCI runtime Spec.
func FromOCILinuxNamespaces(o []rspec.LinuxNamespace) []*LinuxNamespace {
	var namespaces []*LinuxNamespace
	for _, ns := range o {
		namespaces = append(namespaces, &LinuxNamespace{
			Type: string(ns.Type),
			Path: ns.Path,
		})
	}
	return namespaces
}

// IsMarkedForRemoval checks if a LinuxNamespace is marked for removal.
func (n *LinuxNamespace) IsMarkedForRemoval() (string, bool) {
	return IsMarkedForRemoval(n.Type)
}

// IsReported returns true if the runtime reported a mode for the namespace.
// A mode this version of the API does not know counts as reported.
func (i *LinuxNamespaceInfo) IsReported() bool {
	return i.GetMode() != NamespaceMode_NAMESPACE_UNKNOWN
}

// IsHost returns true if the namespace is the namespace of the node.
func (i *LinuxNamespaceInfo) IsHost() bool {
	return i.GetMode() == NamespaceMode_NAMESPACE_NODE
}

// IsPodShared returns true if the namespace is the namespace of the pod.
func (i *LinuxNamespaceInfo) IsPodShared() bool {
	return i.GetMode() == NamespaceMode_NAMESPACE_POD
}

// IsPrivate returns true if the namespace is private to the container.
func (i *LinuxNamespaceInfo) IsPrivate() bool {
	return i.GetMode() == NamespaceMode_NAMESPACE_CONTAINER
}

// IsTarget returns true if the namespace is the namespace of another
// container. GetTargetId returns the id of that container.
func (i *LinuxNamespaceInfo) IsTarget() bool {
	return i.GetMode() == NamespaceMode_NAMESPACE_TARGET
}

// isHostNamespace returns whether the namespace is the namespace of the
// node, and whether the runtime reported it.
func isHostNamespace(i *LinuxNamespaceInfo) (bool, bool) {
	return i.IsHost(), i.IsReported()
}

// findNamespaceInfo returns the entry of the given type, or nil if the slice
// has no such entry.
func findNamespaceInfo(infos []*LinuxNamespaceInfo, nsType string) *LinuxNamespaceInfo {
	for _, i := range infos {
		if i != nil && i.GetType() == nsType {
			return i
		}
	}
	return nil
}

// JoinNamespace returns a namespace entry for joining the namespace at path.
func JoinNamespace(nsType, path string) *LinuxNamespace {
	return &LinuxNamespace{
		Type: nsType,
		Path: path,
	}
}

// UnshareNamespace returns a namespace entry for creating a new namespace of
// the given type.
func UnshareNamespace(nsType string) *LinuxNamespace {
	return &LinuxNamespace{
		Type: nsType,
	}
}

// IsUnshared returns true if the entry asks for a new namespace.
func (n *LinuxNamespace) IsUnshared() bool {
	if n == nil {
		return false
	}
	_, removed := n.IsMarkedForRemoval()
	return !removed && n.GetPath() == ""
}

// IsJoined returns true if the entry names a namespace to join.
func (n *LinuxNamespace) IsJoined() bool {
	return n.GetPath() != ""
}

// FindNamespace returns the entry of the given type, or nil if the slice has
// no such entry.
func FindNamespace(nss []*LinuxNamespace, nsType string) *LinuxNamespace {
	for _, ns := range nss {
		if ns != nil && ns.GetType() == nsType {
			return ns
		}
	}
	return nil
}

// InheritsRuntimeNamespace returns true if the slice has no entry of the
// given type. Such a container inherits the namespace of the runtime.
func InheritsRuntimeNamespace(nss []*LinuxNamespace, nsType string) bool {
	return FindNamespace(nss, nsType) == nil
}
