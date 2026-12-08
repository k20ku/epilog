package membership_test

import (
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/consul/sdk/v2/freeport"
	"github.com/hashicorp/serf/serf"
	. "github.com/k20ku/epilog/epilog/membership"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type memberRepo struct {
	joins  chan map[string]string
	leaves chan string
}

// newMemberRepo creates a repo whose channels hold up to size events.
// Use a size larger than the expected number of events, so that
// unexpected extra events show up in len() instead of being dropped.
func newMemberRepo(size int) *memberRepo {
	return &memberRepo{
		joins:  make(chan map[string]string, size),
		leaves: make(chan string, size),
	}
}

func (h *memberRepo) HandleSerfEvent(e serf.Event) {
	switch e.EventType() {
	case serf.EventMemberJoin:
		h.addToJoins(e.(serf.MemberEvent))
	case serf.EventMemberLeave:
		h.addToLeaves(e.(serf.MemberEvent))
	}
}

func (h *memberRepo) addToJoins(me serf.MemberEvent) {
	for _, m := range me.Members {
		// Non-blocking send: never stall serf's event goroutine,
		// even if events arrive during shutdown.
		select {
		case h.joins <- map[string]string{
			"id":   m.Name,
			"addr": m.Addr.String(),
		}:
		default:
		}
	}
}

func (h *memberRepo) addToLeaves(me serf.MemberEvent) error {
	for _, m := range me.Members {
		select {
		case h.leaves <- m.Name:
		default:
		}
	}
	return nil
}

const testLeavePropagateDelay = 200 * time.Millisecond

type memberNode struct {
	repo       *memberRepo
	membership *SerfMembership
	name       string
	addr       string
	leader     bool
}

func newMemberNode(
	name string,
	addr string,
	leader bool,
	leaderAddr string,
	repoSize int,
) (*memberNode, error) {
	config := Config{
		NodeName: name,
		BindAddr: addr,
		Tags: map[string]string{
			RPC_ADDR: addr,
		},
		LeavePropagateDelay: testLeavePropagateDelay,
		LogOutput:           LogFilter(),
	}
	// all other than leader nodes join the leader.
	if !leader {
		config.StartJoinAddrs = []string{leaderAddr}
	}

	repo := newMemberRepo(repoSize)
	m, err := NewSerfMembership(
		config,
		repo.HandleSerfEvent,
		nil,
	)
	if err != nil {
		return nil, fmt.Errorf("new member node %s: %w", name, err)
	}
	return &memberNode{
		repo:       repo,
		membership: m,
		name:       name,
		addr:       addr,
		leader:     leader,
	}, nil
}

func (mn *memberNode) Shutdown() error {
	// Do not close the repo channels here: serf's event goroutine may still
	// be delivering events after Shutdown returns, and sending on a closed
	// channel races with (or panics on) the close.
	if err := mn.membership.Shutdown(); err != nil {
		return fmt.Errorf("memberNode-%s shutdown: %w", mn.name, err)
	}
	return nil
}

func testMemberNodes(t *testing.T, n int, leaderID int) []*memberNode {
	t.Helper()

	require.Condition(t, func() bool { return 0 <= leaderID && leaderID < n })
	// Each node sees up to n join events and n leave events in normal
	// operation. Double it so that extra events remain visible in len().
	repoSize := 2 * n

	host := "127.0.0.1"
	ports := freeport.GetN(t, n)
	addrs := make([]string, n)
	for i := range addrs {
		addrs[i] = net.JoinHostPort(host, fmt.Sprintf("%d", ports[i]))
	}
	leaderAddr := addrs[leaderID]

	nodes := make([]*memberNode, n)
	// Shut down all nodes concurrently: each Shutdown waits for the leave
	// propagation delay, so doing it serially costs n times as much.
	t.Cleanup(func() {
		var wg sync.WaitGroup
		for _, node := range nodes {
			if node == nil {
				continue // start failed before this node was created
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = node.Shutdown()
			}()
		}
		wg.Wait()
	})
	start := func(i int) {
		name := fmt.Sprintf("node%d", i)
		node, err := newMemberNode(name, addrs[i], i == leaderID, leaderAddr, repoSize)
		require.NoErrorf(t, err, "new member node %s", name)
		nodes[i] = node
	}
	// Start the leader first so that the other nodes can join it.
	start(leaderID)
	for i := range nodes {
		if i != leaderID {
			start(i)
		}
	}
	return nodes
}

const (
	leaderID   = 0
	eventually = 3000 * time.Millisecond
	tick       = 200 * time.Millisecond
)

// testNewCluster starts n nodes; node0 is the leader.
func testNewCluster(t *testing.T, n int) []*memberNode {
	t.Helper()
	return testMemberNodes(t, n, leaderID)
}

// testRequireAllJoined waits until every node sees the whole cluster.
func testRequireAllJoined(t *testing.T, nodes []*memberNode) {
	t.Helper()
	for _, node := range nodes {
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			assert.Len(c, node.membership.Members(), len(nodes))
		}, eventually, tick, "%s: not all members joined", node.name)
	}
}

func findStatus(node *memberNode, name string) serf.MemberStatus {
	for _, mem := range node.membership.Members() {
		if mem.Name == name {
			return mem.Status
		}
	}
	return serf.StatusNone
}

// testLeaveLastNode makes the last node leave after the cluster has converged.
// It returns the node that left and the nodes that should observe it.
func testLeaveLastNode(t *testing.T, nodes []*memberNode) (*memberNode, []*memberNode) {
	t.Helper()
	testRequireAllJoined(t, nodes)

	left := nodes[len(nodes)-1]
	require.NoErrorf(t, left.membership.Leave(), "%s failed to leave", left.name)
	return left, nodes[:len(nodes)-1]
}

func TestSerfMembership_Members(t *testing.T) {
	nodes := testNewCluster(t, 3)
	testRequireAllJoined(t, nodes)
}

func TestSerfMembership_JoinEvents(t *testing.T) {
	nodes := testNewCluster(t, 3)
	for _, node := range nodes {
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			assert.Len(c, node.repo.joins, len(nodes), "num of join events")
			assert.Len(c, node.repo.leaves, 0, "num of leave events")
		}, eventually, tick, "%s: unexpected events", node.name)
	}
}

func TestSerfMembership_LeaveStatus(t *testing.T) {
	nodes := testNewCluster(t, 3)
	left, observers := testLeaveLastNode(t, nodes)

	for _, node := range observers {
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			assert.Equal(c, serf.StatusLeft, findStatus(node, left.name))
			// A node that left stays in the member list as StatusLeft.
			assert.Len(c, node.membership.Members(), len(nodes))
		}, eventually, tick, "%s: %s is not StatusLeft", node.name, left.name)
	}
}

func TestSerfMembership_LeaveEvents(t *testing.T) {
	nodes := testNewCluster(t, 3)
	left, observers := testLeaveLastNode(t, nodes)

	for _, node := range observers {
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			assert.Len(c, node.repo.leaves, 1, "num of leave events")
			assert.Len(c, node.repo.joins, len(nodes), "num of join events")
		}, eventually, tick, "%s: unexpected events", node.name)

		// Use a timeout so that a missing event fails instead of hanging.
		select {
		case got := <-node.repo.leaves:
			require.Equal(t, left.name, got, "%s: wrong node left", node.name)
		case <-time.After(eventually):
			require.FailNow(t, "timed out waiting for leave event", node.name)
		}
	}
}
