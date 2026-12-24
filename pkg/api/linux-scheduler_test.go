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

func TestLinuxSchedulerPolicyConversion(t *testing.T) {
	policies := []struct {
		name     string
		policy   api.LinuxSchedulerPolicy
		oci      rspec.LinuxSchedulerPolicy
		expected int32
	}{
		{"SCHED_OTHER", api.LinuxSchedulerPolicy_SCHED_OTHER, rspec.SchedOther, 1},
		{"SCHED_FIFO", api.LinuxSchedulerPolicy_SCHED_FIFO, rspec.SchedFIFO, 2},
		{"SCHED_RR", api.LinuxSchedulerPolicy_SCHED_RR, rspec.SchedRR, 3},
		{"SCHED_BATCH", api.LinuxSchedulerPolicy_SCHED_BATCH, rspec.SchedBatch, 4},
		{"SCHED_ISO", api.LinuxSchedulerPolicy_SCHED_ISO, rspec.SchedISO, 5},
		{"SCHED_IDLE", api.LinuxSchedulerPolicy_SCHED_IDLE, rspec.SchedIdle, 6},
		{"SCHED_DEADLINE", api.LinuxSchedulerPolicy_SCHED_DEADLINE, rspec.SchedDeadline, 7},
		{"SCHED_EXT", api.LinuxSchedulerPolicy_SCHED_EXT, rspec.LinuxSchedulerPolicy("SCHED_EXT"), 8},
	}

	for _, tc := range policies {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.expected, int32(tc.policy), "NRI enum value")
			require.Equal(t, tc.policy, api.FromOCISchedulerPolicy(tc.oci), "OCI to NRI conversion")
			require.Equal(t, tc.oci, tc.policy.ToOCI(), "NRI to OCI conversion")
			require.Equal(t, tc.policy, api.FromOCISchedulerPolicy(tc.policy.ToOCI()), "NRI/OCI round-trip")
		})
	}

	t.Run("SCHED_NONE", func(t *testing.T) {
		require.Equal(t, api.LinuxSchedulerPolicy(0), api.LinuxSchedulerPolicy_SCHED_NONE)
		require.Equal(t, api.LinuxSchedulerPolicy_SCHED_NONE, api.FromOCISchedulerPolicy(""))
		require.Equal(t, rspec.LinuxSchedulerPolicy(""), api.LinuxSchedulerPolicy_SCHED_NONE.ToOCI())

		sch := &api.LinuxScheduler{Policy: api.LinuxSchedulerPolicy_SCHED_NONE}
		require.Nil(t, sch.ToOCI())
	})
}

func TestLinuxSchedulerRoundTrip(t *testing.T) {
	oci := &rspec.Scheduler{
		Policy:   rspec.LinuxSchedulerPolicy("SCHED_EXT"),
		Nice:     7,
		Priority: 13,
		Flags: []rspec.LinuxSchedulerFlag{
			rspec.SchedFlagResetOnFork,
			rspec.SchedFlagUtilClampMin,
		},
		Runtime:  1000,
		Deadline: 2000,
		Period:   3000,
	}

	sch := api.FromOCILinuxScheduler(oci)
	require.NotNil(t, sch)
	require.Equal(t, api.LinuxSchedulerPolicy_SCHED_EXT, sch.Policy)
	require.Equal(t, oci, sch.ToOCI())
	require.Equal(t, oci, api.FromOCILinuxScheduler(oci).ToOCI())
}
