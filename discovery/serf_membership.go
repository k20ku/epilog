package discovery

import (
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"sync"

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
}

type SerfMembership struct {
	Config
	handler     Handler
	serf        *serf.Serf
	serfConfig  *serf.Config
	events      chan serf.Event
	logger      *slog.Logger
	closeEvents sync.Once
}

func NewSerfMembership(mconf Config, handler Handler, logger *slog.Logger) (*SerfMembership, error) {
	var err error

	if logger == nil {
		logger = slog.Default().WithGroup("membership")
	}

	// serf config
	sconf := serf.DefaultConfig()

	sconf.NodeName = mconf.NodeName

	var addr *net.TCPAddr
	addr, err = net.ResolveTCPAddr("tcp", mconf.BindAddr)
	if err != nil {
		return nil, fmt.Errorf("resolve addr=%s: %w", mconf.BindAddr, err)
	}
	sconf.MemberlistConfig.BindAddr = addr.IP.String()
	sconf.MemberlistConfig.BindPort = addr.Port

	tags := make(map[string]string, len(mconf.Tags))
	for tag, val := range mconf.Tags {
		tags[string(tag)] = val
	}
	sconf.Tags = tags

	events := make(chan serf.Event)
	sconf.EventCh = events
	defer func() {
		if err != nil {
			close(events)
		}
	}()

	sconf.Init()

	m := &SerfMembership{
		Config:     mconf,
		serfConfig: sconf,
		handler:    handler,
		logger:     logger,
		events:     events,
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
	// serfのEventChの消費者
	go m.StartEventloop()

	if len(m.StartJoinAddrs) > 0 {
		// serfのEventChの生産者
		if _, errJoin := m.serf.Join(m.StartJoinAddrs, true); errJoin != nil {
			errs = append(errs, errJoin)
		}
	}
	if len(errs) > 0 {
		errShutdown := m.Shutdown()
		errs = append(errs, errShutdown)
		return fmt.Errorf("start membership at %s: %w", m.NodeName, errors.Join(errs...))
	}

	return nil
}

// Shutdown gracefully this membership.
// It is safe to call this multiple times.
// Internally, Leave is called when this is called.
func (m *SerfMembership) Shutdown() error {
	if err := m.Leave(); err != nil {
		return fmt.Errorf("membership-%s shutdown: %w", m.NodeName, err)
	}
	if err := m.serf.Shutdown(); err != nil {
		return fmt.Errorf("membership-%s shutdown: %w", m.NodeName, err)
	}
	m.closeEvents.Do(func() { close(m.events) })
	return nil
}

func (m *SerfMembership) StartEventloop() {
	q := util.NewFIFOQueue[serf.Event]()
	// Reciever: moves serf event to queue
	go func() {
		defer q.ShutDown()
		for e := range m.events {
			q.Add(e)
		}
	}()

	// Worker: handle events
	go func() {
		e, shutdown := q.Get()
		if shutdown {
			return
		}
		log.Println("q.Get")
		m.HandleEvents(e)
		q.Done(e)
	}()
}

func (m *SerfMembership) HandleEvents(e serf.Event) {
	switch e.EventType() {
	case serf.EventMemberJoin:
		log.Println("EventJoin")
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
			return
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
			return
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
			return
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
		slog.String("name", member.Name),
		slog.String(M_RPC_ADDR, member.Tags[M_RPC_ADDR]),
		slog.String("error", err.Error()),
	)
}

func (m *SerfMembership) logDebug(msg string, member serf.Member) {
	m.logger.Debug(
		msg,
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
