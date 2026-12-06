package playtest

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"turtle-soup/internal/testfixture"
)

func TestCheckpointRecoveryFencesOldWorker(t *testing.T) {
	db := testfixture.Postgres(t)
	ctx := t.Context()
	s := Store{DB: db}
	var owner int64
	if err := db.QueryRow(ctx, `INSERT INTO users(username,password_hash) VALUES('author','unused') RETURNING id`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	key := "3b41c54c-ef7c-4a5a-b463-fecc50fe94a6"
	draft := Draft{Title: "隔离夹具", Surface: "共有两只钟停在正午", Answer: "夹具中的私有答案", Genre: "本格", Difficulty: 3}
	job, err := s.Create(ctx, owner, key, draft)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := s.Create(ctx, owner, key, draft)
	if err != nil || replay.ID != job.ID {
		t.Fatalf("retry created a duplicate: %+v %v", replay, err)
	}
	changed := draft
	changed.Answer = "另一份私有答案"
	if _, err := s.Create(ctx, owner, key, changed); !errors.Is(err, ErrConflict) {
		t.Fatal("same key with new draft must conflict", err)
	}
	if _, err := s.Get(ctx, owner+1, job.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("foreign owner could access job", err)
	}
	initial, err := s.Claim(ctx)
	if err != nil {
		t.Fatal(err)
	}
	saved := Checkpoint{Plan: &Plan{Questions: []string{"他做了什么？"}, Guess: "他的表坏了"}, Events: []Event{{Stage: "blind_plan"}}}
	if written, err := s.Advance(ctx, initial, saved, false); err != nil || !written {
		t.Fatal("checkpoint not stored", err)
	}
	old, err := s.Claim(ctx)
	if err != nil || old.Checkpoint.Plan == nil {
		t.Fatal("checkpoint not restored", err)
	}
	if _, err := s.Claim(ctx); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("two workers can claim same stage", err)
	}
	if _, err := db.Exec(ctx, `UPDATE creator_playtests SET lease_until=now()-interval '1 second' WHERE id=$1`, job.ID); err != nil {
		t.Fatal(err)
	}
	recovered, err := s.Claim(ctx)
	if err != nil || recovered.Fence <= old.Fence || len(recovered.Checkpoint.Events) != 1 {
		t.Fatal("failed to reclaim saved state", err)
	}
	if written, err := s.Advance(ctx, old, saved, true); err != nil || written {
		t.Fatal("stale worker overwrote state", err)
	}
	if err := s.Fail(ctx, recovered, "invalid_output", false); err != nil {
		t.Fatal(err)
	}
	resumed, err := s.Action(ctx, owner, job.ID, "resume")
	if err != nil || resumed.Resumes != 1 || len(resumed.Checkpoint.Events) != 1 {
		t.Fatal("manual resume lost checkpoint", err)
	}
	active, err := s.Claim(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Action(ctx, owner, job.ID, "cancel"); err != nil {
		t.Fatal(err)
	}
	if written, err := s.Advance(ctx, active, saved, true); err != nil || written {
		t.Fatal("canceled job was resurrected", err)
	}
	canceled, err := s.Get(ctx, owner, job.ID)
	if err != nil || canceled.Status != "canceled" || canceled.Checkpoint.Plan != nil {
		t.Fatal("canceled result leaked", err)
	}
}
