package mtproto

import (
	"context"
	"fmt"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

const (
	// Waits longer than maxFloodWait are returned to the caller so a
	// background job does not stall for minutes on one call.
	maxFloodWait    = 90 * time.Second
	maxFloodRetries = 5
)

// floodWaitMiddleware retries calls that Telegram rejects with FLOOD_WAIT after
// sleeping for the requested duration. Member dumps resolve users one by one
// and routinely hit short flood waits that previously aborted the whole dump.
func floodWaitMiddleware(sleep func(context.Context, time.Duration) error) telegram.Middleware {
	return telegram.MiddlewareFunc(func(next tg.Invoker) telegram.InvokeFunc {
		return func(ctx context.Context, input bin.Encoder, output bin.Decoder) error {
			for attempt := 0; ; attempt++ {
				err := next.Invoke(ctx, input, output)
				wait, ok := tgerr.AsFloodWait(err)
				if err == nil {
					return nil
				}
				if !ok || attempt >= maxFloodRetries || wait > maxFloodWait {
					return fmt.Errorf("mtproto invoke: %w", err)
				}
				if err := sleep(ctx, wait+time.Second); err != nil {
					return err
				}
			}
		}
	})
}

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return fmt.Errorf("wait for flood wait: %w", ctx.Err())
	case <-timer.C:
		return nil
	}
}
