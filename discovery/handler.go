package discovery

type Handler interface {
	Join(Member) error
	Leave(Member) error
	Failed(Member) error
}
