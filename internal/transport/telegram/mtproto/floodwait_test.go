package mtproto

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tgerr"
)

type invokerFunc func(ctx context.Context, input bin.Encoder, output bin.Decoder) error

func (f invokerFunc) Invoke(ctx context.Context, input bin.Encoder, output bin.Decoder) error {
	return f(ctx, input, output)
}

func TestFloodWaitMiddlewareRetriesAfterWaiting(t *testing.T) {
	t.Parallel()

	calls := 0
	next := invokerFunc(func(context.Context, bin.Encoder, bin.Decoder) error {
		calls++
		if calls < 3 {
			return tgerr.New(420, "FLOOD_WAIT_50")
		}
		return nil
	})
	var slept []time.Duration
	sleep := func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		return nil
	}

	if err := floodWaitMiddleware(sleep).Handle(next).Invoke(t.Context(), nil, nil); err != nil {
		t.Fatalf("Invoke() error = %v", err)
	}
	if calls != 3 {
		t.Fatalf("calls = %d, want 3", calls)
	}
	if len(slept) != 2 || slept[0] != 51*time.Second {
		t.Fatalf("slept = %v, want two waits of 51s", slept)
	}
}

func TestFloodWaitMiddlewareReturnsLongWaitsAndOtherErrors(t *testing.T) {
	t.Parallel()

	sleep := func(context.Context, time.Duration) error {
		t.Fatal("sleep called, want immediate return")
		return nil
	}
	for name, callErr := range map[string]error{
		"long flood wait": tgerr.New(420, "FLOOD_WAIT_600"),
		"other error":     tgerr.New(400, "CHANNEL_PRIVATE"),
	} {
		calls := 0
		next := invokerFunc(func(context.Context, bin.Encoder, bin.Decoder) error {
			calls++
			return callErr
		})
		err := floodWaitMiddleware(sleep).Handle(next).Invoke(t.Context(), nil, nil)
		if !errors.Is(err, callErr) || calls != 1 {
			t.Fatalf("%s: err = %v calls = %d, want original error after one call", name, err, calls)
		}
	}
}

func TestFloodWaitMiddlewareStopsWhenContextEnds(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	next := invokerFunc(func(context.Context, bin.Encoder, bin.Decoder) error {
		return tgerr.New(420, "FLOOD_WAIT_5")
	})
	if err := floodWaitMiddleware(sleepContext).Handle(next).Invoke(ctx, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("Invoke() error = %v, want context.Canceled", err)
	}
}
