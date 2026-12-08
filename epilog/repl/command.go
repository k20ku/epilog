package repl

import (
	"errors"
	"fmt"

	"google.golang.org/protobuf/proto"
)

// RequestType represents multiple commands applied to the Raft's finite state-machine.
//
// Format of a raft log entry:
// 1 byte RequestType | protobuf message
//
// RequestTypes
//   - AppendRequest
type RequestType uint8

const (
	AppendRequestType RequestType = iota
)

func (t RequestType) String() string {
	switch t {
	case AppendRequestType:
		return "append-request"
	default:
		panic(fmt.Sprintf("unknown request type: %d", t))
	}
}

func EncodeCommand(t RequestType, msg proto.Message) ([]byte, error) {
	b, err := proto.Marshal(msg)
	if err != nil {
		return nil, fmt.Errorf("encode command %d: %w", t, err)
	}
	return append([]byte{byte(t)}, b...), nil
}

// DecodeCommand splits an entry into its type and payload.
// It does not interpret the payload: that depends on the type.
func DecodeCommand(data []byte) (RequestType, []byte, error) {
	if len(data) == 0 {
		return 0, nil, errors.New("decode command: empty entry")
	}
	return RequestType(data[0]), data[1:], nil
}
