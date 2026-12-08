package membership

import "fmt"

type EventType int

const (
	EventMemberJoin EventType = iota
	EventMemberLeave
	EventMemberFailed
)

type Event interface {
	EventType() EventType
	String() string
}

func (t EventType) String() string {
	switch t {
	case EventMemberJoin:
		return "member-join"
	case EventMemberLeave:
		return "member-leave"
	case EventMemberFailed:
		return "member-failed"
	default:
		panic(fmt.Sprintf("unknown event type: %d", t))
	}
}

type MemberJoinEvent struct {
	Type   EventType
	Member Member
}

func (m MemberJoinEvent) EventType() EventType {
	return m.Type
}

func (m MemberJoinEvent) String() string {
	return m.Type.String()
}

type MemberLeaveEvent struct {
	Type   EventType
	Member Member
}

func (m MemberLeaveEvent) EventType() EventType {
	return m.Type
}

func (m MemberLeaveEvent) String() string {
	return m.Type.String()
}

type MemberFailedEvent struct {
	Type   EventType
	Member Member
}

func (m MemberFailedEvent) EventType() EventType {
	return m.Type
}

func (m MemberFailedEvent) String() string {
	return m.Type.String()
}
