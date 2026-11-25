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
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/containerd/nri/pkg/api"
	nrilog "github.com/containerd/nri/pkg/log"
)

// A status update can arrive after the connection it was sent on is
// gone and the plugin has reconnected. Such a status is not the status
// of the current connection and must not be recorded.
func TestStatusOfAClosedConnectionIsIgnored(t *testing.T) {
	var (
		ctx  = context.Background()
		stub = &stub{logger: nrilog.Get(), generation: 2}
		live = &api.UpdatePluginStatusRequest{
			Status: api.PluginStatus_PLUGIN_STATUS_LIVE,
			Reason: "test",
		}
	)

	_, err := stub.updatePluginStatus(ctx, live, 1)
	require.NoError(t, err)
	require.Equal(t, api.PluginStatus_PLUGIN_STATUS_UNKNOWN, stub.status,
		"a status from an earlier connection")

	_, err = stub.updatePluginStatus(ctx, live, 2)
	require.NoError(t, err)
	require.Equal(t, api.PluginStatus_PLUGIN_STATUS_LIVE, stub.status,
		"a status from the current connection")
}
