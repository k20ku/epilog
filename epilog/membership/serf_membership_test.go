package membership_test

import (
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/hashicorp/consul/sdk/v2/freeport"
	"github.com/hashicorp/serf/serf"
	. "github.com/k20ku/epilog/epilog/membership"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSerfMembership(t *testing.T) {
	slog.SetLogLoggerLevel(slog.LevelDebug)
	n := 3
	// n copy of membership that exists in different nodes
	memberships := make([]*SerfMembership, n)
	leaderHandler := &handler{
		joins:  make(chan map[string]string, n),
		leaves: make(chan string, n),
	}
	ports := freeport.GetN(t, n)
	addrs := make([]string, n)
	for i, port := range ports {
		addrs[i] = fmt.Sprintf("%s:%d", "127.0.0.1", port)
	}
	leaderID := 0
	for id := range n {
		config := Config{
			NodeName: fmt.Sprintf("node%d", id),
			BindAddr: addrs[id],
			Tags: map[string]string{
				M_RPC_ADDR: addrs[id],
			},
		}
		if id != leaderID {
			config.StartJoinAddrs = []string{
				addrs[leaderID],
			}
		}
		noopHandler := &handler{} // nil channels: no recording

		var h Handler = noopHandler
		if id == leaderID {
			h = leaderHandler
		}
		m, err := NewSerfMembership(config, h, slog.Default().WithGroup("membership"))
		require.NoErrorf(t, err, "new membership at %s failed", config.NodeName)
		require.NoErrorf(t, m.Start(), "start membership at %s failed", config.NodeName)
		t.Cleanup(func() { _ = m.Shutdown() })
		memberships[id] = m
	}

	require.EventuallyWithT(t, func(c *assert.CollectT) {
		require.Equal(c,
			n, len(memberships[leaderID].Members()),
			"incollect num of all members",
		)
		require.Equal(c,
			n-1, len(leaderHandler.joins),
			"incollect num of joined members",
		)
		require.Equal(c,
			0,
			len(leaderHandler.leaves),
			"incollect num of left members",
		)
	}, 1500*time.Millisecond, 200*time.Millisecond)

	leftID := n - 1
	require.NoErrorf(t,
		memberships[leftID].Leave(),
		"node%d failed to leave",
		leftID,
	)
	findStatus := func(name string) serf.MemberStatus {
		for _, mem := range memberships[leaderID].Members() {
			if mem.Name == name {
				return mem.Status
			}
		}
		return serf.StatusNone
	}
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		require.Equalf(c,
			serf.StatusLeft,
			findStatus(fmt.Sprintf("node%d", leftID)),
			"node%d is not StatusLeft",
			leftID,
		)
		require.Equal(c,
			n, len(memberships[leaderID].Members()),
			"incollect num of all members",
		)
		require.Equal(c,
			n-1, len(leaderHandler.joins),
			"incollect num of joined members",
		)
		require.Equal(c,
			1,
			len(leaderHandler.leaves),
			"incollect num of left members",
		)
	}, 3000*time.Millisecond, 200*time.Millisecond)

	require.Equal(t,
		fmt.Sprintf("node%d", leftID),
		<-leaderHandler.leaves,
		"left id is incollect",
	)
}

var _ Handler = (*handler)(nil)

type handler struct {
	joins  chan map[string]string
	leaves chan string
}

func (h *handler) Join(m Member) error {
	if h.joins != nil {
		h.joins <- map[string]string{
			"id":   m.Name,
			"addr": m.Addr.String(),
		}
	}
	return nil
}

func (h *handler) Leave(m Member) error {
	if h.leaves != nil {
		h.leaves <- m.Name
	}
	return nil
}

func (h *handler) Failed(m Member) error {
	return nil
}
