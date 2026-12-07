package wal

// https://kafka.apache.org/44/implementation/message-format/

// RecordHeader is store's record header
type RecordHeader struct{}

// Record is store's record
type Record struct {
	header RecordHeader
}
