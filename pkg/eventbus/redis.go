package eventbus

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

type Config struct {
	Address  string
	Password string
	DB       int
	Prefix   string
	MaxLen   int64
}

type Event struct {
	RunID    string
	Sequence int64
	Type     string
	DataJSON string
}

type RedisStreams struct {
	client *redis.Client
	prefix string
	maxLen int64
}

func NewRedisStreams(config Config) (*RedisStreams, error) {
	if strings.TrimSpace(config.Address) == "" {
		return nil, errors.New("Redis address is required")
	}
	prefix := config.Prefix
	if prefix == "" {
		prefix = "agent:run:"
	}
	client := redis.NewClient(&redis.Options{
		Addr: config.Address, Password: config.Password, DB: config.DB,
	})
	if err := client.Ping(context.Background()).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("connect Redis: %w", err)
	}
	return &RedisStreams{client: client, prefix: prefix, maxLen: config.MaxLen}, nil
}

func (b *RedisStreams) Publish(ctx context.Context, event Event) error {
	args := &redis.XAddArgs{
		Stream: b.streamKey(event.RunID),
		Values: map[string]any{
			"sequence": event.Sequence,
			"type":     event.Type,
			"data":     event.DataJSON,
		},
	}
	if b.maxLen > 0 {
		args.MaxLen = b.maxLen
		args.Approx = true
	}
	return b.client.XAdd(ctx, args).Err()
}

func (b *RedisStreams) Subscribe(
	ctx context.Context,
	runID string,
	afterSequence int64,
) (<-chan Event, <-chan error) {
	events := make(chan Event)
	streamErrors := make(chan error, 1)
	go func() {
		defer close(events)
		defer close(streamErrors)
		lastID := "0-0"
		for {
			result, err := b.client.XRead(ctx, &redis.XReadArgs{
				Streams: []string{b.streamKey(runID), lastID},
				Count:   100,
				Block:   2 * time.Second,
			}).Result()
			if err != nil {
				if errors.Is(err, redis.Nil) {
					continue
				}
				if ctx.Err() != nil {
					return
				}
				select {
				case streamErrors <- err:
				case <-ctx.Done():
				}
				return
			}
			for _, stream := range result {
				for _, message := range stream.Messages {
					lastID = message.ID
					sequence, _ := strconv.ParseInt(fmt.Sprint(message.Values["sequence"]), 10, 64)
					if sequence <= afterSequence {
						continue
					}
					select {
					case events <- Event{
						RunID: runID, Sequence: sequence,
						Type:     fmt.Sprint(message.Values["type"]),
						DataJSON: fmt.Sprint(message.Values["data"]),
					}:
					case <-ctx.Done():
						return
					}
				}
			}
		}
	}()
	return events, streamErrors
}

func (b *RedisStreams) Close() error {
	return b.client.Close()
}

func (b *RedisStreams) streamKey(runID string) string {
	return b.prefix + runID + ":events"
}
