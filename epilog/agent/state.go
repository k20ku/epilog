package agent

type LocalState int

const (
	StateNew LocalState = iota
	StateStarted
	StateStopped
)
