package membership_test

import (
	"flag"
	"testing"
	"time"

	"github.com/hashicorp/serf/serf"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var runParallel = flag.Bool("parallel-tests", false, "run the parallel cluster tests")

func testSkipUnlessParallel(t *testing.T) {
	t.Helper()
	if !*runParallel {
		t.Skip("parallel tests are skipped; use -parallel-tests to run them")
	}
}

// testForEachNode runs fn for every node as a parallel subtest.
// The wrapping group subtest makes forEachNode return only after
// all parallel subtests have finished, so code after the call
// can safely assume that the checks are done.
func testForEachNode(
	t *testing.T,
	nodes []*memberNode,
	fn func(t *testing.T, node *memberNode),
) {
	t.Helper()
	t.Run("nodes", func(t *testing.T) {
		for _, node := range nodes {
			t.Run(node.name, func(t *testing.T) {
				t.Parallel()
				fn(t, node)
			})
		}
	})
}

func TestSerfMembership_JoinEvents_Parallel(t *testing.T) {
	testSkipUnlessParallel(t)
	nodes := testNewCluster(t, 3)
	testForEachNode(t, nodes, func(t *testing.T, node *memberNode) {
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			assert.Len(c, node.repo.joins, len(nodes), "num of join events")
			assert.Len(c, node.repo.leaves, 0, "num of leave events")
		}, eventually, tick, "unexpected events")
	})
}

func TestSerfMembership_LeaveStatus_Parallel(t *testing.T) {
	testSkipUnlessParallel(t)
	nodes := testNewCluster(t, 5)
	left, observers := testLeaveLastNode(t, nodes)

	testForEachNode(t, observers, func(t *testing.T, node *memberNode) {
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			assert.Equal(c, serf.StatusLeft, findStatus(node, left.name))
			// A node that left stays in the member list as StatusLeft.
			assert.Len(c, node.membership.Members(), len(nodes))
		}, eventually, tick, "%s is not StatusLeft", left.name)
	})
}

func TestSerfMembership_LeaveEvents_Parallel(t *testing.T) {
	testSkipUnlessParallel(t)
	nodes := testNewCluster(t, 3)
	left, observers := testLeaveLastNode(t, nodes)

	testForEachNode(t, observers, func(t *testing.T, node *memberNode) {
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			assert.Len(c, node.repo.leaves, 1, "num of leave events")
			assert.Len(c, node.repo.joins, len(nodes), "num of join events")
		}, eventually, tick, "unexpected events")

		// Each node owns its channel, so reading here does not race
		// with other subtests. The timeout makes a missing event fail
		// instead of hanging.
		select {
		case got := <-node.repo.leaves:
			require.Equal(t, left.name, got, "wrong node left")
		case <-time.After(eventually):
			require.FailNow(t, "timed out waiting for leave event")
		}
	})
}
