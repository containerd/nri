//go:build linux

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

package generate

import (
	"fmt"
	"slices"
	"strings"

	"github.com/moby/sys/mountinfo"
)

func getPropagation(path string) (string, error) {
	mnt, err := mountinfo.MountOf(path)
	if err != nil {
		return "", err
	}

	if _, shared := mnt.PeerGroup(); shared {
		return "rshared", nil
	}
	if _, slave := mnt.Master(); slave {
		return "rslave", nil
	}

	return "", nil
}

func ensurePropagation(path string, accepted ...string) error {
	prop, err := getPropagation(path)
	if err != nil {
		return err
	}

	if slices.Contains(accepted, prop) {
		return nil
	}

	return fmt.Errorf("path %q mount propagation is %q, not %q",
		path, prop, strings.Join(accepted, " or "))
}
