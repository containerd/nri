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
	"errors"
	"fmt"
	"slices"
	"sync"
)

// registry tracks registered plugins by their indexed name. A name has
// at most one live plugin, the instance which gets relayed requests and
// events. Another instance of the same name replaces it once that
// instance has synchronized. A replaced instance is retired: it is taken
// out of the request and validator paths, but stays connected. A name
// keeps at most maxRetired retired plugins, the ones retired most recently.
type registry struct {
	sync.Mutex
	live       map[string]*plugin   // live plugin of each name
	pending    map[string]*plugin   // claimed, not committed yet
	accepted   map[*plugin]struct{} // connected, with or without a name yet
	retired    map[string][]*plugin // retired plugins of each name, oldest first
	maxRetired int
	stopped    bool // no more claims or commits
}

// newRegistry returns an empty plugin registry.
func newRegistry(maxRetired int) *registry {
	return &registry{
		live:       make(map[string]*plugin),
		pending:    make(map[string]*plugin),
		accepted:   make(map[*plugin]struct{}),
		retired:    make(map[string][]*plugin),
		maxRetired: maxRetired,
	}
}

// Accept records a plugin which has connected but has not registered
// yet. It fails once the registry is stopped.
func (reg *registry) Accept(p *plugin) error {
	reg.Lock()
	defer reg.Unlock()

	if reg.stopped {
		return errors.New("cannot accept a plugin, NRI is stopping")
	}

	reg.accepted[p] = struct{}{}

	return nil
}

// Claim records a plugin as the pending registration of its name. It
// fails if another instance of that name is already being registered, or
// if the plugin is not allowed to displace the live instance.
func (reg *registry) Claim(p *plugin) error {
	reg.Lock()
	defer reg.Unlock()

	name := p.name()
	if reg.stopped {
		return fmt.Errorf("cannot register plugin %q, NRI is stopping", name)
	}

	if other, ok := reg.pending[name]; ok && other != p {
		return fmt.Errorf("another registration of plugin %q (%s) is in progress",
			name, other.origin)
	}

	if live, ok := reg.live[name]; ok && live != p {
		if err := mayDisplace(live, p); err != nil {
			return err
		}
	}

	reg.pending[name] = p
	return nil
}

// mayDisplace returns an error if a plugin is not allowed to take over
// the name of the live instance.
func mayDisplace(live, p *plugin) error {
	if p.origin == originExternal && live.origin != originExternal {
		return fmt.Errorf("plugin %q is %s, an external plugin cannot displace it",
			live.name(), live.origin)
	}

	return nil
}

// Commit makes a claimed plugin the live one of its name. It returns the
// instance it replaced, if there was one, and the retired instances of the
// name which are beyond the retired limit. It fails if the plugin lost its
// claim, which happens if the plugin goes away while it registers.
func (reg *registry) Commit(p *plugin) (*plugin, []*plugin, error) {
	reg.Lock()
	defer reg.Unlock()

	name := p.name()
	if reg.stopped {
		return nil, nil, fmt.Errorf("cannot activate plugin %q, NRI is stopping", name)
	}
	if reg.pending[name] != p {
		return nil, nil, fmt.Errorf("plugin %q lost its claim on the name", name)
	}

	delete(reg.pending, name)

	replaced := reg.live[name]
	reg.live[name] = p

	if replaced == nil || replaced == p {
		return nil, nil, nil
	}

	retired := append(reg.retired[name], replaced)

	// Keep the plugins retired most recently, give up the rest. Retiring
	// order decides, so this needs no clock.
	var expired []*plugin
	if excess := len(retired) - reg.maxRetired; excess > 0 {
		expired = retired[:excess:excess]
		retired = retired[excess:]
	}
	reg.retired[name] = retired

	return replaced, expired, nil
}

// Release drops a plugin's claim on its name, pending or committed.
func (reg *registry) Release(p *plugin) {
	reg.Lock()
	defer reg.Unlock()

	delete(reg.accepted, p)

	name := p.name()
	if reg.pending[name] == p {
		delete(reg.pending, name)
	}

	// Check identity before dropping the live entry: a retired instance
	// going away must not take its replacement out of service.
	if reg.live[name] == p {
		delete(reg.live, name)
	}

	if retired, ok := reg.retired[name]; ok {
		retired = slices.DeleteFunc(retired, func(o *plugin) bool { return o == p })
		if len(retired) == 0 {
			delete(reg.retired, name)
		} else {
			reg.retired[name] = retired
		}
	}
}

// Stop empties the registry and refuses later claims and commits. It
// returns every plugin it dropped, including the ones which were still
// registering.
func (reg *registry) Stop() []*plugin {
	reg.Lock()
	defer reg.Unlock()

	var plugins []*plugin
	for p := range reg.accepted {
		plugins = append(plugins, p)
	}
	for _, p := range reg.live {
		plugins = append(plugins, p)
	}
	for _, retired := range reg.retired {
		plugins = append(plugins, retired...)
	}

	reg.accepted = make(map[*plugin]struct{})
	reg.pending = make(map[string]*plugin)
	reg.live = make(map[string]*plugin)
	reg.retired = make(map[string][]*plugin)
	reg.stopped = true

	return plugins
}

// Stopped returns true if the registry was stopped.
func (reg *registry) Stopped() bool {
	reg.Lock()
	defer reg.Unlock()

	return reg.stopped
}

// Get returns the live plugin of an indexed name, or nil if it has none.
func (reg *registry) Get(idx, base string) *plugin {
	reg.Lock()
	defer reg.Unlock()

	return reg.live[idx+"-"+base]
}
