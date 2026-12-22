package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/k20ku/epilog/epilog/log/wal"
	api "github.com/k20ku/epilog/gen/go/log/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var _ CommitLog = (*walCommitLog)(nil)

// CommitLog implementation by WAL log
type walCommitLog struct {
	l      *wal.Log
	logger *slog.Logger
}

func NewWalCommitLog(l *wal.Log, logger *slog.Logger) CommitLog {
	if l == nil {
		panic("server.NewWalCommitLog: wal.Log must not be nil")
	}
	if logger == nil {
		logger = slog.Default()
	}
	logger = logger.With(slog.String("component", "server"))
	return &walCommitLog{l: l, logger: logger}
}

func (wl *walCommitLog) Append(ctx context.Context, record *api.Record) (uint64, error) {
	return WalCommitLogAppend(ctx, wl.l, record, wl.logger)
}

func (wl *walCommitLog) Read(ctx context.Context, offset uint64) (*api.Record, error) {
	return WalCommitLogRead(ctx, wl.l, offset, wl.logger)
}

func WalCommitLogAppend(ctx context.Context, wl *wal.Log, record *api.Record, logger *slog.Logger) (uint64, error) {
	if logger == nil {
		logger = slog.Default()
	}
	logger = logger.With(slog.String("component", "server"))
	if wl == nil {
		panic(
			fmt.Sprintf(
				"server.WalCommitLogAppend: wl (%T) is nil; %s",
				(*wal.Log)(nil),
				"it must be initialized before use.",
			),
		)
	}
	offset, err := wl.Append(record)
	if err != nil {
		logger.ErrorContext(
			ctx,
			"failed to append record",
			slog.Any("record", record),
			slog.Any("error", err),
		)
		return offset, status.Error(codes.Internal, "producing record failed")
	}
	return offset, nil
}

func WalCommitLogRead(ctx context.Context, wl *wal.Log, offset uint64, logger *slog.Logger) (*api.Record, error) {
	if logger == nil {
		logger = slog.Default()
	}
	logger = logger.With(slog.String("component", "server"))
	if wl == nil {
		panic(
			fmt.Sprintf(
				"server.WalCommitLogRead: wl (%T) is nil; %s",
				(*wal.Log)(nil),
				"it must be initialized before use.",
			),
		)
	}
	record, err := wl.Read(offset)
	if err != nil {
		if outOfRangeErr, ok := errors.AsType[wal.ErrOffsetOutOfRange](err); ok {
			return nil, ErrOffsetOutOfRange{Offset: outOfRangeErr.Offset}
		}
		logger.ErrorContext(
			ctx,
			"failed to read record",
			slog.Uint64("offset", offset),
			slog.Any("error", err),
		)
		return nil, status.Error(codes.Internal, "Internal Server Error")
	}
	return record, nil
}
