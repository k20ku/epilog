package membership

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/hashicorp/serf/serf"
	"github.com/k20ku/epilog/util"
)

const (
	M_RPC_ADDR = "rpc_addr"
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
}

type SerfMembership struct {
	Config
	handler    Handler
	serf       *serf.Serf
	serfConfig *serf.Config
	events     chan serf.Event
	// closed on shutdown to stop the event loop
	// closing events raise race condition
	done      chan struct{}
	logger    *slog.Logger
	closeOnce sync.Once
}

func NewSerfMembership(config Config, handler Handler, logger *slog.Logger) (*SerfMembership, error) {
	var err error

	if logger == nil {
		logger = slog.Default().WithGroup("membership")
	}

	// serf config
	serfConfig := serf.DefaultConfig()

	serfConfig.NodeName = config.NodeName

	var addr *net.TCPAddr
	addr, err = net.ResolveTCPAddr("tcp", config.BindAddr)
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

	tags := make(map[string]string, len(config.Tags))
	for tag, val := range config.Tags {
		tags[string(tag)] = val
	}
	serfConfig.Tags = tags

	events := make(chan serf.Event, 256)
	serfConfig.EventCh = events

	serfConfig.Init()
	done := make(chan struct{})

	m := &SerfMembership{
		Config:     config,
		serfConfig: serfConfig,
		handler:    handler,
		logger:     logger,
		events:     events,
		done:       done,
	}
	return m, nil
}

// Start starts gossip and event loop.
func (m *SerfMembership) Start() error {
	var errs []error
	// start serf gossip
	var _serf *serf.Serf
	_serf, err := serf.Create(m.serfConfig)
	if err != nil {
		return fmt.Errorf("create serf: %w", err)
	}
	m.serf = _serf

	go m.StartEventloop()

	if len(m.StartJoinAddrs) > 0 {
		if _, err := m.serf.Join(m.StartJoinAddrs, true); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		errs = append(errs,
			fmt.Errorf(
				"%s start membership: %w", m.NodeName,
				m.Shutdown(),
			),
		)
	}

	return errors.Join(errs...)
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

func (m *SerfMembership) StartEventloop() {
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
			m.HandleEvents(e)
			q.Done(e)
		}
	}()
}

func (m *SerfMembership) HandleEvents(e serf.Event) {
	switch e.EventType() {
	case serf.EventMemberJoin:
		m.handleMemberJoin(e)

	case serf.EventMemberLeave:
		m.handleMemberLeave(e)

	case serf.EventMemberFailed:
		m.handleMemberFailed(e)
	}
}

func (m *SerfMembership) handleMemberJoin(e serf.Event) {
	memberEvent, ok := e.(serf.MemberEvent)
	if !ok {
		return
	}
	for _, member := range memberEvent.Members {
		if m.isLocal(member) {
			continue
		}
		if err := m.handler.Join(MemberFromSerf(member)); err != nil {
			m.logError(err, "failed to join", member)
		}
		m.logDebug("handleJoin", member)
	}
}

func (m *SerfMembership) handleMemberLeave(e serf.Event) {
	memberEvent, ok := e.(serf.MemberEvent)
	if !ok {
		return
	}
	for _, member := range memberEvent.Members {
		if m.isLocal(member) {
			continue
		}
		if err := m.handler.Leave(MemberFromSerf(member)); err != nil {
			m.logError(err, "failed to leave", member)
		}
		m.logDebug("handleLeave", member)
	}
}

func (m *SerfMembership) handleMemberFailed(e serf.Event) {
	memberEvent, ok := e.(serf.MemberEvent)
	if !ok {
		return
	}
	for _, member := range memberEvent.Members {
		if m.isLocal(member) {
			continue
		}
		if err := m.handler.Failed(MemberFromSerf(member)); err != nil {
			m.logError(err, "failed to leave", member)
		}
		m.logDebug("handleFailed", member)
	}
}

func (m *SerfMembership) isLocal(member serf.Member) bool {
	return m.NodeName == member.Name
}

func (m *SerfMembership) Members() []serf.Member {
	return m.serf.Members()
}

// Leave gracefully exits SerfMembership.
// It is safe to call this multiple times.
func (m *SerfMembership) Leave() error {
	return m.serf.Leave()
}

func (m *SerfMembership) logError(err error, msg string, member serf.Member) {
	m.logger.Error(
		msg,
		slog.String("local", m.NodeName),
		slog.String("name", member.Name),
		slog.String(M_RPC_ADDR, member.Tags[M_RPC_ADDR]),
		slog.String("error", err.Error()),
	)
}

func (m *SerfMembership) logDebug(msg string, member serf.Member) {
	m.logger.Debug(
		msg,
		slog.String("local", m.NodeName),
		slog.String("name", member.Name),
		slog.String(M_RPC_ADDR, member.Tags[M_RPC_ADDR]),
	)
}

func MemberFromSerf(member serf.Member) Member {
	return Member{
		Name: member.Name,
		Addr: member.Addr,
		Port: member.Port,
		Tags: member.Tags,
	}
}
