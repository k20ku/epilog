package membership

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/hashicorp/serf/serf"
	"github.com/k20ku/epilog/util"
)

const (
	RPC_ADDR = "rpc_addr"
)

type Config struct {
	NodeName       string
	BindAddr       string
	Tags           map[string]string
	StartJoinAddrs []string

	// LeavePropagateDelay is for our leave (node dead) message to propagate
	// through the cluster. In particular, we want to stay up long enough to
	// service any probes from other nodes before they learn about us
	// leaving and stop probing. Otherwise, we risk getting node failures as
	// we leave.
	LeavePropagateDelay time.Duration
	// LogOutput receives serf and memberlist logs.
	// Nil keeps their defaults (os.Stderr).
	LogOutput io.Writer
}

type SerfMembership struct {
	Config
	eventHandler SerfEventHandler
	serf         *serf.Serf
	// NOTE: closing events raise race condition
	events chan serf.Event
	// closed on shutdown to stop the event loop
	done      chan struct{}
	logger    *slog.Logger
	closeOnce sync.Once
}

func NewSerfMembership(
	config Config,
	eventHandler SerfEventHandler,
	logger *slog.Logger,
) (*SerfMembership, error) {
	if eventHandler == nil {
		return nil, errors.New("event handler must not be nil")
	}

	if logger == nil {
		logger = slog.Default().WithGroup("membership")
	}

	// serf config
	serfConfig := serf.DefaultConfig()

	serfConfig.NodeName = config.NodeName

	addr, err := net.ResolveTCPAddr("tcp", config.BindAddr)
	if err != nil {
		return nil, fmt.Errorf("resolve addr=%s: %w", config.BindAddr, err)
	}
	serfConfig.MemberlistConfig.BindAddr = addr.IP.String()
	serfConfig.MemberlistConfig.BindPort = addr.Port
	if config.LeavePropagateDelay == 0 {
		serfConfig.LeavePropagateDelay = 200 * time.Millisecond
	} else {
		serfConfig.LeavePropagateDelay = config.LeavePropagateDelay
	}

	if config.LogOutput != nil {
		serfConfig.LogOutput = config.LogOutput
		serfConfig.MemberlistConfig.LogOutput = config.LogOutput
	}
	tags := make(map[string]string, len(config.Tags))
	for tag, val := range config.Tags {
		tags[string(tag)] = val
	}
	serfConfig.Tags = tags

	events := make(chan serf.Event, 256)
	serfConfig.EventCh = events

	serfConfig.Init()

	// start serf gossip
	s, err := serf.Create(serfConfig)
	if err != nil {
		return nil, fmt.Errorf("create serf: %w", err)
	}

	m := &SerfMembership{
		Config:       config,
		serf:         s,
		eventHandler: eventHandler,
		logger:       logger,
		events:       events,
		done:         make(chan struct{}),
	}

	m.serfEventHandler()

	if len(m.StartJoinAddrs) > 0 {
		if _, err := m.serf.Join(m.StartJoinAddrs, true); err != nil {
			// errors.Join drops the nil returned by a successful Shutdown.
			return nil, errors.Join(
				fmt.Errorf("%s join: %w", config.NodeName, err),
				m.Shutdown(),
			)
		}
	}
	return m, nil
}

// Leave gracefully exits SerfMembership.
// It is safe to call this multiple times.
func (m *SerfMembership) Leave() error {
	return m.serf.Leave()
}

// Shutdown gracefully this membership.
// It is safe to call this multiple times.
// Internally, Leave is called when this is called.
func (m *SerfMembership) Shutdown() error {
	var errs []error
	if err := m.Leave(); err != nil {
		errs = append(errs, err)
	}
	if err := m.serf.Shutdown(); err != nil {
		errs = append(errs, fmt.Errorf("%s shutdown serf: %w", m.NodeName, err))
	}
	m.closeOnce.Do(func() { close(m.done) })
	return errors.Join(errs...)
}

// https://github.com/hashicorp/nomad/blob/d7d6b9c2844222284be750cc647d8c363498c5b4/nomad/serf.go#L34
func (m *SerfMembership) serfEventHandler() {
	q := util.NewFIFOQueue[serf.Event]()
	// Receiver: moves serf event to queue
	go func() {
		defer q.ShutDown()
		for {
			select {
			case e := <-m.events:
				q.Add(e)
			case <-m.done:
				return
			}
		}
	}()

	// Worker: handle events
	go func() {
		for {
			e, shutdown := q.Get()
			if shutdown {
				return
			}
			m.eventHandler(e)
			q.Done(e)
		}
	}()
}

func (m *SerfMembership) IsLocal(member serf.Member) bool {
	return m.NodeName == member.Name
}

func (m *SerfMembership) Members() []serf.Member {
	return m.serf.Members()
}
