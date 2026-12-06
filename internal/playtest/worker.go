package playtest

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/jackc/pgx/v5"
	"turtle-soup/internal/agent"
	"turtle-soup/internal/aiexec"
	"turtle-soup/internal/harness"
)

func Start(parent context.Context, store Store, flow Flow) func() {
	if !flow.Ready() {
		return func() {}
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		nextCleanup := time.Time{}
		for {
			if ctx.Err() != nil {
				return
			}
			if time.Now().After(nextCleanup) {
				clean, stop := context.WithTimeout(ctx, 3*time.Second)
				if _, err := store.DB.Exec(clean, `DELETE FROM creator_playtests WHERE created_at<now()-interval '7 days'`); err != nil && ctx.Err() == nil {
					log.Print("playtest cleanup failed")
				}
				stop()
				nextCleanup = time.Now().Add(time.Hour)
			}
			if runOne(ctx, store, flow) {
				continue
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return func() { cancel(); <-done }
}

func runOne(ctx context.Context, store Store, flow Flow) bool {
	acquire, stop := context.WithTimeout(ctx, 3*time.Second)
	claim, err := store.Claim(acquire)
	stop()
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) && ctx.Err() == nil {
			log.Print("playtest claim failed")
		}
		return false
	}
	step, stop := context.WithTimeout(ctx, StageTimeout)
	saved, complete, err := flow.Step(step, claim.Draft, claim.Checkpoint)
	stop()
	if ctx.Err() != nil {
		return false
	}
	commit, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	if err == nil {
		_, err = store.Advance(commit, claim, saved, complete)
	} else {
		code, retry := "upstream_unavailable", true
		switch {
		case errors.Is(err, aiexec.ErrOutputLimit):
			code, retry = "output_limit", false
		case errors.Is(err, harness.ErrProtocol), errors.Is(err, agent.ErrInvalidOutput):
			code, retry = "invalid_output", false
		case errors.Is(err, context.DeadlineExceeded):
			code = "timeout"
		}
		err = store.Fail(commit, claim, code, retry)
	}
	if err != nil {
		log.Printf("playtest %d checkpoint write failed", claim.ID)
	}
	return true
}
