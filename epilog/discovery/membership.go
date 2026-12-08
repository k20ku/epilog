package discovery

import "net"

type Member struct {
	Name string
	Addr net.IP
	Port uint16
	Tags map[string]string
}

type Membership interface {
	Events() <-chan Event
}
