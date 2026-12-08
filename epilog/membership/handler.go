package membership

import "net"

type Member struct {
	Name string
	Addr net.IP
	Port uint16
	Tags map[string]string
}
type Handler interface {
	Join(Member) error
	Leave(Member) error
	Failed(Member) error
}
